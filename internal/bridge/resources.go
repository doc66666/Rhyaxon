package bridge

import (
	"cmp"
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"time"
	"unicode"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Deliberately exclude URLs, shell strings and file paths.
func Labels(tags []string) ([]string, error) {
	if len(tags) > 24 {
		return nil, c.ErrInvalid
	}
	out := []string{}
	for _, v := range tags {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || len(v) > 64 || strings.ContainsFunc(v, func(r rune) bool {
			return !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._+-", r))
		}) {
			return nil, c.ErrInvalid
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out, nil
}
func (h *Host) Publish(ctx context.Context, peer string, tags []string) (Share, error) {
	return h.publish(ctx, peer, tags, "profile", false, false, "")
}

// AllowIntroduction permits a paired neighbor to repeat the node label and
// matching tags only. It grants neither profile access nor task execution.
func (h *Host) AllowIntroduction(ctx context.Context, peer string, tags []string) (Share, error) {
	if len(tags) == 0 || len(tags) > 8 {
		return Share{}, c.ErrInvalid
	}
	return h.publish(ctx, peer, tags, "intro", false, false, "")
}
func (h *Host) AllowPlan(ctx context.Context, peer string, tags []string) (Share, error) {
	if h.OpenText == nil {
		return Share{}, c.ErrDisabled
	}
	return h.publish(ctx, peer, tags, "plan", false, false, "")
}
func (h *Host) AllowProject(ctx context.Context, peer string, tags []string) (Share, error) {
	if h.OpenText == nil || h.Inbox == nil {
		return Share{}, c.ErrDisabled
	}
	return h.publish(ctx, peer, tags, "plan", true, false, "")
}

// GrantDevices is an explicit opt-in separate from ordinary profiles and
// plans. Profiles can advertise presence, never the ability to invoke.
func (h *Host) GrantDevices(ctx context.Context, peer string, tags, refs []string, plan bool) (Share, error) {
	if len(refs) == 0 || len(refs) > 16 {
		return Share{}, c.ErrInvalid
	}
	kind := "profile"
	if plan {
		if h.OpenText == nil {
			return Share{}, c.ErrDisabled
		}
		kind = "plan"
	}
	return h.publish(ctx, peer, tags, kind, false, false, "", refs...)
}

// AllowResources binds the approved edition and authenticated handoffs to one plan.
func (h *Host) AllowResources(ctx context.Context, peer string, tags []string, material string, refs []string, direct bool) (Share, error) {
	if h.OpenText == nil || len(refs) > 16 {
		return Share{}, c.ErrInvalid
	}
	return h.publish(ctx, peer, tags, "plan", false, direct, material, refs...)
}

type TextBinding struct {
	SkillLive func(string) bool
	Open      func() TextWorker
	Skills    []c.SkillHint
	MCP       func() []c.ToolHint
}

func scopeTools(v *live, r *c.Resources) {
	if v.skillLive != nil {
		r.Skills = slices.DeleteFunc(slices.Clone(r.Skills), func(sk c.SkillHint) bool { return !v.skillLive(sk.Tag) })
	}
	r.MCP = nil
	if v.mcp != nil {
		r.MCP = v.mcp()
	}
	// Offline or changed definitions can no longer match a required alias.
	r.Tags = slices.DeleteFunc(slices.Clone(r.Tags), func(tag string) bool {
		if v.skillLive != nil && strings.HasPrefix(tag, "skill.") {
			return !v.skillLive(tag)
		}
		return strings.HasPrefix(tag, "mcp.") && !slices.ContainsFunc(r.MCP, func(t c.ToolHint) bool { return t.Tag == tag })
	})
}

func (h *Host) publish(ctx context.Context, peer string, tags []string, kind string, project, direct bool, material string, refs ...string) (Share, error) {
	return h.publishFor(ctx, peer, tags, kind, project, direct, material, "", refs...)
}

func (h *Host) publishFor(ctx context.Context, peer string, tags []string, kind string, project, direct bool, material, ownEpoch string, refs ...string) (Share, error) {
	if h.Profile == nil || peer == "" || peer == h.Node {
		return Share{}, c.ErrInvalid
	}
	if ctx.Err() != nil {
		return Share{}, ctx.Err()
	}
	tags, err := Labels(tags)
	if err != nil {
		return Share{}, err
	}
	r := h.Profile()
	if material != "" && (r.Material != material || !ValidMaterial(material)) {
		return Share{}, c.ErrDenied
	}
	r.Material = material
	execution := kind == "plan" || kind == "swarm"
	if execution && r.CommunicationOnly() {
		return Share{}, c.ErrDisabled
	}
	r.PeerReads = direct && execution && !project && r.PeerReads
	if kind == "swarm" && !r.PeerReads {
		return Share{}, c.ErrDisabled
	}
	r.Tags = slices.Clone(tags)
	r.Tools = slices.Clone(r.Tools)
	r.Files = nil
	available := r.Devices
	r.Devices = nil
	for _, ref := range refs {
		i := slices.IndexFunc(available, func(d c.Peripheral) bool { return d.Ref == ref && ref != "" })
		if i < 0 || slices.ContainsFunc(r.Devices, func(d c.Peripheral) bool { return d.Ref == ref }) {
			return Share{}, c.ErrDenied
		}
		d := available[i]
		if execution && (d.ViewOnly || !d.Online || d.Busy) {
			return Share{}, c.ErrDenied
		}
		d.ViewOnly = !execution
		r.Devices = append(r.Devices, d)
	}
	binding := TextBinding{Open: h.OpenText}
	r.Skills = nil
	r.MCP = nil
	if execution && h.BindText != nil {
		binding, err = h.BindText(r.Tags)
		if err != nil {
			return Share{}, err
		}
		r.Skills = binding.Skills
		if binding.MCP != nil {
			r.MCP = binding.MCP()
		}
	}
	r.CapabilityIDs = CapabilityIDs(r)
	s := Share{ID: nonce(), Kind: kind, Peer: peer, Expires: time.Now().Add(15 * time.Minute), Profile: &r, Project: project}
	s.Automatic = ownEpoch != ""
	s.LocalReceipts = kind == "plan" && r.PeerReads
	if kind == "intro" {
		s.Tags = tags
		s.Profile = nil
	}
	s.Task = s.ID
	r.Expires = s.Expires
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	if h.live == nil {
		h.live = map[string]*live{}
	}
	key := workKey{peer, kind, project}
	if s.Automatic && h.stoppedWork[key] {
		return Share{}, c.ErrDenied
	}
	for id, v := range h.live {
		if v.Kind == kind && v.Peer == peer && v.Project == project {
			if s.Automatic {
				// A directory refresh must never replace an explicit scope, a
				// reservation the planner has seen, or work already in progress.
				if v.bound != "" {
					continue
				}
				if !v.Automatic || v.ownEpoch == ownEpoch && v.Profile.ProfileVersion == r.ProfileVersion {
					return Share{}, nil
				}
			}
			// A new card can authorize the next task without cancelling
			// work already using a previous, explicitly approved edition.
			if execution && v.bound != "" && (r.ProfileVersion != 0 || v.mcp != nil || v.Profile != nil && slices.ContainsFunc(v.Profile.Tags, func(tag string) bool { return strings.HasPrefix(tag, "skill.") })) {
				continue
			}
			h.drop(id)
		}
	}
	if !s.Automatic && h.full() {
		return Share{}, c.ErrConflict
	}
	if !s.Automatic {
		delete(h.stoppedWork, key)
	}
	h.live[s.ID] = &live{Share: s, ownEpoch: ownEpoch, openText: binding.Open, mcp: binding.MCP, skillLive: binding.SkillLive}
	// Do not let a caller editing the returned draft mutate the grant.
	if s.Profile != nil {
		draft := *s.Profile
		draft.CapabilityIDs = slices.Clone(draft.CapabilityIDs)
		draft.Tags = slices.Clone(draft.Tags)
		draft.Skills = slices.Clone(draft.Skills)
		draft.MCP = slices.Clone(draft.MCP)
		draft.Tools = slices.Clone(draft.Tools)
		draft.Devices = slices.Clone(draft.Devices)
		s.Profile = &draft
	}
	return s, nil
}

// Match turns against the approved edition, retaining live availability
// and actual dependencies. Editing a label cannot withdraw an accepted job.
func (h *Host) admissionProfile(v *live, current c.Resources) c.Resources {
	approved := v.Profile
	current.Expires = v.Expires
	current.Tags = approved.Tags
	scopeTools(v, &current)
	if approved.ProfileVersion != 0 && h.Inventory != nil {
		current.Tools = h.approvedTools(approved)
	}
	current.Devices = refreshedDevices(approved.Devices, current.Devices)
	if current.Material != approved.Material {
		current.Material = ""
	}
	return current
}

func (h *Host) approvedTools(approved *c.Resources) []string {
	tools := slices.Clone(approved.Tools)
	if approved.ProfileVersion == 0 || h.Inventory == nil {
		return tools
	}
	installed := h.Inventory()
	return slices.DeleteFunc(tools, func(tool string) bool { return !slices.Contains(installed, tool) })
}
func covers(have, need []string) bool {
	for _, tag := range need {
		if !slices.Contains(have, tag) {
			return false
		}
	}
	return true
}

// A slot may be taken between discovery, acceptance and dispatch. The Axon
// queue serializes that race. All non-capacity checks still apply, and
// exclusive project work must reserve an actually available executor.
func matchAdmission(profile c.Resources, needs c.Needs, project bool) bool {
	if !project && profile.Queueable && profile.Slots == 0 {
		profile.Slots = 1
	}
	matches, err := Match([]c.Resources{profile}, needs, time.Now())
	return err == nil && len(matches) != 0
}

// Match only ever consumes the host's authenticated, scoped projection.
// Unknown dependencies, expired profiles and busy nodes fail closed.
func Match(profiles []c.Resources, n c.Needs, now time.Time) ([]c.Resources, error) {
	tags, err := Labels(n.Tags)
	if err != nil {
		return nil, err
	}
	tools, err := Labels(n.Tools)
	if err != nil || n.CPU < 0 {
		return nil, c.ErrInvalid
	}
	for _, s := range n.SHA256 {
		if _, err := hex.DecodeString(s); len(s) != 64 || err != nil {
			return nil, c.ErrInvalid
		}
	}
	if n.Material != "" && (!ValidMaterial(n.Material) || n.Sample != "" || len(n.Devices) > 0) || n.Sample != "" && (len(n.Devices) > 0 || !validSample(n.Sample)) {
		return nil, c.ErrInvalid
	}
	if len(n.Devices) > 1 || len(n.Devices) == 1 && !validRef(n.Devices[0]) {
		return nil, c.ErrInvalid
	}
	out := []c.Resources{}
	for _, r := range profiles {
		if r.CommunicationOnly() || r.Node == "" || r.Subject == "" || r.Fingerprint == "" || !r.Online || !r.Expires.After(now) || r.Slots < 1 || r.CPU < n.CPU || n.OS != "" && n.OS != r.OS || n.Arch != "" && n.Arch != r.Arch || !HasCapabilities(r, tags) || !covers(r.Tools, tools) {
			continue
		}
		var ids []string
		for _, a := range r.Files {
			ids = append(ids, a.SHA256)
		}
		if n.Material != "" && r.Material != n.Material {
			continue
		}
		if (n.Sample != "" || len(n.Devices) > 0) && DeviceRef(r.Devices, n, now) == "" {
			continue
		}
		if covers(ids, n.SHA256) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b c.Resources) int {
		return cmp.Or(cmp.Compare(b.Slots, a.Slots), cmp.Compare(b.CPU, a.CPU), strings.Compare(a.Node, b.Node))
	})
	return out, nil
}
