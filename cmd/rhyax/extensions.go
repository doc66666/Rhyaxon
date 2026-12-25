package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/extensions/devices"
	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// The launch manifest and hardware bindings stay read-only to the UI.
// Owner-managed additions live in a separate local registry.
type extensionManifest struct {
	MCP     []mc.Config
	Sensors []sensorBinding
	Probes  []struct {
		Point   string
		Command devices.Command
	}
	Skills []struct {
		ID, Revision     string
		Delegated        bool
		ShareDescription bool
	}
}
type localSkill struct {
	managed          bool
	body, revision   string
	delegated        bool
	shareDescription bool
}
type skillSet map[string]localSkill

var extensionName = regexp.MustCompile("^[a-z][a-z0-9-]{0,22}$")

func readExtension(root *os.Root, name string, limit int64) ([]byte, error) {
	if !filepath.IsLocal(name) {
		return nil, c.ErrInvalid
	}
	dir := filepath.Dir(name)
	for ; dir != "."; dir = filepath.Dir(dir) {
		if info, err := root.Lstat(dir); err != nil || !info.IsDir() {
			return nil, c.ErrDenied
		}
	}
	if info, err := root.Lstat(name); err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, c.ErrInvalid
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, c.ErrDenied
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit || !utf8.Valid(data) {
		return nil, c.ErrInvalid
	}
	return data, nil
}

func readCatalog(manifest string) (extensionManifest, skillSet, error) {
	var m extensionManifest
	root, err := os.OpenRoot(filepath.Dir(manifest))
	if err != nil {
		return m, nil, c.ErrInvalid
	}
	defer root.Close()
	data, err := readExtension(root, filepath.Base(manifest), 65536)
	if err != nil || decodeLocal(data, &m) != nil || len(m.Probes) > 2 || len(m.Sensors) > 1 || len(m.Skills) > 32 {
		return m, nil, c.ErrInvalid
	}
	skills := skillSet{}
	for _, spec := range m.Skills {
		if !extensionName.MatchString(spec.ID) || !extensionName.MatchString(spec.Revision) || spec.ID == "lab07-review" || skills[spec.ID].body != "" {
			return m, nil, c.ErrInvalid
		}
		data, err := readExtension(root, filepath.Join(spec.ID, "SKILL.md"), 16384)
		body := strings.TrimSpace(string(data))
		if err != nil || body == "" || strings.ContainsRune(body, 0) || workspace.Redact(body) != body {
			return m, nil, c.ErrInvalid
		}
		skills[spec.ID] = localSkill{body: body, revision: spec.Revision, delegated: spec.Delegated, shareDescription: spec.ShareDescription}
	}
	return m, skills, nil
}

func (s *station) skillSnapshot() skillSet {
	s.skillMu.RLock()
	defer s.skillMu.RUnlock()
	if len(s.addons.state.Items) == 0 {
		return s.skills
	}
	skills := skillSet{}
	maps.Copy(skills, s.skills)
	for _, item := range s.addons.state.Items {
		if v := item.Spec; v.Kind == "skill" && !v.Disabled {
			skills[v.ID] = v.skill()
		}
	}
	return skills
}

func (s *station) skillCurrent(id string, sk localSkill) bool {
	if !sk.managed {
		return true
	}
	s.skillMu.RLock()
	defer s.skillMu.RUnlock()
	v := s.addons.state.Items["skill/"+id].Spec
	return v.ID == id && !v.Disabled && v.revision() == sk.revision
}

// Local reload only reads the original manifest. It never starts or
// reconfigures an MCP process. Keep hashes, not retired bodies, in the registry.
func (s *station) publishSkills(path string, skills skillSet) error {
	if s.skillVersions == nil {
		s.skillVersions = map[string][32]byte{}
	}
	next := map[string][32]byte{}
	for id, sk := range skills {
		if _, conflict := s.addons.state.Items["skill/"+id]; conflict {
			return c.ErrConflict
		}
		key := id + "." + sk.revision
		hash := sha256.Sum256([]byte(sk.body))
		if old, exists := s.skillVersions[key]; exists && hash != old {
			return c.ErrConflict
		}
		next[key] = hash
	}
	maps.Copy(s.skillVersions, next)
	s.skillManifest, s.skills = path, skills
	return nil
}

func (s *station) reloadSkills() ([]skillEntry, error) {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	s.skillMu.RLock()
	path := s.skillManifest
	s.skillMu.RUnlock()
	if path == "" {
		return nil, c.ErrDisabled
	}
	_, skills, err := readCatalog(path)
	if err != nil {
		return nil, err
	}
	s.skillMu.Lock()
	defer s.skillMu.Unlock()
	if err := s.publishSkills(path, skills); err != nil {
		return nil, err
	}
	return skills.catalog(nil, ""), nil
}

func (s *station) mountExtensions(ctx context.Context, manifest string) (func(), error) {
	manifest, err := filepath.Abs(manifest)
	if err != nil {
		return nil, err
	}
	m, skills, err := readCatalog(manifest)
	if err != nil {
		return nil, err
	}
	hub, err := mc.Open(ctx, m.MCP)
	if err != nil {
		return nil, err
	}
	// P3 retains its own hardware identity, schema validation and final authorization.
	var refs []string
	unmount := func() {
		hub.Close()
		for _, ref := range refs {
			_ = s.peripherals.remove(ref)
		}
	}
	for _, p := range m.Probes {
		if p.Point != "S3" && p.Point != "S5" || !filepath.IsAbs(p.Command.Path) || !filepath.IsAbs(p.Command.Dir) {
			unmount()
			return nil, c.ErrInvalid
		}
		d, err := s.registerProbe(ctx, p.Point, p.Command)
		if err != nil {
			unmount()
			return nil, err
		}
		refs = append(refs, d.Ref)
	}
	for _, binding := range m.Sensors {
		d, err := s.bindSensor(ctx, binding)
		if err != nil {
			unmount()
			return nil, err
		}
		refs = append(refs, d.Ref)
	}
	s.skillMu.Lock()
	err = s.publishSkills(manifest, skills)
	s.skillMu.Unlock()
	if err != nil {
		unmount()
		return nil, err
	}
	s.mcp = hub
	return unmount, nil
}
func (skills skillSet) names() []string {
	ids := make([]string, 0, len(skills))
	for id := range skills {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (skills skillSet) approved(tags []string) skillSet {
	approved := skillSet{}
	for id, sk := range skills {
		if sk.delegated && slices.Contains(tags, "skill."+id+"."+sk.revision) {
			approved[id] = sk
		}
	}
	return approved
}

func (skills skillSet) acceptsTags(tags []string) bool {
	for _, tag := range tags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if strings.HasPrefix(tag, "skill.") && len(skills.approved([]string{tag})) != 1 {
			return false
		}
	}
	return true
}

// Skills stay on their host. When an explicit request names a single
// advertised skill, retain its exact version as a scheduling requirement.
// A generic tag alone is never evidence of a mounted Skill.
func containsSkillTag(text, tag string) bool {
	for _, field := range strings.FieldsFunc(strings.ToLower(text), func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.')
	}) {
		if strings.Trim(field, ".") == tag {
			return true
		}
	}
	return false
}
func planSkills(roster []c.Resources, goal string) (map[string][]string, []string) {
	byNode := map[string][]string{}
	var requested []string
	for _, r := range roster {
		var names []string
		byName := false
		for _, tag := range r.Tags {
			if strings.HasPrefix(tag, "skill.") {
				names = append(names, tag)
			} else if tag != "" && strings.Contains(goal, tag+"技能") {
				byName = true
			}
		}
		if len(names) == 0 {
			continue
		}
		byNode[r.Node] = names
		for _, name := range names {
			if (containsSkillTag(goal, name) || byName && len(names) == 1 && !strings.Contains(strings.ToLower(goal), "skill.")) && !slices.Contains(requested, name) {
				requested = append(requested, name)
			}
		}
	}
	return byNode, requested
}

func namedSkills(byNode map[string][]string, requested []string) map[string][]string {
	out := map[string][]string{}
	for node, names := range byNode {
		for _, name := range names {
			if slices.Contains(requested, name) {
				out[node] = append(out[node], name)
			}
		}
	}
	return out
}

func bindNamedSkill(steps []c.PlanStep, byNode map[string][]string, requested []string) bool {
	// Multiple possible choices belong to the planner.
	if len(requested) != 1 {
		return true
	}
	need := requested[0]
	var first *c.PlanStep
	for i := range steps {
		st := &steps[i]
		if st.Requires == nil || st.Requires.Evidence() || !slices.Contains(byNode[st.Node], need) {
			continue
		}
		if slices.Contains(st.Requires.Tags, need) {
			return true
		}
		if first == nil {
			first = st
		}
	}
	if first == nil {
		return false
	}
	first.Requires.Tags = append(slices.Clone(first.Requires.Tags), need)
	return true
}

type skillEntry struct {
	ID          string `json:"id"`
	Revision    string `json:"revision"`
	Description string `json:"description,omitempty"`
	Rules       string `json:"rules,omitempty"`
}

// Only a short, single-line description or Markdown title goes into the
// local index. Unknown metadata stays in the document for load_skill.
func skillDescription(body string) string {
	head, rest, _ := strings.Cut(body, "\n")
	head = strings.TrimSpace(head)
	var description string
	if head == "---" {
		for line := range strings.SplitSeq(rest, "\n") {
			line = strings.TrimSpace(line)
			if line == "---" {
				break
			}
			if value, ok := strings.CutPrefix(line, "description:"); ok {
				description = strings.Trim(strings.TrimSpace(value), "\"'")
				if description == "|" || description == ">" {
					return ""
				}
				break
			}
		}
	} else if value, ok := strings.CutPrefix(head, "# "); ok {
		description = strings.TrimSpace(value)
	}
	if runes := []rune(description); len(runes) > 160 {
		return string(runes[:160])
	}
	return description
}

func (skills skillSet) catalog(required []string, instruction string) []skillEntry {
	var list []skillEntry
	budget := 4096
	for _, id := range skills.names() {
		sk := skills[id]
		item := skillEntry{ID: id, Revision: sk.revision, Description: skillDescription(sk.body)}
		// Legacy short, untitled rules can still be bound by exact alias.
		alias := "skill." + id + "." + sk.revision
		if item.Description == "" && len(sk.body) <= budget && (slices.Contains(required, alias) || containsSkillTag(instruction, alias)) {
			item.Rules = sk.body
			budget -= len(sk.body)
		}
		list = append(list, item)
	}
	return list
}

func bindResources(raw []byte, skills []skillEntry, devices []c.Peripheral) string {
	if len(skills)+len(devices) == 0 {
		return string(raw)
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(raw, &payload) != nil || payload == nil {
		return string(raw)
	}
	if len(skills) > 0 {
		payload["localSkills"], _ = json.Marshal(skills)
	}
	if len(devices) > 0 {
		payload["localDevices"], _ = json.Marshal(devices)
	}
	out, _ := json.Marshal(payload)
	return string(out)
}

func (s *station) delegatedResources(snapshot skillSet, work bridge.TextWork, methods ...rhyax.ExternalTool) (*rhyax.DelegatedTools, func([]byte) string) {
	approved := snapshot.approved(work.GrantedTags)
	var devices []c.Peripheral
	if !work.Project && work.DeviceAllowed != nil {
		for _, d := range work.GrantedDevices {
			if !d.ViewOnly {
				devices = append(devices, d)
			}
		}
	}
	if len(approved)+len(devices)+len(methods) == 0 {
		return nil, func(raw []byte) string { return string(raw) }
	}
	liveSkills := func() skillSet {
		skills := skillSet{}
		for id, sk := range approved {
			if s.skillCurrent(id, sk) {
				skills[id] = sk
			}
		}
		return skills
	}
	bind := func(raw []byte) string {
		return bindResources(raw, liveSkills().catalog(work.Requires.Tags, work.Instruction), devices)
	}
	scope := &rhyax.DelegatedTools{Skills: len(approved) > 0, Devices: len(devices) > 0, External: methods}
	scope.Call = func(ctx context.Context, op string, args json.RawMessage) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		switch op {
		case "list_capabilities":
			if decodeLocal(args, &struct{}{}) != nil {
				return "", c.ErrInvalid
			}
			var live []c.Peripheral
			if scope.Devices {
				for _, d := range s.peripherals.snapshot() {
					if !d.ViewOnly && slices.ContainsFunc(devices, func(g c.Peripheral) bool { return g.Ref == d.Ref && g.Sample == d.Sample }) && work.DeviceAllowed(d.Ref, false) {
						live = append(live, d)
					}
				}
			}
			return bindResources([]byte("{}"), liveSkills().catalog(nil, ""), live), nil
		case "load_skill":
			var q struct{ ID string }
			if decodeLocal(args, &q) == nil && approved[q.ID].body != "" && s.skillCurrent(q.ID, approved[q.ID]) {
				return approved[q.ID].body, nil
			}
		case "inspect_device", "invoke_capability":
			var q struct{ Ref string }
			if decodeLocal(args, &q) != nil || q.Ref == "" {
				return "", c.ErrInvalid
			}
			for _, d := range devices {
				if d.Ref == q.Ref && work.DeviceAllowed(q.Ref, true) {
					data, err := s.agentCapability(ctx, op, args)
					if err != nil {
						return "", err
					}
					if ctx.Err() != nil || !work.DeviceAllowed(q.Ref, false) {
						return "", c.ErrDenied
					}
					return data, nil
				}
			}
		}
		return "", c.ErrDenied
	}
	return scope, bind
}
