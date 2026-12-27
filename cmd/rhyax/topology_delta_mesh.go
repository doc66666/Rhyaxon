//go:build mesh

package main

import (
	"crypto/rand"
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// These are display records, never routes, addresses or introductions. One
// copy per origin. Only paired neighbours have a cursor, not every member.
const (
	rosterLimit = 2048
	rosterEdges = 32768
	rosterLife  = 3 * time.Minute
)

type mapDelta struct {
	// Set only after decoding a valid v5 envelope. Apply under the same
	// lock as the session reset, not from a stale in-flight RPC cursor.
	ackBody uint64
	Want    []string `json:"want,omitempty"`
	GPU     *bool    `json:"gpu,omitempty"`
	mapExchange
	Session string `json:"session"`
	For     string `json:"for,omitempty"`
	Through uint64 `json:"through,omitempty"`
	Ack     uint64 `json:"ack,omitempty"`
	Chat    string `json:"chat,omitempty"`
}
type originRecord struct {
	row        mapRow
	via, epoch string
	at         time.Time
	index      uint64
}
type mapCursor struct {
	plainUntil, v4Until time.Time
	remoteHas           uint64
	covered             bool
	want                map[string]bool
	asked               uint64
	epoch, session      string
	sent, received      uint64
	offered             uint64
	last                time.Time
}
type mapLedger struct {
	// On loss of a first hop other neighbours may still have a valid copy
	// previously learnt through us. Request only holes along the new graph.
	repairUntil    time.Time
	session        string
	index          uint64
	own            mapRow
	pulse          time.Time
	unchangedSince uint64
	origins        map[string]originRecord
	peers          map[string]*mapCursor
}

func (db *mapLedger) cursor(id, epoch string) *mapCursor {
	if db.peers == nil {
		db.session = rand.Text()[:16]
		db.peers = map[string]*mapCursor{}
		db.origins = map[string]originRecord{}
	}
	if p := db.peers[id]; p != nil && p.epoch == epoch {
		return p
	}
	p := &mapCursor{epoch: epoch}
	db.peers[id] = p
	return p
}
func (db *mapLedger) prune(epochs map[string]string, now time.Time) {
	for id, p := range db.peers {
		if epochs[id] != p.epoch {
			delete(db.peers, id)
		}
	}
	for id, o := range db.origins {
		if epochs[o.via] != o.epoch || now.Sub(o.at) >= rosterLife {
			if epochs[o.via] != o.epoch {
				db.repairUntil = now.Add(rosterLife)
			}
			delete(db.origins, id)
		}
	}
}
func (db *mapLedger) collect(best map[string]mapRow, epochs map[string]string, exclude string, now time.Time) {
	db.prune(epochs, now)
	for id, o := range db.origins {
		if o.via == exclude {
			continue
		}
		row := o.row
		row.Age = max(0, now.Sub(o.at).Milliseconds())
		best[id] = row
	}
}
func (db *mapLedger) holes(now time.Time) []string {
	if !now.Before(db.repairUntil) {
		return nil
	}
	seen := map[string]bool{db.own.ID: true}
	q := []mapRow{db.own}
	var missing []string
	for i := 0; i < len(q); i++ {
		for _, e := range q[i].Links {
			if seen[e.To] || e.Route == "offline" || e.Route == "pending" {
				continue
			}
			seen[e.To] = true
			if o, ok := db.origins[e.To]; ok {
				q = append(q, o.row)
			} else if i > 0 {
				missing = append(missing, e.To)
				if len(missing) == 96 {
					return missing
				}
			}
		}
	}
	return missing
}

// A direct neighbour already receives its hub's own row. It discards
// third-party copies on merge, so avoid sending that large row along the
// perimeter. An explicit repair request always takes precedence.
func (db *mapLedger) forwardTo(r originRecord, id string, p *mapCursor, now time.Time) bool {
	if r.via == id {
		return false
	}
	if len(r.row.Links) < mapHub {
		return true
	}
	peer := db.origins[mapKey(id)]
	if peer.via != id || peer.epoch != p.epoch || now.Sub(peer.at) >= rosterLife {
		return true
	}
	return !slices.ContainsFunc(peer.row.Links, func(e mapEdge) bool {
		return e.To == r.row.ID && (e.Route == "relay" || e.Route == "direct")
	})
}

func (db *mapLedger) dirty(id string, now time.Time) bool {
	p := db.peers[id]
	minGap := 800 * time.Millisecond
	if len(db.peers) == 2 {
		minGap = 100 * time.Millisecond
	}
	if p == nil || now.Sub(p.last) < minGap {
		return false
	}
	if p.asked < db.index && len(db.holes(now)) > 0 {
		return true
	}
	if (p.covered || p.sent >= db.index) && len(p.want) == 0 {
		return false
	}
	// The peer can acknowledge a reply only in its next request. Give it
	// time to do so. Newer changes, repairs and due probes still go through.
	// Never treat an unconfirmed offer as an acknowledgement.
	floor := p.sent
	if now.Sub(p.last) < 4*time.Second {
		floor = max(floor, p.offered)
	}
	for _, r := range db.origins {
		if p.want[r.row.ID] || r.index > floor && db.forwardTo(r, id, p, now) {
			return true
		}
	}
	return false
}
func (db *mapLedger) packet(id, epoch string, own mapRow, now time.Time) mapDelta {
	p := db.cursor(id, epoch)
	changed := db.own.Rev == 0 || db.own.Name != own.Name || !slices.Equal(db.own.Links, own.Links)
	if changed || now.Sub(db.pulse) >= 65*time.Second {
		own.Rev = max(uint64(now.UnixMicro()), db.own.Rev+1)
		if changed {
			db.unchangedSince = own.Rev
		}
		db.own = own
		db.pulse = now
	}
	d := mapDelta{Session: db.session, For: p.session, Ack: p.received, Through: db.index}
	d.Rows = []mapRow{db.own}
	d.Want = db.holes(now)
	p.asked = db.index
	if p.covered {
		// Keep the direct heartbeat and repair requests, but do not
		// acknowledge data we did not send. Loss of the alternate path
		// automatically resumes from the real cursor.
		d.Through = p.sent
		if len(p.want) == 0 {
			p.last = now
			return d
		}
	}
	var changes []originRecord
	for _, r := range db.origins {
		if (p.want[r.row.ID] || !p.covered && r.index > p.sent && db.forwardTo(r, id, p, now)) && r.row.Hops < rosterLimit && now.Sub(r.at) < rosterLife {
			changes = append(changes, r)
		}
	}
	slices.SortFunc(changes, func(a, b originRecord) int { return int(a.index) - int(b.index) })
	// Bound one RPC even with long user labels. Later changes resume after ack.
	cost := len(own.Links)*64 + 1200
	for _, o := range changes {
		cost += len(o.row.Links)*64 + 180 + 6*len(o.row.Name)
		if cost > 300<<10 {
			d.Through = min(d.Through, o.index-1)
			break
		}
		r := o.row
		r.Age = max(0, now.Sub(o.at).Milliseconds())
		d.Rows = append(d.Rows, r)
	}
	p.want = nil
	p.offered = d.Through
	p.last = now
	return d
}
func (db *mapLedger) merge(id, epoch, self string, epochs map[string]string, d mapDelta, now time.Time) (expedite bool) {
	p := db.cursor(id, epoch)
	if p.session != d.Session {
		p.session = d.Session
		p.sent, p.received, p.offered, p.remoteHas = 0, 0, 0, 0
		p.covered = false
		p.want = nil
	}
	if d.ackBody > p.remoteHas && d.ackBody <= db.own.Rev {
		p.remoteHas = d.ackBody
	}
	if len(d.Want) > 0 {
		p.want = make(map[string]bool, len(d.Want))
		for _, key := range d.Want {
			p.want[key] = true
		}
	}
	if d.For == db.session && d.Ack <= db.index {
		p.sent = max(p.sent, d.Ack)
	}
	p.received = max(p.received, d.Through)
	adjacent := map[string]bool{self: true}
	for peer := range epochs {
		adjacent[mapKey(peer)] = true
	}
	for i, r := range d.Rows {
		if i != 0 && adjacent[r.ID] {
			continue
		}
		old, exists := db.origins[r.ID]
		if !exists && len(db.origins) >= rosterLimit-1 {
			continue
		}
		if exists && old.row.Rev >= r.Rev && !(i == 0 && (old.via != id || old.epoch != epoch)) {
			continue
		}
		// New information on a narrow path merits a fast relay. Routine
		// renewals can ride the next tick unless already a third of the
		// way through their lifetime on a long path.
		if !exists || old.row.Name != r.Name || !slices.Equal(old.row.Links, r.Links) || r.Age >= (rosterLife/3).Milliseconds() {
			expedite = true
		}
		r.Hops++
		db.index++
		db.origins[r.ID] = originRecord{r, id, epoch, now.Add(-time.Duration(r.Age) * time.Millisecond), db.index}
	}
	return expedite
}
func (l *meshLink) outbound(id, epoch string, own mapRow) mapDelta {
	v := &l.view
	v.mu.Lock()
	d := v.ledger.packet(id, epoch, own, time.Now())
	v.mu.Unlock()
	if vs := l.station.vectors; vs != nil && vs.permission(id) != "" {
		gpu := vs.gpu()
		ready := gpu != nil && gpu.Info().Ready()
		d.GPU = &ready
	}
	if l.station.chatAllowed(id) {
		d.Chat = l.station.chatSummary(id)
	}
	return d
}
func (l *meshLink) acceptDelta(id, epoch string, d mapDelta) error {
	epochs := l.ownerEpochs()
	if epoch == "" || epochs[id] != epoch {
		return c.ErrDenied
	}
	if len(d.Want) > 96 || len(d.Session) != 16 || len(d.For) > 16 || len(d.Chat) > 64 || !validateRows(d.Rows, mapKey(id), rosterLimit, rosterLimit, rosterEdges, rosterLimit, rosterLife) {
		return c.ErrInvalid
	}
	for _, id := range d.Want {
		if !validMapKey(id) {
			return c.ErrInvalid
		}
	}
	for _, r := range d.Rows {
		if r.Rev == 0 {
			return c.ErrInvalid
		}
	}
	now := time.Now()
	v := &l.view
	v.mu.Lock()
	delete(v.oldVersion, id)
	delete(v.legacy, id)
	expedite := v.ledger.merge(id, epoch, mapKey(l.station.host.Node), epochs, d, now)
	if len(epochs) == 2 && expedite {
		select {
		case v.updates <- struct{}{}:
		default:
		}
	}
	r := v.ledger.origins[mapKey(id)]
	if v.names == nil {
		v.names = map[string]mapIdentity{}
	}
	v.names[id] = mapIdentity{epoch, r.row.Name, now}
	if v.reports == nil {
		v.reports = map[string]mapReport{}
	}
	v.reports[id] = mapReport{epoch, now, nil}
	v.mu.Unlock()
	if vs := l.station.vectors; vs != nil && d.GPU != nil && vs.permission(id) == epoch {
		vs.mu.Lock()
		old := vs.peers[id]
		if !*d.GPU {
			vs.peers[id] = vectorPeer{epoch: epoch, checked: now}
		} else if !old.info.Ready() {
			delete(vs.peers, id)
		}
		vs.mu.Unlock()
	}
	l.station.roomHint(id, epoch, d.Chat)
	return nil
}
func (l *meshLink) exchangeDelta(p c.Principal, raw []byte, format string) (any, error) {
	if p.Subject != l.station.host.Owner || p.Audience != "own-device" || !managedOwner(p.Subject) {
		return nil, c.ErrDenied
	}
	epochs := l.ownerEpochs()
	epoch := epochs[p.Node]
	var d mapDelta
	if len(raw) > 384<<10 {
		return nil, c.ErrInvalid
	}
	var known uint64
	if format == "directory.topology.v5" {
		var f hubFrame
		if decodeLocal(raw, &f) != nil {
			return nil, c.ErrInvalid
		}
		var err error
		d, err = l.view.unpackHub(p.Node, epoch, f)
		if err != nil {
			return nil, err
		}
		known = f.Known
	} else if format == "directory.topology.v4" {
		var f topologyFrame
		if decodeLocal(raw, &f) != nil {
			return nil, c.ErrInvalid
		}
		var err error
		d, err = f.unpack()
		if err != nil {
			return nil, err
		}
	} else if decodeLocal(raw, &d) != nil {
		return nil, c.ErrInvalid
	}
	if err := l.acceptDelta(p.Node, epoch, d); err != nil {
		return nil, err
	}
	if pin := l.Pin(p.Node); pin != "" && l.coopPin(p.Node) == epoch {
		l.pool.mu.Lock()
		l.pool.observeLocked(p.Node, pin, nil, 0)
		l.pool.mu.Unlock()
	} else {
		return nil, c.ErrDenied
	}
	net := l.localPeers()
	answer := l.outbound(p.Node, epoch, l.localRow(&net, epochs, true))
	if !l.HasDirectPath(p.Node) || l.ICELab() {
		answer.ICE = l.ICENetwork()
	}
	if !l.HasDirectPath(p.Node) {
		answer.Local = l.LocalQUICCandidates()
		answer.IPv6 = l.IPv6Candidates()
	}
	if format != "directory.topology.v3" {
		// Crossed requests in a cycle often contain identical updates. A
		// request proves the sender already has each of its advertised rows.
		answer.omitEcho(d)
		if format == "directory.topology.v5" {
			return l.view.packHub(answer, d.Rows[0].Rev, known)
		}
		return packTopology(answer)
	}
	return answer, nil
}

func (d *mapDelta) omitEcho(request mapDelta) {
	if len(d.Rows) < 2 || len(request.Rows) < 2 {
		return
	}
	seen := make(map[string]uint64, len(request.Rows))
	for _, r := range request.Rows[1:] {
		seen[r.ID] = r.Rev
	}
	d.Rows = slices.DeleteFunc(d.Rows, func(r mapRow) bool {
		return r.Hops > 0 && r.Rev <= seen[r.ID] && !slices.Contains(request.Want, r.ID)
	})
}
