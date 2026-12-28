package main

import (
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// One timestamp per standard capability. Never re-advertise a received hint.
type routeState struct {
	Share            map[string]string
	Removed          map[string]time.Time
	Seen             map[string]time.Time
	Updated, Cleared time.Time
}
type routeHints struct {
	epoch   string
	until   time.Time
	version uint64
	seen    map[string]time.Time
}

const routeRetention = 7 * 24 * time.Hour

type routeNote struct {
	ID        string `json:"id"`
	Summary   string `json:"summary"`
	Source    string `json:"source"`
	LastUsed  int64  `json:"lastUsed"`
	ExpiresAt int64  `json:"expiresAt"`
}

func routeNotes(source string, seen map[string]time.Time, now time.Time) []routeNote {
	var out []routeNote
	catalog := bridge.CapabilityCatalog()
	for k, t := range seen {
		if title := catalog[k]; title != "" && now.Before(t.Add(routeRetention)) {
			out = append(out, routeNote{k, title, source, t.UnixMilli(), t.Add(routeRetention).UnixMilli()})
		}
	}
	slices.SortFunc(out, func(a, b routeNote) int { return strings.Compare(a.ID, b.ID) })
	return out
}
func routeTitles(seen map[string]time.Time, now time.Time) []string {
	var titles []string
	catalog := bridge.CapabilityCatalog()
	for k, t := range seen {
		if catalog[k] != "" && now.Before(t.Add(routeRetention)) {
			titles = append(titles, catalog[k])
		}
	}
	slices.Sort(titles)
	return titles
}

func completedCapabilities(p planProgress) []string {
	var out []string
	for _, st := range p.Steps {
		r := st.Requires
		if r == nil || p.State[st.ID] != "completed" || p.Required[st.ID] == 0 || p.Applied[st.ID] != p.Required[st.ID] || p.Partial[st.ID] == "" || strings.HasPrefix(p.Partial[st.ID], "BLOCKED:") {
			continue
		}
		// Learn from actual typed operations, not role descriptions or model claims.
		if r.Sample != "" {
			if spec, physical := bridge.SensorFor(r.Sample); physical {
				if sampleProof(r.Sample, p.Partial[st.ID]) != "" {
					out = append(out, spec.Capability)
				}
			} else {
				out = append(out, "sensor.temperature")
			}
		}
		if r.Material != "" {
			out = append(out, bridge.CapabilityIDs(c.Resources{Material: r.Material})...)
		}
		if !p.Swarm && len(r.Tags) > 0 {
			out = append(out, bridge.CapabilityIDs(c.Resources{Tags: r.Tags})...)
		}
	}
	return out
}

func (r *routeState) advance() {
	now := time.Now().UTC()
	if !now.After(r.Updated) {
		now = r.Updated.Add(time.Nanosecond)
	}
	r.Updated = now
}
func (s *station) rememberCapabilities(ids []string) error {
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.update(func(st *deskState) {
		r := &st.Routes
		r.advance()
		if r.Seen == nil {
			r.Seen = map[string]time.Time{}
		}
		for key, t := range r.Seen {
			if !r.Updated.Before(t.Add(routeRetention)) {
				delete(r.Seen, key)
			}
		}
		for _, id := range ids {
			if id != "" && bridge.CapabilityID(id) == id {
				r.Seen[id] = r.Updated
			}
		}
	})
}

func (s *station) routeAction(a request) error {
	if a.Op == "routes.forget" {
		d := &s.desk
		d.mu.Lock()
		defer d.mu.Unlock()
		if !managedOwner(s.host.Owner) || a.Peer != "" || a.Task != "" || d.state.Routes.Seen[a.ID].IsZero() {
			return c.ErrDenied
		}
		return d.update(func(st *deskState) {
			r := &st.Routes
			r.advance()
			delete(r.Seen, a.ID)
			if r.Removed == nil {
				r.Removed = map[string]time.Time{}
			}
			r.Removed[a.ID] = r.Updated
		})
	}
	epoch := s.ownerEpochs()[a.Peer]
	if !managedOwner(s.host.Owner) || a.Task != "" || a.ID != "" || a.Op == "routes.clear" && a.Peer != "" || a.Op != "routes.clear" && epoch == "" {
		return c.ErrDenied
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.hints, a.Peer)
	return d.update(func(st *deskState) {
		r := &st.Routes
		r.advance()
		switch a.Op {
		case "routes.clear":
			r.Seen = nil
			r.Removed = nil
			r.Cleared = r.Updated
		case "routes.allow":
			if r.Share == nil {
				r.Share = map[string]string{}
			}
			r.Share[a.Peer] = epoch
		case "routes.revoke":
			delete(r.Share, a.Peer)
		}
	})
}
