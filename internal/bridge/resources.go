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
func (h *Host) publish(ctx context.Context, peer string, tags []string, kind string, project, direct bool, material string, refs ...string) (Share, error) {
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
	r.PeerReads = direct && execution && !project && r.PeerReads
	if kind == "swarm" && !r.PeerReads {
		return Share{}, c.ErrDisabled
	}
	r.Tags = tags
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
	s := Share{ID: nonce(), Kind: kind, Peer: peer, Expires: time.Now().Add(15 * time.Minute), Profile: &r, Project: project}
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
	for id, v := range h.live {
		if v.Kind == kind && v.Peer == peer {
			h.drop(id)
		}
	}
	if len(h.live) >= 64 {
		return Share{}, c.ErrConflict
	}
	h.live[s.ID] = &live{Share: s}
	return s, nil
}
func covers(have, need []string) bool {
	for _, tag := range need {
		if !slices.Contains(have, tag) {
			return false
		}
	}
	return true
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
		if r.Node == "" || r.Subject == "" || r.Fingerprint == "" || !r.Online || !r.Expires.After(now) || r.Slots < 1 || r.CPU < n.CPU || n.OS != "" && n.OS != r.OS || n.Arch != "" && n.Arch != r.Arch || !covers(r.Tags, tags) || !covers(r.Tools, tools) {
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
