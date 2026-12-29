//go:build mesh

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

// One pending dial per identity. Only host operations hold leases. Idle
// eviction cannot race an RPC, a reader waiting for credit or a task handoff.
type peerPool struct {
	schedulerLag time.Duration
	ctx          context.Context
	stop         context.CancelFunc
	mu           sync.Mutex
	peers        map[string]*peerConn
	wg           sync.WaitGroup
	history      map[string]*peerRecord
	policy       linkPolicy
	stats        networkCounters
	seen         map[string]time.Time
	queries      map[string]*routeFlight
}
type peerConn struct {
	ready        chan struct{}
	session      *mesh.Session
	err          error
	users        int
	tasks        map[<-chan struct{}]struct{}
	opened, last time.Time
	pin          string
	route        *dependencyRoute
	retire       chan struct{}
	draining     bool          // no new leases, last release closes the transport
	reaping      chan struct{} // only this peer waits while CloseIfIdle does I/O
}

func newPeerPool() *peerPool {
	ctx, cancel := context.WithCancel(context.Background())
	p := &peerPool{ctx: ctx, stop: cancel, peers: map[string]*peerConn{}, history: map[string]*peerRecord{}, policy: defaultPolicy(), seen: map[string]time.Time{}}
	p.wg.Go(func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				// Time the local scheduler, independently of remote traffic.
				p.mu.Lock()
				p.schedulerLag = min(time.Second, max(time.Since(now), p.schedulerLag/2))
				p.mu.Unlock()
				p.reap(now)
			}
		}
	})
	return p
}
func (p *peerPool) close() { p.mu.Lock(); p.stop(); p.mu.Unlock(); p.wg.Wait() }

func (p *peerPool) retireLocked(id string, v *peerConn) {
	if p.peers[id] == v {
		delete(p.peers, id)
		close(v.retire)
		p.stats.Evictions++
	}
}

func (l *meshLink) dial(id string, v *peerConn) {
	p := l.pool
	via := !l.Node.RelayActivity(id).IsZero() && !l.Node.HasDirectPath(id)
	dial, stop := context.WithTimeout(p.ctx, l.controlBudget(id, "dial", 5*time.Second))
	start := time.Now()
	var session *mesh.Session
	var err error
	if v.route != nil {
		session, err = l.Node.DialProjectMux(dial, id, v.route.target.Key, v.route.target.Addresses)
	} else {
		session, err = l.Node.DialMux(dial, id)
	}
	stop()
	if err == nil && !l.validEndpoint(id, v) {
		_ = session.Close()
		session = nil
		err = c.ErrDenied
	}
	p.mu.Lock()
	v.session, v.err = session, err
	if p.peers[id] == v {
		p.observeControlLocked(id, v.pin, controlKey{op: "dial", cold: true, relay: via}, start, err)
		if err != nil {
			delete(p.peers, id)
		} else {
			v.opened = time.Now()
			v.last = v.opened
			p.stats.ConnectedPeak = max(p.stats.ConnectedPeak, p.connectedLocked())
		}
	}
	close(v.ready)
	p.mu.Unlock()
	if session == nil {
		return
	}
	select {
	case <-session.Done():
	case <-p.ctx.Done():
	case <-v.retire:
	}
	_ = session.Close()
	p.mu.Lock()
	if p.peers[id] == v && v.reaping == nil {
		delete(p.peers, id)
		if p.ctx.Err() == nil {
			// A closed session can just mean a lighthouse handoff or idle eviction.
			// Confirm reachability independently before changing the device state.
			r := p.recordFor(id, v.pin)
			now := time.Now()
			p.coolDownLocked(id, r, now)
			if r.connected {
				r.verifyAfter = now.Add(500 * time.Millisecond)
			}
		}
	}
	p.mu.Unlock()
}

func (l *meshLink) validEndpoint(peer string, v *peerConn) bool {
	if v.route == nil {
		return l.Pin(peer) == v.pin
	}
	return l.AllowsProjectEdge(peer, v.route.target.Key)
}

func (l *meshLink) acquire(ctx context.Context, peer string) (*mesh.Session, func(), error) {
	p := l.pool
retry:
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	pin := l.Pin(peer)
	route, _ := ctx.Value(dependencyKey{}).(*dependencyRoute)
	if route != nil {
		issuer, ok := l.Identity(route.leader)
		if !ok || issuer.Subject != l.station.host.Owner || route.peer != peer || route.pin != mesh.Fingerprint(route.target.Key) || !l.AllowsProjectEdge(peer, route.target.Key) {
			return nil, nil, c.ErrDenied
		}
		pin = route.pin
	}
	if pin == "" {
		return nil, nil, c.ErrDenied
	}
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		return nil, nil, c.ErrOffline
	}
	v := p.peers[peer]
	if v != nil && v.reaping != nil {
		done := v.reaping
		p.mu.Unlock()
		select {
		case <-done:
			goto retry
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-p.ctx.Done():
			return nil, nil, c.ErrOffline
		}
	}
	if v != nil && (v.pin != pin || (v.route == nil) != (route == nil) || route != nil && !bytes.Equal(v.route.target.Key, route.target.Key)) {
		p.retireLocked(peer, v)
		v = nil
	}
	// Switch new calls immediately while preserving any existing transfer.
	if v != nil && v.route == nil && v.session != nil && (v.session.Draining() || v.session.Relayed() && l.HasDirectPath(peer)) {
		if v.users == 0 {
			p.retireLocked(peer, v)
		} else {
			delete(p.peers, peer)
			v.draining = true
			p.stats.Evictions++
		}
		v = nil
	}
	if v != nil && v.session != nil {
		select {
		case <-v.session.Done():
			delete(p.peers, peer)
			v = nil
		default:
		}
	}
	if v == nil {
		v = &peerConn{ready: make(chan struct{}), pin: pin, route: route, retire: make(chan struct{})}
		p.peers[peer] = v
		p.stats.Dials++
		p.wg.Go(func() { l.dial(peer, v) })
	} else {
		p.stats.Reused++
	}
	v.users++
	p.mu.Unlock()
	release := sync.OnceFunc(func() {
		p.mu.Lock()
		v.users--
		if v.draining && v.users == 0 {
			close(v.retire)
		}
		p.mu.Unlock()
	})
	var err error
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case <-p.ctx.Done():
		err = c.ErrOffline
	case <-v.retire:
		err = c.ErrDenied
	case <-v.ready:
		err = v.err
		if p.ctx.Err() != nil {
			err = c.ErrOffline
		} else if !l.validEndpoint(peer, v) {
			err = c.ErrDenied
		}
		if err == nil {
			var unpin func()
			unpin, err = v.session.Reserve()
			if err == nil {
				return v.session, func() { unpin(); release() }, nil
			}
		}
	}
	release()
	return nil, nil, err
}

// Test and diagnostic access only. Production callers hold a lease.
func (l *meshLink) session(ctx context.Context, peer string) (*mesh.Session, error) {
	sess, release, err := l.acquire(ctx, peer)
	if err == nil {
		release()
	}
	return sess, err
}

func (l *meshLink) Send(ctx context.Context, who c.Principal, r c.Request) (out c.Receipt, err error) {
	if l.pool.ctx.Err() != nil {
		return out, c.ErrOffline
	}
	defer func() {
		if err == nil {
			l.station.observeChat(r.To, true, r, out)
		}
	}()
	if route, _ := ctx.Value(dependencyKey{}).(*dependencyRoute); route != nil && r.Capability != "project.chunk" {
		return out, c.ErrDenied
	}
	if r.TaskID != "directory" || r.Capability == "directory.chat" || r.Capability == "directory.desk" {
		if borrowed, end := l.borrowCall(ctx, r.To); borrowed != nil {
			out, err = borrowed.Send(ctx, who, r)
			end(err != nil)
			l.pool.record(ctx, r.To, r.TaskID == "directory", len(r.Arguments), out, err)
			return out, err
		}
	}
	// Checking candidate load must not allocate a long-lived session to
	// every standby. Reuse an existing one if this is an active participant.
	if r.TaskID == "directory" && (r.Capability == "share.list" || r.Capability == "directory.desk") || r.Capability == "embedding.describe" {
		l.pool.mu.Lock()
		open := l.pool.peers[r.To] != nil
		l.pool.mu.Unlock()
		if !open {
			return (controlLink{l.Node, l}).Send(ctx, who, r)
		}
	}
	passive := r.TaskID == "directory" || r.Capability == "embedding.describe" || r.Capability == "task.snapshot" || r.Capability == "task.events" || r.Capability == "sinan.snapshot" || r.Capability == "screen.preview"
	sess, release, err := l.acquire(ctx, r.To)
	if errors.Is(err, c.ErrUnsupported) {
		return l.Node.Send(ctx, who, r)
	}
	if err != nil {
		return out, err
	}
	defer release()
	if (r.TaskID == "collaboration" || r.Capability == "directory.chat") && len(r.Arguments) <= chatBlock {
		out, err = sess.SendInteractive(ctx, who, r)
	} else {
		out, err = sess.Send(ctx, who, r)
	}
	if errors.Is(err, mesh.ErrNoMuxHandler) {
		out, err = l.Node.Send(ctx, who, r)
	}
	l.pool.record(ctx, r.To, passive, len(r.Arguments), out, err)
	return out, err
}
func (l *meshLink) Query(ctx context.Context, who c.Principal, op c.Operation) (out c.Receipt, err error) {
	if l.pool.ctx.Err() != nil {
		return c.Receipt{}, c.ErrOffline
	}
	defer func() {
		if err == nil && strings.HasPrefix(op.OperationID, bridge.PlanPrefix) {
			l.station.observeResult(op.To, false, out)
		}
	}()
	if borrowed, end := l.borrowCall(ctx, op.To); borrowed != nil {
		out, err = borrowed.Query(ctx, who, op)
		end(err != nil)
		l.pool.record(ctx, op.To, false, 0, out, err)
		return out, err
	}
	sess, release, err := l.acquire(ctx, op.To)
	if errors.Is(err, c.ErrUnsupported) {
		return l.Node.Query(ctx, who, op)
	}
	if err != nil {
		return c.Receipt{}, err
	}
	defer release()
	out, err = sess.Query(ctx, who, op)
	if errors.Is(err, mesh.ErrNoMuxHandler) {
		out, err = l.Node.Query(ctx, who, op)
	}
	l.pool.record(ctx, op.To, false, 0, out, err)
	return out, err
}

// Borrow a circuit only for work traffic. Connection maintenance always measures
// the underlying transport independently. A failed handshake has sent no work;
// after Send starts only the normal receipt protocol may resolve ambiguity.
func (l *meshLink) borrowCall(ctx context.Context, target string) (*mesh.Session, func(bool)) {
	if ctx.Value(dependencyKey{}) != nil || l.HasDirectPath(target) || time.Since(l.RelayActivity(target)) > directoryTTL {
		return nil, nil
	}
	p := l.pool
	p.mu.Lock()
	v := p.peers[target]
	r := p.history[target]
	skip := r == nil || !r.connected || v != nil && v.session != nil && !v.session.Relayed()
	if !skip && time.Since(r.viaRPC.last) < directoryTTL && r.forwardCost(time.Now()) > 0 && r.viaRPC.mean-r.viaRPC.variation > r.forwardCost(time.Now()) {
		skip = true
	}
	p.mu.Unlock()
	if skip {
		return nil, nil
	}
	helper, end := l.fileHelper(target)
	if helper == "" {
		return nil, nil
	}
	budget := l.controlBudget(target, "dial", time.Second)
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)/2)
	}
	probe, stop := context.WithTimeout(ctx, budget)
	defer stop()
	start := time.Now()
	session, err := l.DialPeerCall(probe, target, helper)
	if err != nil {
		end(ctx.Err() == nil)
		return nil, nil
	}
	return session, func(failed bool) {
		_ = session.Close()
		end(failed && ctx.Err() == nil)
		if !failed {
			l.recordVia(target, helper, r, time.Since(start))
		}
	}
}

func (l *meshLink) recordVia(target, helper string, previous *peerRecord, elapsed time.Duration) {
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.history[target]
	if r == nil || previous != nil && r != previous {
		return
	}
	now := time.Now()
	r.lastHelper, r.viaAt = mapKey(helper), now
	if elapsed > 0 {
		r.viaRPC.sample(elapsed, now)
	}
	// Release only idle relay sockets. Existing transfers and active plan
	// receipts keep their leases. Never evict a fresh direct connection.
	if v := p.peers[target]; v != nil && v.session != nil && v.session.Relayed() && v.reaping == nil && !v.active() {
		p.retireLocked(target, v)
	}
}

func serveArtifact(ctx context.Context, h *bridge.Host, peer string, st *mesh.Stream) {
	o := st.OpenInfo()
	ctx, cancel := context.WithDeadline(ctx, o.ExpiresAt)
	defer cancel()
	// Wake a stalled sender on revoke, without holding the host lock or
	// waiting for another credit. Only one reset may own this stream.
	var resetOnce sync.Once
	reset := func(code string) { resetOnce.Do(func() { st.Reset(code) }) }
	if _, err := h.ArtifactPart(peer, o, 0); err != nil {
		reset("denied")
		return
	}
	unwatch, err := h.WatchArtifact(peer, o, func() { reset("denied") })
	if err != nil {
		reset("denied")
		return
	}
	defer unwatch()
	start, stop := context.WithTimeout(ctx, 5*time.Second)
	offset, err := st.ReceiveResume(start)
	stop()
	if err != nil {
		reset("resume")
		return
	}
	for {
		part, err := h.ArtifactPart(peer, o, offset)
		if err != nil {
			reset("denied")
			return
		}
		if err = st.SendArtifactChunk(ctx, part); err != nil {
			reset("transfer")
			return
		}
		if part.Final {
			return
		}
		offset += int64(len(part.Data))
	}
}

type meshReader struct {
	peerFailed func()
	*mesh.Stream
	session *mesh.Session
	id      string
	release func()
	pool    *peerPool
}

func (r *meshReader) Close() error { defer r.release(); return r.Stream.Close() }

func (l *meshLink) OpenArtifact(ctx context.Context, o c.StreamOpen, offset int64) (bridge.ArtifactReader, error) {
	if o.To != l.station.host.Node || o.Kind != c.StreamArtifact {
		return nil, c.ErrDenied
	}
	open, cancel := context.WithDeadline(ctx, minTimeForArtifact(o.ExpiresAt))
	defer cancel()
	if l.station.lighthouseFile == "" || offset == 0 {
		return l.openArtifactOnce(open, ctx, o, offset)
	}
	// The peer's registration may lag ours after a lighthouse restart. Wait
	// only inside the normal stream-open budget, and only for an already
	// checkpointed file read. Do not retry an action or extend a grant.
	epoch := l.coopPin(o.From)
	if epoch == "" {
		return l.openArtifactOnce(open, ctx, o, offset)
	}
	for delay := 100 * time.Millisecond; ; delay = min(delay*2, 800*time.Millisecond) {
		if l.coopPin(o.From) != epoch || !time.Now().Before(o.ExpiresAt) {
			return nil, c.ErrDenied
		}
		reader, err := l.openArtifactOnce(open, ctx, o, offset)
		if !errors.Is(err, c.ErrOffline) {
			return reader, err
		}
		select {
		case <-l.pool.ctx.Done():
			return nil, c.ErrOffline
		case <-open.Done():
			return nil, artifactError(ctx, open.Err())
		case <-time.After(delay):
		}
	}
}

func minTimeForArtifact(expiry time.Time) time.Time {
	limit := time.Now().Add(5 * time.Second)
	if !expiry.IsZero() && expiry.Before(limit) {
		return expiry
	}
	return limit
}

func (l *meshLink) openArtifactOnce(open, ctx context.Context, o c.StreamOpen, offset int64) (bridge.ArtifactReader, error) {
	if time.Since(l.RelayActivity(o.From)) < directoryTTL && o.Artifact != nil && o.Artifact.Bytes > offset && ctx.Value(dependencyKey{}) == nil && !l.HasDirectPath(o.From) {
		if helper, finish := l.fileHelper(o.From); helper != "" {
			attempt, cancel := context.WithTimeout(open, l.controlBudget(o.From, "dial", 1500*time.Millisecond))
			defer cancel()
			borrowed, problem := l.DialPeerFile(attempt, o.From, helper)
			if problem == nil {
				done := sync.OnceFunc(func() { _ = borrowed.Close(); finish(false) })
				r, e := l.startReader(attempt, ctx, o, offset, borrowed, done, func() { finish(true) })
				if e == nil {
					l.recordVia(o.From, helper, nil, 0)
					return r, nil
				}
				finish(true)
				done()
				if !errors.Is(e, c.ErrOffline) && !errors.Is(e, io.EOF) && !errors.Is(e, context.DeadlineExceeded) {
					return nil, e
				}
			} else {
				finish(true)
			}
		}
	}
	sess, release, err := l.acquire(open, o.From)
	if err != nil {
		return nil, err
	}
	r, err := l.startReader(open, ctx, o, offset, sess, release, nil)
	if err != nil {
		release()
	}
	return r, err
}
func (l *meshLink) startReader(open, ctx context.Context, o c.StreamOpen, offset int64, sess *mesh.Session, release, failed func()) (bridge.ArtifactReader, error) {
	// The durable cursor is bound to the logical operation. Each attempt has
	// a unique wire ID so a delayed reset cannot terminate its replacement.
	id := o.StreamID
	o.StreamID = rand.Text()
	st, err := sess.OpenStream(open, o)
	if errors.Is(err, c.ErrDisabled) {
		return nil, c.ErrUnsupported
	}
	if err != nil {
		return nil, artifactError(ctx, err)
	}
	if err = st.SendResume(open, offset); err != nil {
		st.Reset("resume")
		return nil, artifactError(ctx, err)
	}
	return &meshReader{Stream: st, session: sess, id: id, release: release, pool: l.pool, peerFailed: failed}, nil
}

func (r *meshReader) Next(ctx context.Context) (c.ArtifactChunk, error) {
	budget := 15 * time.Second
	if r.peerFailed != nil {
		budget = 2 * time.Second
	}
	read, stop := context.WithTimeout(ctx, budget)
	defer stop()
	f, err := r.Recv(read)
	if err != nil {
		if r.peerFailed != nil && ctx.Err() == nil {
			r.peerFailed()
		}
		select {
		case <-r.session.Done():
			if ctx.Err() == nil {
				return c.ArtifactChunk{}, c.ErrOffline
			}
		default:
		}
		return c.ArtifactChunk{}, artifactError(ctx, err)
	}
	r.pool.transfer(r.session.PeerNode(), len(f.Payload))
	return c.ArtifactChunk{StreamID: r.id, Offset: int64(f.Offset), Data: f.Payload, Final: f.Final}, nil
}
func artifactError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var reset *mesh.ResetError
	if errors.As(err, &reset) {
		if reset.Code == "denied" || reset.Code == "revoked" {
			return c.ErrDenied
		}
		return c.ErrInvalid
	}
	if errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded) {
		return c.ErrOffline
	}
	return err
}
