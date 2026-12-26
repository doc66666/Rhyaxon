//go:build mesh

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

// Exchange a bounded view over existing, authenticated same-owner edges.
// No discovery, invitation, network address or work permission derives from it.
// The station maintains the view even with all browser tabs closed.
const (
	mapInterval = 12 * time.Second
	mapExpiry   = 55 * time.Second
	mapOrigins  = 64
	mapFanout   = 64
	mapHops     = 6
	mapEdges    = 256
)

type mapIdentity struct {
	epoch, name string
	at          time.Time
}
type mapExchange struct {
	ICE   string           `json:"ice,omitempty"`
	IPv6  []netip.AddrPort `json:"ipv6,omitempty"`
	Rows  []mapRow         `json:"rows"`
	Local []netip.AddrPort `json:"local,omitempty"`
}
type mapReport struct {
	epoch string
	at    time.Time
	rows  []mapRow
}
type subnetMap struct {
	mu         sync.Mutex
	legacy     map[string]time.Time
	names      map[string]mapIdentity
	reports    map[string]mapReport
	next       map[string]time.Time
	active     int
	signature  string
	lastChange time.Time
	urgent     map[string]bool
}

func mapKey(id string) string {
	sum := sha256.Sum256([]byte("rhyaxon/topology/v1/" + id))
	return hex.EncodeToString(sum[:12])
}
func validMapKey(id string) bool {
	if len(id) != 24 || strings.ToLower(id) != id {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func validateMap(rows []mapRow, expected string) bool {
	if len(rows) == 0 || len(rows) > mapOrigins || rows[0].ID != expected || rows[0].Hops != 0 || rows[0].Age != 0 {
		return false
	}
	seen := map[string]bool{}
	count := 0
	for i, row := range rows {
		if !validMapKey(row.ID) || seen[row.ID] || len(row.Links) > mapFanout || len(row.Name) > 160 || strings.ContainsFunc(row.Name, unicode.IsControl) || row.Age < 0 || row.Age >= mapExpiry.Milliseconds() || row.Hops < 0 || row.Hops >= mapHops || i > 0 && row.Hops == 0 {
			return false
		}
		seen[row.ID] = true
		targets := map[string]bool{}
		for _, edge := range row.Links {
			count++
			if !validMapKey(edge.To) || edge.To == row.ID || targets[edge.To] || count > mapEdges || (edge.Route != "direct" && edge.Route != "relay" && edge.Route != "available" && edge.Route != "offline" && edge.Route != "pending") {
				return false
			}
			targets[edge.To] = true
		}
	}
	return true
}

// At most one cache per first hop. Re-pairing or removal invalidates it.
// Ages are relative to avoid clock skew. Forwarding can never reset the age.
func (v *subnetMap) remember(id, epoch string, rows []mapRow, now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.reports == nil {
		v.reports = map[string]mapReport{}
	}
	v.reports[id] = mapReport{epoch, now, rows}
	if v.names == nil {
		v.names = map[string]mapIdentity{}
	}
	if len(rows) > 0 {
		v.names[id] = mapIdentity{epoch, rows[0].Name, now}
	}
}
func (v *subnetMap) snapshot(own mapRow, epochs map[string]string, exclude string, now time.Time) []mapRow {
	v.mu.Lock()
	defer v.mu.Unlock()
	best := make(map[string]mapRow)
	local := map[string]bool{own.ID: true}
	for id := range epochs {
		local[mapKey(id)] = true
	}
	for id, n := range v.names {
		if epochs[id] != n.epoch || now.Sub(n.at) > 24*time.Hour {
			delete(v.names, id)
		}
	}
	for id, r := range v.reports {
		if epochs[id] == "" || epochs[id] != r.epoch || now.Sub(r.at) >= mapExpiry {
			delete(v.reports, id)
			continue
		}
		if id == exclude {
			continue
		}
		for i, row := range r.rows {
			if row.ID == own.ID || i > 0 && local[row.ID] {
				continue
			}
			row.Age += max(int64(0), now.Sub(r.at).Milliseconds())
			row.Hops++
			if row.Hops >= mapHops || row.Age >= mapExpiry.Milliseconds() {
				continue
			}
			old, found := best[row.ID]
			if !found || row.Age < old.Age || row.Age == old.Age && row.Hops < old.Hops {
				best[row.ID] = row
			}
		}
	}
	// An unavailable edge may carry a label but never a live subtree.
	labels := map[string]bool{}
	// Only include origins reachable from a current edge. Orphans cannot
	// advertise arbitrary devices, nor can stale loops sustain themselves.
	out := []mapRow{own}
	count := len(own.Links)
	for pos := 0; pos < len(out) && len(out) < mapOrigins; pos++ {
		for _, e := range out[pos].Links {
			if e.Route == "offline" || e.Route == "pending" {
				labels[e.To] = true
				continue
			}
			row, ok := best[e.To]
			if !ok || len(out) >= mapOrigins || len(row.Links)+count > mapEdges {
				continue
			}
			delete(best, e.To)
			out = append(out, row)
			count += len(row.Links)
		}
	}
	for id := range labels {
		if r, ok := best[id]; ok && r.Name != "" && len(out) < mapOrigins {
			r.Links = nil
			out = append(out, r)
		}
	}
	return out
}
func (l *meshLink) mapRows(net *localNetwork, epochs map[string]string, except string, now time.Time, full bool) []mapRow {
	s := l.station
	self := mapRow{ID: mapKey(s.host.Node)}
	s.card.mu.RLock()
	if name := s.card.approved.Name; s.card.approved.Version > 0 && len(name) <= 160 {
		self.Name = name
	}
	s.card.mu.RUnlock()
	for i := range net.Peers {
		p := &net.Peers[i]
		if epochs[p.Node] == "" {
			continue
		}
		p.MapID = mapKey(p.Node)
		if (!p.Online && !full) || len(self.Links) >= mapFanout {
			continue
		}
		route := p.Route
		if route != "relay" && route != "direct" {
			route = "available"
		}
		if !p.Online {
			route = "pending"
			if p.Route == "offline" {
				route = "offline"
			}
		}
		self.Links = append(self.Links, mapEdge{p.MapID, route})
	}
	rows := l.view.snapshot(self, epochs, except, now)
	if !full {
		for i := range rows {
			rows[i].Links = slices.DeleteFunc(slices.Clone(rows[i].Links), func(e mapEdge) bool { return e.Route == "offline" || e.Route == "pending" })
		}
	} else {
		// Retain just the directly verified display label on an unavailable leaf.
		l.view.mu.Lock()
		defer l.view.mu.Unlock()
		present := map[string]bool{}
		for _, r := range rows {
			present[r.ID] = true
		}
		for i := range net.Peers {
			p := &net.Peers[i]
			if p.MapID == "" {
				continue
			}
			if n, ok := l.view.names[p.Node]; ok && n.epoch == epochs[p.Node] {
				p.DisplayName = n.name
				if !present[p.MapID] && !p.Online && len(rows) < mapOrigins && n.name != "" {
					rows = append(rows, mapRow{ID: p.MapID, Name: n.name, Hops: 1})
				}
			}
			p.Legacy = l.view.legacy[p.Node].After(now)
		}
	}
	return rows
}
func (l *meshLink) projectMap(net *localNetwork) {
	if !managedOwner(l.station.host.Owner) {
		return
	}
	now := time.Now()
	net.Topology = l.mapRows(net, l.ownerEpochs(), "", now, true)
}
func (l *meshLink) topologyRPC(p c.Principal, raw []byte) (any, error) {
	return l.exchangeMap(p, raw, false)
}
func (l *meshLink) exchangeMap(p c.Principal, raw []byte, full bool) (any, error) {
	if p.Subject != l.station.host.Owner || p.Audience != "own-device" || !managedOwner(p.Subject) {
		return nil, c.ErrDenied
	}
	epochs := l.ownerEpochs()
	epoch := epochs[p.Node]
	if epoch == "" {
		return nil, c.ErrDenied
	}
	var rows []mapRow
	if len(raw) > 65536 || decodeLocal(raw, &rows) != nil || !validateMap(rows, mapKey(p.Node)) {
		return nil, c.ErrInvalid
	}
	now := time.Now()
	l.view.remember(p.Node, epoch, rows, now)
	// Receipt of this authenticated probe also confirms the inbound edge.
	if pin := l.Pin(p.Node); pin != "" && l.coopPin(p.Node) == epoch {
		l.pool.mu.Lock()
		l.pool.observeLocked(p.Node, pin, nil, 0)
		l.pool.mu.Unlock()
	}
	net := l.localPeers()
	result := l.mapRows(&net, epochs, p.Node, now, full)
	if full {
		reply := mapExchange{Rows: result}
		if !l.HasDirectPath(p.Node) || l.ICELab() {
			reply.ICE = l.ICENetwork()
		}
		if !l.HasDirectPath(p.Node) {
			reply.Local = l.LocalQUICCandidates()
			reply.IPv6 = l.IPv6Candidates()
		}
		return reply, nil
	}
	return result, nil
}

func (l *meshLink) maintainMap(ctx context.Context) {
	v := &l.view
	now := time.Now()
	v.mu.Lock()
	ready := v.active < 2
	v.mu.Unlock()
	if !ready {
		return
	}
	epochs := l.ownerEpochs()
	if len(epochs) == 0 {
		return
	}
	// Coalesce churn, but do not make a newly joined or renamed device
	// wait for two complete heartbeat intervals. Only the local paired links
	// contribute to this digest, never the age or order of forwarded rows.
	l.station.card.mu.RLock()
	selfName := l.station.card.approved.Name
	l.station.card.mu.RUnlock()
	peers := l.localPeers().Peers
	// Limit work across all tabs, use the normal peer backoff, and rotate
	// through older observations before revisiting a recently synced edge.
	type candidate struct {
		id  string
		due time.Time
	}
	var queue []candidate
	v.mu.Lock()
	if v.next == nil {
		v.next = map[string]time.Time{}
		v.legacy = map[string]time.Time{}
		v.urgent = map[string]bool{}
	}
	entries := []string{selfName}
	for _, p := range peers {
		if ep := epochs[p.Node]; ep != "" {
			name := v.names[p.Node]
			entries = append(entries, p.Node+"|"+ep+"|"+p.Route+"|"+name.name)
		}
	}
	slices.Sort(entries)
	if sig := strings.Join(entries, "\n"); sig != v.signature && now.Sub(v.lastChange) >= 3*time.Second {
		v.signature = sig
		v.lastChange = now
		for id := range epochs {
			v.urgent[id] = true
		}
	}
	for id := range v.next {
		if epochs[id] == "" {
			delete(v.next, id)
			delete(v.legacy, id)
			delete(v.urgent, id)
		}
	}
	for id := range epochs {
		due := v.next[id]
		// Let one end lead the heartbeat. The other end takes over when
		// the inbound reports stop; simultaneous initial exchanges are harmless.
		if r, ok := v.reports[id]; ok && r.epoch == epochs[id] && id < l.station.host.Node {
			if next := r.at.Add(mapInterval + 4*time.Second); next.After(due) {
				due = next
			}
		}
		if v.urgent[id] || !now.Before(due) {
			queue = append(queue, candidate{id, due})
		}
	}
	v.mu.Unlock()
	slices.SortFunc(queue, func(a, b candidate) int { return a.due.Compare(b.due) })
	for _, cnd := range queue {
		id := cnd.id
		epoch := epochs[id]
		l.pool.mu.Lock()
		rec := l.pool.history[id]
		deferProbe := rec != nil && (now.Before(rec.retry) || rec.syncing != nil)
		l.pool.mu.Unlock()
		if deferProbe {
			continue
		}
		v.mu.Lock()
		if v.active >= 2 {
			v.mu.Unlock()
			break
		}
		v.active++
		delete(v.urgent, id)
		legacy := v.legacy[id].After(now)
		v.next[id] = now.Add(mapInterval)
		v.mu.Unlock()
		go func() {
			defer func() { v.mu.Lock(); v.active--; v.mu.Unlock() }()
			cctx, cancel := context.WithTimeout(ctx, 4200*time.Millisecond)
			defer cancel()
			if l.coopPin(id) != epoch {
				return
			}
			net := l.localPeers()
			var reply mapExchange
			var err error
			if !legacy {
				query := l.mapRows(&net, l.ownerEpochs(), id, time.Now(), true)
				err = l.control(cctx, id, "directory.topology.v2", query, &reply)
				if errors.Is(err, c.ErrDenied) || errors.Is(err, c.ErrUnsupported) {
					v.mu.Lock()
					v.legacy[id] = time.Now().Add(time.Minute)
					v.mu.Unlock()
					legacy = true
				}
			}
			if legacy {
				query := l.mapRows(&net, l.ownerEpochs(), id, time.Now(), false)
				err = l.control(cctx, id, "directory.topology", query, &reply.Rows)
				if errors.Is(err, c.ErrDenied) || errors.Is(err, c.ErrUnsupported) {
					_ = l.refresh(cctx, id)
					return
				}
			}
			if err == nil && validateMap(reply.Rows, mapKey(id)) && l.coopPin(id) == epoch {
				v.remember(id, epoch, reply.Rows, time.Now())
				if !legacy {
					lan := l.TryLocalQUIC(cctx, id, reply.Local)
					if len(reply.ICE) == 12 && (!lan || l.ICELab()) {
						l.BeginICE(id, reply.ICE, func(ctx context.Context, offer mesh.ICEExchange) (mesh.ICEExchange, error) {
							var answer mesh.ICEExchange
							if l.coopPin(id) != epoch {
								return answer, c.ErrDenied
							}
							err := l.control(ctx, id, "directory.ice", offer, &answer)
							return answer, err
						}, l.iceNotify(id, epoch))
					}
					if !lan && len(reply.IPv6) > 0 {
						l.BeginIPv6(id, reply.IPv6, func(ctx context.Context, local []netip.AddrPort) error {
							if l.coopPin(id) != epoch {
								return c.ErrDenied
							}
							var started bool
							if err := l.control(ctx, id, "directory.ipv6", local, &started); err != nil {
								return err
							}
							if !started {
								return l.IPv6Declined()
							}
							return nil
						})
					}
				}
			} else if err != nil {
				v.mu.Lock()
				v.next[id] = time.Now().Add(2 * time.Second)
				v.mu.Unlock()
			}
		}()
	}
}
