//go:build mesh

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

const directoryTTL = 30 * time.Second

// Notification loss is harmless. Each wake-up and the regular maintenance
// tick read a fresh snapshot. Do not derive authority from event contents.
func (l *meshLink) networkChanges(ctx context.Context) <-chan struct{} {
	events, unsubscribe := l.Subscribe(64)
	changed := make(chan struct{}, 1)
	go func() {
		defer unsubscribe()
		for {
			select {
			case <-ctx.Done():
				return
			case <-l.pool.ctx.Done():
				return
			case _, ok := <-events:
				if !ok {
					return
				}
				select {
				case changed <- struct{}{}:
				default:
				}
			}
		}
	}()
	return changed
}

// The UI and model read only this local projection. Cached grants are display
// hints. Admission and each new assignment still go to the pinned issuer.
func (l *meshLink) localPeers() localNetwork {
	p := l.pool
	p.mu.Lock()
	snap := l.Snapshot()
	known := snap.TrustedPeers
	current := make(map[string]mesh.TrustedPeer, len(known))
	pins := make(map[string]string, len(known))
	ids := make([]string, 0, len(known))
	for _, peer := range known {
		current[peer.Node] = peer
		pins[peer.Node] = mesh.Fingerprint(peer.PublicKey)
		ids = append(ids, peer.Node)
		if old, ok := l.known[peer.Node]; ok {
			// Re-pairing starts a new trust epoch even for an unchanged key.
			if !peer.PairedAt.Equal(old.PairedAt) {
				delete(p.history, peer.Node)
			} else if r := p.history[peer.Node]; r != nil && peer.AddressSeq > old.AddressSeq &&
				!slices.Equal(old.Addresses, peer.Addresses) {
				// A signed new route can bypass the old route's cooldown.
				// Repeated beacons for the same address must not defeat backoff.
				r.failures, r.retry = 0, time.Time{}
				r.estimates = nil
				r.latency = 0
				r.suspectSince = time.Time{}
			}
		}
	}
	l.known = current
	now := time.Now()
	connected := make(map[string]bool)
	// One-shot probes can take a different path from the live business
	// session. Prefer the pooled sender, then an authenticated live mux.
	live := make(map[string]mesh.SessionSnapshot)
	for _, sess := range snap.Sessions {
		if !sess.Closed && !sess.ReadOnly && !sess.PeerForwarded {
			connected[sess.Peer] = true
			if old, ok := live[sess.Peer]; !ok || old.Inbound && !sess.Inbound || old.Inbound == sess.Inbound && sess.StartedAt.After(old.StartedAt) {
				live[sess.Peer] = sess
			}
			// An authenticated inbound mux is visible before its first RPC.
			// A later failure must still supersede this handshake.
			if sess.Inbound && pins[sess.Peer] != "" && !sess.StartedAt.Before(current[sess.Peer].PairedAt) {
				r := p.recordFor(sess.Peer, pins[sess.Peer])
				if sess.StartedAt.After(r.seen) {
					r.confirmLocked(sess.StartedAt)
				}
			}
		}
	}
	for id, v := range p.peers {
		// A task-only endpoint is absent from the paired directory by
		// design. Leave it to the ordinary pool reaper while its issuer
		// is trusted. Never include it in discovery or directory output.
		if v.route != nil && pins[v.route.leader] != "" && l.validEndpoint(id, v) {
			continue
		}
		if v.route != nil || v.pin != pins[id] {
			p.retireLocked(id, v)
		} else if v.session != nil {
			if state := v.session.State(); !state.Closed && !state.ReadOnly {
				live[id] = state
			}
		}
	}
	for id, r := range p.history {
		if r.pin != pins[id] && p.peers[id] == nil {
			delete(p.history, id)
		}
	}
	net := localNetwork{Peers: make([]localPeer, 0, len(ids)), Stats: p.stats}
	wan := l.WANStatus()
	if wan != nil {
		net.WAN = wan
		for _, id := range ids {
			direct := wan.LastAuthenticated(current[id])
			seen := direct
			if via := wan.LastRelay(current[id]); via.After(seen) {
				seen = via
			}
			if seen.IsZero() {
				continue
			}
			r := p.recordFor(id, pins[id])
			if seen.After(r.seen) {
				r.confirmLocked(seen)
			}
			connected[id] = r.connected && (connected[id] || !direct.IsZero())
		}
	}
	ranked := p.rankLocked(ids, now)
	add := func(id, tier string) {
		peer := localPeer{VisiblePeer: c.VisiblePeer{Node: id, Route: "unknown"}, Subject: current[id].Subject, Tier: tier, Connected: connected[id]}
		peer.DirectFamily, peer.PunchAttempts, peer.PunchTimeouts = wan.DirectEvidence(current[id])
		if sample := l.RouteSample(current[id]); sample != nil {
			peer.Sample = sample
		}
		epoch := pairingPin(current[id])
		peer.ChatEpoch = l.station.chatEpoch(id, epoch)
		if current[id].Audience == "own-device" && peer.Subject == l.station.host.Owner && validManagedNode(id, peer.Subject) {
			peer.ownerEpoch = epoch
		}
		if v, ok := l.station.chat.threads.Load(peer.ChatEpoch); ok {
			t := v.(*chatThread)
			peer.ChatVersion = t.version[0].Load()
			peer.NodeVersion = t.version[1].Load()
			peer.ReadCount = t.readCount.Load()
			peer.Incoming = t.incoming.Load()
		}
		if r := p.history[id]; r != nil {
			peer.measuredCost = r.forwardCost(now)
			if r.lastHelper != "" && now.Sub(r.viaAt) < directoryTTL {
				peer.LastHelper = r.lastHelper
				peer.ViaAt = r.viaAt.UnixMilli()
			}
			if !r.seen.IsZero() {
				peer.ObservedAt = r.seen.UnixMilli()
				switch {
				case now.Sub(r.seen) > directoryTTL && wan.LastAuthenticated(current[id]).IsZero():
					peer.Route = "stale"
				case r.connected:
					peer.Online = true
					peer.Route = "direct"
					session, open := live[id]
					switch {
					case !wan.LastAuthenticated(current[id]).IsZero():
						// The pool promotes new work immediately. A leased lighthouse
						// transfer may be draining in parallel, and remains individually labelled.
						peer.Route = "direct"
					case open && !session.Inbound:
						if session.Relayed {
							peer.Route = "relay"
						}
					case now.Sub(wan.LastOutboundTCP(current[id])) < directoryTTL:
						// Reverse control traffic cannot overwrite our outbound path.
						peer.Route = "direct"
					case wan.Relayed(current[id]) && now.Sub(wan.LastRelay(current[id])) < directoryTTL:
						peer.Route = "relay"
					case open:
						if session.Relayed {
							peer.Route = "relay"
						}
					case wan.Relayed(current[id]):
						peer.Route = "relay"
					}
				default:
					peer.Route = "offline"
				}
			}
			peer.directoryStale = !r.synced.IsZero() && (now.Sub(r.synced) >= directoryTTL || r.dirty != 0)
			if peer.Online && !r.synced.IsZero() && !peer.directoryStale {
				for _, g := range r.shares {
					if g.Peer == l.station.host.Node && g.Expires.After(now) {
						peer.Shares = append(peer.Shares, g)
					}
				}
			}
		}
		peer.Connected = peer.Connected && peer.Online
		net.Peers = append(net.Peers, peer)
	}
	for i, e := range ranked {
		tier := "standby"
		if i < p.policy.low {
			tier = "neighbor"
		}
		add(e.id, tier)
	}
	for _, id := range ids {
		if r := p.history[id]; r != nil && now.Before(r.retry) {
			add(id, "cooldown")
		}
	}
	p.mu.Unlock()
	l.view.mu.Lock()
	for i := range net.Peers {
		peer := &net.Peers[i]
		if n, ok := l.view.names[peer.Node]; ok && peer.ownerEpoch != "" && n.epoch == peer.ownerEpoch {
			peer.DisplayName = n.name
		}
	}
	l.view.mu.Unlock()
	return net
}

type syncQuery struct{ Digest string }
type syncAnswer struct {
	WorkerTime int64  `json:",omitempty"`
	Methods    uint64 `json:",omitempty"`
	Routes     uint64 `json:",omitempty"`
	Digest     string
	Shares     []bridge.Share `json:",omitempty"`
}

func directoryDigest(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (l *meshLink) iceNotify(id, epoch string) mesh.ICENotify {
	return func(ctx context.Context, report mesh.ICEReport) {
		if l.coopPin(id) == epoch {
			_ = l.control(ctx, id, "directory.ice.report", report, nil)
		}
	}
}

func (l *meshLink) directoryRPC(ctx context.Context, p c.Principal, r c.Request) (any, error) {
	pin := l.Pin(p.Node)
	if pin == "" {
		return nil, c.ErrDenied
	}
	switch r.Capability {
	case "directory.resolve":
		if p.Subject != l.station.host.Owner || p.Audience != "own-device" || !managedOwner(p.Subject) || l.ownerEpochs()[p.Node] == "" {
			return nil, c.ErrDenied
		}
		var key string
		if len(r.Arguments) > 128 || decodeLocal(r.Arguments, &key) != nil || !validMapKey(key) {
			return nil, c.ErrInvalid
		}
		for id := range l.ownerEpochs() {
			if id != p.Node && mapKey(id) == key {
				return id, nil
			}
		}
		return nil, c.ErrNotFound
	case "directory.contact.path":
		if !l.contact(p) {
			return nil, c.ErrDenied
		}
		return contactPath{l.ICENetwork(), l.IPv6Candidates()}, nil
	case "directory.ice", "directory.ice.report":
		contact := r.Capability == "directory.ice" && l.contact(p)
		if (!contact && (p.Subject != l.station.host.Owner || p.Audience != "own-device" || !managedOwner(p.Subject) || l.ownerEpochs()[p.Node] == "")) || len(r.Arguments) > 3072 {
			return nil, c.ErrDenied
		}
		if r.Capability == "directory.ice.report" {
			var report mesh.ICEReport
			if decodeLocal(r.Arguments, &report) != nil {
				return nil, c.ErrInvalid
			}
			return true, l.RecordICE(p.Node, report)
		}
		var offer mesh.ICEExchange
		if decodeLocal(r.Arguments, &offer) != nil {
			return nil, c.ErrInvalid
		}
		if contact {
			offer.ContactOnly()
			x, err := l.AnswerICE(p.Node, offer, nil)
			x.ContactOnly()
			return x, err
		}
		return l.AnswerICE(p.Node, offer, l.iceNotify(p.Node, l.coopPin(p.Node)))
	case "directory.ipv6":
		if !l.contact(p) && (p.Subject != l.station.host.Owner || p.Audience != "own-device" || !managedOwner(p.Subject) || l.ownerEpochs()[p.Node] == "") {
			return nil, c.ErrDenied
		}
		var candidates []netip.AddrPort
		if len(r.Arguments) > 256 || decodeLocal(r.Arguments, &candidates) != nil || len(candidates) == 0 || len(candidates) > 2 {
			return nil, c.ErrInvalid
		}
		return l.BeginIPv6(p.Node, candidates, nil), nil
	case "directory.topology.v5", "directory.topology.v4", "directory.topology.v3":
		return l.exchangeDelta(p, r.Arguments, r.Capability)
	case "directory.topology.v2":
		return l.exchangeMap(p, r.Arguments, true)
	case "directory.topology":
		return l.topologyRPC(p, r.Arguments)
	case "directory.methods", "directory.method.fetch":
		if p.Subject != l.station.host.Owner || p.Audience != "own-device" {
			return nil, c.ErrDenied
		}
		return l.methodRPC(p.Node, r)
	case "directory.chat", "directory.chat.read", "directory.chat.deliver", "directory.chat.owner.rooms", "directory.chat.owner.page", "directory.chat.owner.file", "directory.chat.owner.submit", "directory.chat.owner.read":
		return l.station.chatRPC(ctx, p, r)
	case "directory.experience":
		if len(r.Arguments) != 0 || p.Subject != l.station.host.Owner || p.Audience != "own-device" {
			return nil, c.ErrDenied
		}
		return l.capabilitySnapshot(p.Node)
	case "directory.desk":
		if p.Subject != l.station.host.Owner || p.Audience != "own-device" {
			return nil, c.ErrDenied
		}
		var q deskRequest
		if decodeLocal(r.Arguments, &q) != nil {
			return nil, c.ErrInvalid
		}
		if q.Action == "member.left" || q.Action == "member.notice" || q.Action == "member.bridge" || q.Action == "member.return" {
			return l.memberRPC(ctx, p.Node, q)
		}
		if q.Action == "own.workStatus" {
			if l.station.workEpoch(p) == "" {
				return nil, c.ErrDenied
			}
			return workStatus{Paused: l.station.ownWorkPaused(), ProfileReady: l.station.card.version() != 0, Slots: l.station.localResources().Slots}, nil
		}
		if q.Action == "own.refer" || q.Action == "own.accept" {
			return l.serveIntroduction(ctx, p.Node, q)
		}
		return l.station.serveDesk(ctx, p.Node, q)
	case "directory.changed", "directory.pulse":
		if len(r.Arguments) != 0 {
			return nil, c.ErrInvalid
		}
		l.pool.mu.Lock()
		record := l.pool.recordFor(p.Node, pin)
		// A periodic pulse heals a lost notice/restart. Fresh selections
		// must not disappear while an unchanged grant is being verified.
		if r.Capability == "directory.changed" || time.Since(record.synced) >= directoryTTL {
			record.dirty++
		}
		record.retry = time.Time{} // an authenticated inbound notice supersedes backoff
		l.pool.mu.Unlock()
		if r.Capability == "directory.changed" {
			l.invalidateHints(p.Node)
			// A change may concern a different resource. Method reads still
			// check the actual grant at the publisher on every preview/adoption.
		}
		return true, nil
	case "directory.sync":
		var q syncQuery
		if decodeLocal(r.Arguments, &q) != nil || len(q.Digest) > 64 {
			return nil, c.ErrInvalid
		}
		grants := userShares(l.station.host.List(p.Node))
		ans := syncAnswer{Digest: directoryDigest(grants)}
		if p.Subject == l.station.host.Owner && p.Audience == "own-device" {
			ans.WorkerTime = time.Now().UnixMilli()
			ans.Routes = l.routeVersions()[p.Node]
			ans.Methods = l.methodVersions()[p.Node]
		}
		if ans.Digest != q.Digest {
			ans.Shares = grants
		}
		return ans, nil
	case "directory.find":
		if p.Subject != l.station.host.Owner {
			return nil, c.ErrDenied
		}
		var q relayQuery
		if decodeLocal(r.Arguments, &q) != nil {
			return nil, c.ErrInvalid
		}
		return l.introduce(ctx, p.Node, q)
	}
	return nil, c.ErrUnsupported
}

// Short authenticated control messages must never create, protect or warm
// a business session. Count application payloads, not TLS framing.
type controlLink struct {
	*mesh.Node
	link *meshLink
}

func (t controlLink) Send(ctx context.Context, who c.Principal, r c.Request) (c.Receipt, error) {
	if t.link.pool.ctx.Err() != nil {
		return c.Receipt{}, c.ErrOffline
	}
	pin := t.link.Pin(r.To)
	if pin == "" {
		return c.Receipt{}, c.ErrDenied
	}
	via := !t.Node.RelayActivity(r.To).IsZero() && !t.Node.HasDirectPath(r.To)
	t.link.pool.mu.Lock()
	key := t.link.pool.controlKeyLocked(r.To, r.Capability, via)
	t.link.pool.mu.Unlock()
	start := time.Now()
	out, err := t.Node.Send(ctx, who, r)
	if t.link.Pin(r.To) != pin {
		return c.Receipt{}, c.ErrDenied
	}
	p := t.link.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.DirectChecks++
	p.stats.DirectoryBytes += int64(len(r.Arguments))
	if out.Result != nil {
		p.stats.DirectoryBytes += int64(len(out.Result.Data))
	}
	if err == nil || errors.Is(err, c.ErrOffline) || errors.Is(err, context.DeadlineExceeded) {
		if err != nil {
			if h := p.history[r.To]; h != nil && h.connected && h.seen.After(start) {
				return out, err
			}
			if fresh := t.Node.RelayActivity(r.To); fresh.After(start) {
				return out, err
			}
		}
		p.observeControlLocked(r.To, pin, key, start, err)
	}
	return out, err
}
func (l *meshLink) control(ctx context.Context, to, op string, in, out any) error {
	return l.station.host.Call(ctx, controlLink{l.Node, l}, to, bridge.Share{Task: "directory"}, op, in, out)
}
func (l *meshLink) probeOffline(ctx context.Context, id, pin string) bool {
	probe, stop := context.WithTimeout(ctx, l.controlBudget(id, "share.list", 1100*time.Millisecond))
	defer stop()
	var out []bridge.Share
	err := l.control(probe, id, "share.list", bridge.DirectoryFilter{Kind: "heartbeat"}, &out)
	if ctx.Err() != nil || l.Pin(id) != pin || (!errors.Is(err, c.ErrOffline) && !errors.Is(err, context.DeadlineExceeded)) {
		return false
	}
	l.pool.mu.Lock()
	defer l.pool.mu.Unlock()
	r := l.pool.history[id]
	return r != nil && r.pin == pin && !r.connected
}

// Collapse concurrent manual, maintenance and search refreshes. A change
// arriving during a read remains dirty for the next pass.
func (l *meshLink) refresh(ctx context.Context, id string) error {
	pin := l.Pin(id)
	if pin == "" {
		return c.ErrDenied
	}
	p := l.pool
	p.mu.Lock()
	r := p.recordFor(id, pin)
	if done := r.syncing; done != nil {
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return r.syncErr
	}
	r.syncing = make(chan struct{})
	version, digest := r.dirty, r.digest
	p.mu.Unlock()
	var reply syncAnswer
	probe, cancel := context.WithTimeout(ctx, l.controlBudget(id, "directory.sync", 1500*time.Millisecond))
	defer cancel()
	started := time.Now()
	err := l.control(probe, id, "directory.sync", syncQuery{digest}, &reply)
	finished := time.Now()
	if errors.Is(err, c.ErrUnsupported) || errors.Is(err, c.ErrDenied) {
		// Existing V1 hosts authorize share.list independently, per caller.
		err = l.control(probe, id, "share.list", nil, &reply.Shares)
		reply.Shares = userShares(reply.Shares)
		reply.Digest = directoryDigest(reply.Shares)
	}
	if err == nil && (reply.Digest == "" || len(reply.Digest) > 64 || len(reply.Shares) > 64 || l.Pin(id) != pin) {
		err = c.ErrDenied
	}
	if err != nil {
		reply.Routes = 0
	}
	l.syncHints(probe, id, reply.Routes)
	if err == nil {
		l.syncMethods(ctx, id, reply.Methods)
	}
	p.mu.Lock()
	stale := r.dirty != version
	if err == nil {
		if reply.Digest != digest || reply.Shares != nil {
			r.shares = reply.Shares
		}
		r.digest = reply.Digest
		r.synced = finished
		r.leaseLag = projectClockLag(started, finished, reply.WorkerTime)
		if r.dirty == version {
			r.dirty = 0
		}
	} else if !(r.connected && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, c.ErrOffline) || errors.Is(err, context.Canceled))) {
		r.digest = ""
		r.shares = nil
		if !time.Now().Before(r.retry) {
			r.retry = time.Now().Add(5 * time.Second)
		}
	}
	r.syncErr = err
	close(r.syncing)
	r.syncing = nil
	p.mu.Unlock()
	if stale {
		l.invalidateHints(id)
	}
	return err
}

// Account for a slow worker clock without extending any local takeover
// deadline. Missing, stale or high-latency samples use the original protocol.
func (l *meshLink) projectLeaseLag(id, pin string) time.Duration {
	l.pool.mu.Lock()
	defer l.pool.mu.Unlock()
	r := l.pool.history[id]
	if pin == "" || r == nil || r.pin != pin || r.syncErr != nil || time.Since(r.synced) >= directoryTTL {
		return 0
	}
	return r.leaseLag
}

// A grant can lose a single peripheral without changing its ID. Include the
// public status in the recipient's change key, but ignore sampling timestamps.
func directoryGrantKey(g bridge.Share) string {
	key := g.ID + "/" + g.BoundTask
	if g.Profile == nil {
		return key
	}
	if g.Project && g.BoundTask == "" && g.Profile.Slots > 0 {
		key += "/ready"
	}
	if len(g.Profile.Devices) > 0 {
		devices := slices.Clone(g.Profile.Devices)
		for i := range devices {
			devices[i].CheckedAt, devices[i].LastValidAt = 0, 0
		}
		key += "/" + directoryDigest(devices)
	}
	return key
}

// Notify only the recipient of changed grants. Periodic reconciliation is
// limited to live grants, so a restarted recipient catches up without a scan.
func (l *meshLink) maintain(ctx context.Context) {
	l.maintainMap(ctx)
	l.RetryContactReply(ctx)
	l.syncDepartures(ctx)
	l.tryAlternate(ctx)
	p, h := l.pool, l.station.host
	local := map[string][]string{}
	for _, g := range userShares(h.List("")) {
		local[g.Peer] = append(local[g.Peer], directoryGrantKey(g))
	}
	now := time.Now()
	var jobs []func()
	trusted := l.TrustedPeers()
	versions := l.routeVersions()
	methodVersions := l.methodVersions()
	for _, peer := range trusted {
		id, pin := peer.Node, mesh.Fingerprint(peer.PublicKey)
		if versions[id] != 0 {
			local[id] = append(local[id], "routes/"+strconv.FormatUint(versions[id], 10))
		}
		if methodVersions[id] != 0 {
			local[id] = append(local[id], "methods/"+strconv.FormatUint(methodVersions[id], 10))
		}
		key := ""
		if len(local[id]) > 0 {
			key = directoryDigest(local[id])
		}
		p.mu.Lock()
		r := p.history[id]
		if r != nil && r.pin == pin && !r.verifyAfter.IsZero() && !now.Before(r.verifyAfter) {
			r.verifyAfter = time.Time{}
			jobs = append(jobs, func() {
				probe, cancel := context.WithTimeout(ctx, l.controlBudget(id, "share.list", 2200*time.Millisecond))
				defer cancel()
				_ = l.control(probe, id, "share.list", bridge.DirectoryFilter{Kind: "heartbeat"}, nil)
			})
		}
		if key != "" {
			r = p.recordFor(id, pin)
		}
		if r != nil && r.pin == pin && !now.Before(r.retry) {
			if !r.announcing && (r.advertised != key || key != "" && !now.Before(r.announceAfter)) {
				r.announcing = true
				op := "directory.changed"
				if r.advertised == key {
					op = "directory.pulse"
				}
				jobs = append(jobs, func() {
					send, stop := context.WithTimeout(ctx, l.controlBudget(id, op, time.Second))
					defer stop()
					err := l.control(send, id, op, nil, nil)
					p.mu.Lock()
					defer p.mu.Unlock()
					r.announcing = false
					if err == nil {
						r.advertised = key
						r.announceAfter = time.Now().Add(25 * time.Second)
					} else if r.suspectSince.IsZero() && !time.Now().Before(r.retry) {
						r.retry = time.Now().Add(10 * time.Second)
					}
				})
			}
			if r.syncing == nil && (r.dirty != 0 || (len(r.shares) > 0 || versions[id] != 0 || methodVersions[id] != 0) && now.Sub(r.synced) >= 24*time.Second) {
				jobs = append(jobs, func() { _ = l.refresh(ctx, id) })
			}
		}
		p.mu.Unlock()
		if len(jobs) >= 4 {
			break
		}
	}
	var wg sync.WaitGroup
	// Replace at most one failed backbone edge per tick. An unused address,
	// even with an outstanding profile grant, never justifies a warm socket.
	if id := p.replenish(trusted, now); id != "" {
		wg.Go(func() {
			probe, stop := context.WithTimeout(ctx, l.controlBudget(id, "dial", time.Second))
			defer stop()
			if _, release, err := l.acquire(probe, id); err == nil {
				release()
			}
		})
	}
	for _, job := range jobs {
		wg.Go(job)
	}
	wg.Wait()
}

func (p *peerPool) replenish(known []mesh.TrustedPeer, now time.Time) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.peers) >= p.policy.high {
		return ""
	}
	// Do not buy another grace period just as the last work ages out.
	latest := p.policy.backbone - p.policy.grace
	var ids []string
	for _, peer := range known {
		r := p.history[peer.Node]
		if r != nil && p.peers[peer.Node] == nil && now.Sub(r.lastWork) < latest &&
			r.value(now) > 1.2 && r.pin == mesh.Fingerprint(peer.PublicKey) {
			ids = append(ids, peer.Node)
		}
	}
	if order := p.rankLocked(ids, now); len(order) > 0 {
		if len(p.peers) < p.policy.low {
			return order[0].id
		}
		// At a full low watermark only try a recently recurring peer with
		// measured advantage, at most once per independent business touch.
		// No removal here. Existing sessions drain under the idle policy.
		var floor float64
		found := false
		for id, v := range p.peers {
			if v.active() || v.session == nil || !v.session.State().Idle || now.Sub(v.last) < p.policy.grace {
				continue
			}
			if score := p.benefitLocked(id, now); !found || score < floor {
				floor = score
				found = true
			}
		}
		if found {
			for _, c := range order {
				r := p.history[c.id]
				if r.connected && !r.previousTouch.IsZero() && r.lastTouch.After(r.lastTrial) && now.Sub(r.lastTouch) < p.policy.warm && r.forwardCost(now) > 0 && c.score > floor+1 {
					r.lastTrial = now
					return c.id
				}
			}
		}
	}
	return ""
}
