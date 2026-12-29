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

func (l *meshLink) mapUpdates() <-chan struct{} {
	v := &l.view
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.updates == nil {
		v.updates = make(chan struct{}, 1)
	}
	return v.updates
}

type subnetMap struct {
	contacts map[string]time.Time

	updates                     chan struct{}
	registered, lostReservation bool
	ledger                      mapLedger
	oldVersion                  map[string]time.Time
	flying                      map[string]bool
	mu                          sync.Mutex
	legacy                      map[string]time.Time
	names                       map[string]mapIdentity
	reports                     map[string]mapReport
	next                        map[string]time.Time
	active                      int
	signature                   string
	lastChange                  time.Time
	urgent                      map[string]bool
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
	return validateRows(rows, expected, mapOrigins, mapFanout, mapEdges, mapHops, mapExpiry)
}
func validateRows(rows []mapRow, expected string, mapOrigins, mapFanout, mapEdges, mapHops int, mapExpiry time.Duration) bool {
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
	v.ledger.collect(best, epochs, exclude, now)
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
			if !found || old.Rev == 0 && (row.Age < old.Age || row.Age == old.Age && row.Hops < old.Hops) {
				best[row.ID] = row
			}
		}
	}
	// Remove stale reverse advertisements before traversing, otherwise an
	// obsolete bridge can pull its entire disconnected subtree into the view.
	for id, r := range best {
		if r.Rev == 0 {
			continue
		}
		stale := func(e mapEdge) bool {
			back, ok := best[e.To]
			if e.To == own.ID {
				back = own
			} else if !ok || back.Rev == 0 {
				return false
			}
			return !slices.ContainsFunc(back.Links, func(b mapEdge) bool { return b.To == id })
		}
		if slices.ContainsFunc(r.Links, stale) {
			r.Links = slices.DeleteFunc(slices.Clone(r.Links), stale)
			best[id] = r
		}
	}
	// An unavailable edge may carry a label but never a live subtree.
	labels := map[string]bool{}
	// Only include origins reachable from a current edge. Orphans cannot
	// advertise arbitrary devices, nor can stale loops sustain themselves.
	out := []mapRow{own}
	count := len(own.Links)
	limit, edges := rosterLimit, rosterEdges
	for pos := 0; pos < len(out) && len(out) < limit; pos++ {
		for _, e := range out[pos].Links {
			if e.Route == "offline" || e.Route == "pending" {
				labels[e.To] = true
				continue
			}
			row, ok := best[e.To]
			if !ok || len(out) >= limit || len(row.Links)+count > edges {
				continue
			}
			delete(best, e.To)
			out = append(out, row)
			count += len(row.Links)
		}
	}
	for id := range labels {
		if r, ok := best[id]; ok && r.Name != "" && len(out) < limit {
			r.Links = nil
			out = append(out, r)
		}
	}
	return out
}
func (l *meshLink) localRow(net *localNetwork, epochs map[string]string, full bool) mapRow {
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
		if (!p.Online && !full) || len(self.Links) >= rosterLimit {
			continue
		}
		route := p.Route
		if !p.Connected || route != "relay" && route != "direct" {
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
	slices.SortFunc(self.Links, func(a, b mapEdge) int { return strings.Compare(a.To, b.To) })
	return self
}
func (l *meshLink) mapRows(net *localNetwork, epochs map[string]string, except string, now time.Time, full bool) []mapRow {
	self := l.localRow(net, epochs, full)
	rows := l.view.snapshot(self, epochs, except, now)
	if dead := l.membership.hidden.Load(); dead != nil {
		rows = slices.DeleteFunc(rows, func(r mapRow) bool { return (*dead)[r.ID] })
		for i, r := range rows {
			rows[i].Links = slices.DeleteFunc(slices.Clone(r.Links), func(e mapEdge) bool { return (*dead)[e.To] })
		}
	}
	if except != "" {
		total := 0
		for i, r := range rows {
			if i >= mapOrigins || total >= mapEdges || r.Hops >= mapHops || r.Age >= mapExpiry.Milliseconds() {
				rows = rows[:i]
				break
			}
			rows[i].Rev = 0
			rows[i].Links = r.Links[:min(len(r.Links), mapFanout, mapEdges-total)]
			total += len(rows[i].Links)
		}
	}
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
				if n.name != "" {
					p.DisplayName = n.name
				}
				if !present[p.MapID] && !p.Online && len(rows) < rosterLimit && n.name != "" {
					rows = append(rows, mapRow{ID: p.MapID, Name: n.name, Hops: 1})
				}
			}
			p.Legacy = l.view.legacy[p.Node].After(now) || l.view.oldVersion[p.Node].After(now)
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
	l.maintainContacts(ctx)
	v := &l.view
	now := time.Now()
	v.mu.Lock()
	ready := v.active < 8
	v.mu.Unlock()
	if !ready {
		return
	}
	epochs := l.ownerEpochs()
	if len(epochs) == 0 {
		v.mu.Lock()
		v.ledger = mapLedger{}
		clear(v.reports)
		clear(v.names)
		clear(v.oldVersion)
		clear(v.next)
		clear(v.legacy)
		clear(v.urgent)
		v.signature = ""
		v.mu.Unlock()
		return
	}
	// Coalesce churn, but do not make a newly joined or renamed device
	// wait for two complete heartbeat intervals. Only the local paired links
	// contribute to this digest, never the age or order of forwarded rows.
	l.station.card.mu.RLock()
	selfName := l.station.card.approved.Name
	l.station.card.mu.RUnlock()
	projection := l.localPeers()
	peers := projection.Peers
	l.station.deviceNames(peers)

	chat := l.station.chatSummary("")
	if vs := l.station.vectors; vs != nil {
		if gpu := vs.gpu(); gpu != nil && gpu.Info().Ready() {
			chat += ":gpu"
		}
	}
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
		v.oldVersion = map[string]time.Time{}
		v.flying = map[string]bool{}
		v.legacy = map[string]time.Time{}
		v.urgent = map[string]bool{}
	}
	v.ledger.prune(epochs, now)
	v.ledger.balance(peers, epochs, v.reports, now)
	// A new WAN reservation changes the evidence that caused our backoff.
	// Recheck recent failed neighbours once, inside the existing control
	// budget. Do not dial the roster or mark a peer up on registration.
	restored := false
	if wan, ok := projection.WAN.(*mesh.WANStats); ok && wan != nil {
		if !wan.Reserved && v.registered {
			v.lostReservation = true
		}
		restored = wan.Reserved && v.lostReservation
		v.registered = wan.Reserved
		if restored {
			v.lostReservation = false
		}
	}
	entries := []string{selfName, chat}
	for _, p := range peers {
		if ep := epochs[p.Node]; ep != "" {
			name := v.names[p.Node]
			if restored && !p.Online && now.UnixMilli()-p.ObservedAt < rosterLife.Milliseconds() {
				v.urgent[p.Node] = true
				v.next[p.Node] = time.Time{}
			}
			entries = append(entries, p.Node+"|"+ep+"|"+p.Route+"|"+name.name)
		}
	}
	slices.Sort(entries)
	settle := 3 * time.Second
	if len(epochs) <= 2 {
		settle = 500 * time.Millisecond
	}
	if sig := strings.Join(entries, "\n"); sig != v.signature && now.Sub(v.lastChange) >= settle {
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
			delete(v.oldVersion, id)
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
		if v.flying[id] {
			continue
		}
		if v.urgent[id] || v.ledger.dirty(id, now) || !now.Before(due) {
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
		if restored && rec != nil && !rec.connected && now.Sub(rec.seen) < rosterLife && rec.seen.Before(now) {
			rec.retry = time.Time{}
		}
		deferProbe := rec != nil && (now.Before(rec.retry) || rec.syncing != nil)
		l.pool.mu.Unlock()
		if deferProbe {
			continue
		}
		v.mu.Lock()
		if v.active >= 8 {
			v.mu.Unlock()
			break
		}
		v.active++
		v.flying[id] = true
		v3 := !v.oldVersion[id].After(now)
		delete(v.urgent, id)
		legacy := v.legacy[id].After(now)
		v.next[id] = now.Add(mapInterval)
		v.mu.Unlock()
		go func() {
			defer func() { v.mu.Lock(); delete(v.flying, id); v.active--; v.mu.Unlock() }()
			cctx, cancel := context.WithTimeout(ctx, l.controlBudget(id, "directory.topology.v5", 4200*time.Millisecond))
			defer cancel()
			if l.coopPin(id) != epoch {
				return
			}
			net := l.localPeers()
			var reply mapExchange
			var err error
			modern := v3 && !legacy
			if modern {
				query := l.outbound(id, epoch, l.localRow(&net, l.ownerEpochs(), true))
				answer, callErr := l.transferMap(cctx, id, epoch, query)
				err = callErr
				if errors.Is(err, c.ErrDenied) || errors.Is(err, c.ErrUnsupported) {
					v.mu.Lock()
					v.oldVersion[id] = time.Now().Add(10 * time.Minute)
					v.mu.Unlock()
					modern = false
				} else if err == nil {
					err = l.acceptDelta(id, epoch, answer)
					reply = answer.mapExchange
				}
			}
			if !modern && !legacy {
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
			if err == nil && (modern || validateMap(reply.Rows, mapKey(id))) && l.coopPin(id) == epoch {
				if !modern {
					v.remember(id, epoch, reply.Rows, time.Now())
				}
				if !legacy {
					lan := l.TryLocalQUIC(cctx, id, reply.Local)
					l.negotiatePath(id, epoch, lan, reply.ICE, reply.IPv6, false)
				}
			} else if err != nil {
				v.mu.Lock()
				v.next[id] = time.Now().Add(2 * time.Second)
				v.mu.Unlock()
			}
		}()
	}
}

func (l *meshLink) negotiatePath(id, epoch string, lan bool, tag string, v6 []netip.AddrPort, contact bool) {
	var notify mesh.ICENotify
	if !contact {
		notify = l.iceNotify(id, epoch)
	}
	if len(tag) == 12 && (!lan || l.ICELab()) {
		l.BeginICE(id, tag, func(ctx context.Context, offer mesh.ICEExchange) (mesh.ICEExchange, error) {
			var answer mesh.ICEExchange
			if l.coopPin(id) != epoch {
				return answer, c.ErrDenied
			}
			if contact {
				offer.ContactOnly()
			}
			err := l.control(ctx, id, "directory.ice", offer, &answer)
			if contact {
				answer.ContactOnly()
			}
			return answer, err
		}, notify)
	}
	if !lan && len(v6) > 0 {
		l.BeginIPv6(id, v6, func(ctx context.Context, local []netip.AddrPort) error {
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

type contactPath struct {
	ICE  string
	IPv6 []netip.AddrPort
}

func (l *meshLink) contact(p c.Principal) bool {
	return p.Audience == "member" && managedOwner(l.station.host.Owner) && managedOwner(p.Subject) && validManagedNode(p.Node, p.Subject) && p.Subject != l.station.host.Owner && !l.station.leaving.Load() && !l.retired(p.Node) && l.station.coopEpoch(p.Node) != ""
}

// A recent relay stream, not a row in the address book, triggers negotiation.
// A distinct schedule avoids populating the subnet ledger with other users.
func (l *meshLink) maintainContacts(ctx context.Context) {
	if !managedOwner(l.station.host.Owner) || ctx.Err() != nil {
		return
	}
	v := &l.view
	now := time.Now()
	for _, p := range l.TrustedPeers() {
		if p.Audience != "member" || l.HasDirectPath(p.Node) || now.Sub(l.RelayActivity(p.Node)) > time.Minute {
			continue
		}
		id, epoch := p.Node, l.station.coopEpoch(p.Node)
		if epoch == "" || l.retired(id) {
			continue
		}
		v.mu.Lock()
		if v.contacts == nil {
			v.contacts = map[string]time.Time{}
		}
		// An exchange also uses the relay. Its own traffic must not keep
		// an idle contact alive forever. Require activity beyond this round.
		if !l.RelayActivity(id).After(v.contacts[id]) || v.active >= 8 {
			v.mu.Unlock()
			continue
		}
		v.contacts[id] = now.Add(15 * time.Second)
		v.active++
		v.mu.Unlock()
		go func() {
			defer func() { v.mu.Lock(); v.active--; v.mu.Unlock() }()
			call, stop := context.WithTimeout(ctx, l.controlBudget(id, "directory.contact.path", 3*time.Second))
			defer stop()
			var x contactPath
			if l.station.coopEpoch(id) == epoch && l.control(call, id, "directory.contact.path", nil, &x) == nil && len(x.IPv6) <= 2 && l.station.coopEpoch(id) == epoch {
				l.negotiatePath(id, epoch, false, x.ICE, x.IPv6, true)
			}
		}()
	}
}
