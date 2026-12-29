package mesh

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/pion/stun/v4"
)

type ICEReport struct {
	Round   string     `json:"round"`
	At      time.Time  `json:"at"`
	Main    ICEOutcome `json:"main"`
	Control ICEOutcome `json:"control"`
	NAT     NATReport  `json:"nat"`
	QUIC    string     `json:"quic"`
}

func (n *Node) ICELab() bool { w := n.publicNet(); return w != nil && time.Now().Before(w.labUntil) }

// Peer matches the pseudonymous topology row. Never log ICE credentials or IPs.
type ICETrace struct {
	Peer           string    `json:"peer"`
	Round          string    `json:"round"`
	At             time.Time `json:"at"`
	Stage          string    `json:"stage"`
	Lead           bool      `json:"lead"`
	Local4, Local6 int
	Main           ICEOutcome `json:"main"`
	QUIC           string     `json:"quic,omitempty"`
}
type ICEStats struct {
	Recent []ICETrace `json:"recent,omitempty"`

	FreshAttempts uint64     `json:"freshAttempts,omitempty"`
	FreshVerified uint64     `json:"freshVerified,omitempty"`
	FreshRound    string     `json:"freshRound,omitempty"`
	Attempts      uint64     `json:"attempts"`
	Selected      uint64     `json:"selected"`
	Verified      uint64     `json:"verified"`
	RejectedIPv6  uint64     `json:"ipv6Declined"`
	Last          *ICEReport `json:"last,omitempty"`
	Remote        *ICEReport `json:"remote,omitempty"`
}
type iceHint struct {
	peer TrustedPeer
	addr netip.AddrPort
	at   time.Time
}
type iceState struct {
	wires            map[*iceWire]bool
	pending          map[[12]byte]stunWait
	hints            map[string]iceHint
	rounds           map[string]*iceRound
	tag              string
	source4, source6 netip.Addr
}

func (s *iceState) forget(id string) {
	delete(s.hints, id)
	if r := s.rounds[id]; r != nil {
		r.cancel()
		delete(s.rounds, id)
	}
}
func (s *iceState) observe(p TrustedPeer, addr netip.AddrPort) {
	if s.hints == nil {
		s.hints = map[string]iceHint{}
	}
	s.hints[p.Node] = iceHint{p, addr, time.Now()}
}

func (w *publicNet) iceLocal() (list []netip.AddrPort, tag string) {
	bound := w.socket.LocalAddr().(*net.UDPAddr).AddrPort()
	ip4 := bound.Addr().Unmap()
	if ip4.IsUnspecified() {
		host := netip.MustParseAddrPort(w.lights[0].access().Address)
		if conn, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(host)); err == nil {
			ip4 = conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
			conn.Close()
		}
	}
	if ip4.IsValid() && !ip4.IsUnspecified() {
		list = append(list, netip.AddrPortFrom(ip4, bound.Port()))
	}
	var ip6 netip.Addr
	if w.v6 != nil {
		if addresses := w.v6.candidates(); len(addresses) > 0 {
			list = append(list, addresses[0])
			ip6 = addresses[0].Addr()
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ice.tag == "" || w.ice.source4 != ip4 || w.ice.source6 != ip6 {
		if w.ice.tag != "" {
			for _, r := range w.ice.rounds {
				r.cancel()
			}
			clear(w.ice.rounds)
			clear(w.ice.hints)
			if w.v6 != nil {
				clear(w.v6.gates)
			}
			for _, l := range w.lights {
				clear(l.retry)
				clear(l.inbound)
				clear(l.hints)
			}
		}
		w.ice.tag = rand.Text()[:12]
		w.ice.source4, w.ice.source6 = ip4, ip6
	}
	return list, w.ice.tag
}

// A node co-located with its lighthouse may reserve it over loopback.
// For a wildcard business socket only, ask the OS how it would route to
// the configured public STUN observer. No packet is sent by DialUDP.
func observerSource(local []netip.AddrPort, bound, observer netip.AddrPort) {
	if !bound.Addr().IsUnspecified() || !observer.IsValid() || !observer.Addr().Is4() {
		return
	}
	for i, ap := range local {
		if !ap.Addr().Is4() || !ap.Addr().IsLoopback() {
			continue
		}
		conn, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(observer))
		if err != nil {
			return
		}
		ip := conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
		conn.Close()
		if ip.IsGlobalUnicast() {
			local[i] = netip.AddrPortFrom(ip, ap.Port())
		}
		return
	}
}

// A volatile random label tells a paired peer to reconsider its backoff
// when the route changes. The label does not encode a device or IP address.
func (n *Node) ICENetwork() string {
	w := n.publicNet()
	if w == nil || len(w.lights) == 0 {
		return ""
	}
	_, tag := w.iceLocal()
	return tag
}

type ICECoordinate func(context.Context, ICEExchange) (ICEExchange, error)
type ICENotify func(context.Context, ICEReport)
type iceRound struct {
	stage                        string
	reported                     bool
	light, lightServer, external netip.AddrPort
	checked                      bool
	fresh, retryFresh            bool
	alternate                    *ipv6PathService
	lead                         bool
	w                            *publicNet
	peer                         TrustedPeer
	ctx                          context.Context
	cancel                       context.CancelFunc
	local                        []netip.AddrPort
	offer                        ICEExchange
	remoteTag                    string
	next                         time.Time
	active                       bool
	main, control                *iceAgent
	observation                  chan NATReport
}

func (n *Node) newICERound(id, tag, round string, lead bool) *iceRound {
	w := n.publicNet()
	if w == nil || len(w.lights) == 0 || len(tag) != 12 || len(round) != 12 {
		return nil
	}
	p, ok := n.trust.get(id)
	if !ok || !n.pathPeer(p) {
		return nil
	}
	addrs, own := w.iceLocal()
	if len(addrs) == 0 {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.wan != w {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ice.tag != own || w.existingLocked(p) != nil && !time.Now().Before(w.labUntil) {
		return nil
	}
	if w.ice.rounds == nil {
		w.ice.rounds = map[string]*iceRound{}
	}
	if old := w.ice.rounds[id]; old != nil {
		if old.active {
			// Simultaneous offers converge on the smaller device ID.
			if old.remoteTag == tag && (lead || !old.lead || n.cfg.Node < id) {
				return nil
			}
			old.cancel()
		} else if old.remoteTag == tag && time.Now().Before(old.next) {
			return nil
		}
	}
	roundBudget := 14 * time.Second
	if time.Now().Before(w.labUntil) {
		// The lab also collects a second candidate set on each end.
		roundBudget = 32 * time.Second
	}
	ctx, cancel := context.WithTimeout(w.ctx, roundBudget)
	r := &iceRound{w: w, peer: p, ctx: ctx, cancel: cancel, local: addrs, offer: ICEExchange{Network: own, Round: round}, active: true, stage: "prepare", lead: lead, remoteTag: tag}
	if old := w.ice.rounds[id]; old != nil && !old.active && old.remoteTag == tag && w.existingLocked(p) == nil {
		r.fresh = old.retryFresh
	}
	w.ice.rounds[id] = r
	w.stats.ICE.Attempts++
	n.wg.Add(1)
	return r
}
func (r *iceRound) prepare() error {
	w := r.w
	cfg := w.node.cfg
	observer := cfg.STUNServer
	lab := time.Now().Before(w.labUntil)
	if lab {
		observer = cfg.ICEDiagnostics
	}
	budget := 2200 * time.Millisecond
	if lab {
		budget = 3300 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(r.ctx, budget)
	defer cancel()
	var err error
	v6 := w.v6
	if r.fresh && v6 != nil {
		// Try the second actual v6 source on its own socket after a silent round.
		original := slices.Clone(r.local)
		if choices := v6.candidates(); len(choices) > 1 {
			for i, ap := range r.local {
				if ap.Addr().Is6() {
					r.local[i] = choices[1]
				}
			}
		}
		if r.openAlternate() {
			v6 = r.alternate
		} else {
			r.local = original
		}
	}
	var server netip.AddrPort
	// Resolve early only for a loopback route to a local lighthouse.
	if observer != "" && len(r.local) > 0 && r.local[0].Addr().Is4() && r.local[0].Addr().IsLoopback() {
		server = resolveObserver(ctx, observer, "ip4")
		observerSource(r.local, w.socket.LocalAddr().(*net.UDPAddr).AddrPort(), server)
	}
	r.main, err = w.gather(ctx, r.local, netip.AddrPort{}, netip.AddrPort{}, false, v6)
	if err != nil {
		return err
	}
	r.offer.Main = r.main.offer
	self := make(chan [2]netip.AddrPort, 1)
	go func() {
		ap, addr := w.observedSelf(ctx)
		self <- [2]netip.AddrPort{ap, addr}
	}()
	var first *stun.Message
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		if observer != "" {
			if !server.IsValid() {
				server = resolveObserver(ctx, observer, "ip4")
			}
			if server.IsValid() {
				first = w.binding(ctx, server, nil)
			}
		}
	}()
	mapped6, observer6, status6 := w.mapped6(ctx, r.local, v6)
	if mapped6.IsValid() {
		r.offer.Main.Reflexive = append(r.offer.Main.Reflexive, mapped6)
	}
	<-ready
	observation := <-self
	light, external := observation[0], stunMapped(first)
	r.light, r.lightServer, r.external = light, observation[1], external
	for _, addr := range []netip.AddrPort{light, external} {
		if publicICE4(addr.Addr()) && addr.Port() >= 1024 && !slices.Contains(r.offer.Main.Host, addr) && !slices.Contains(r.offer.Main.Reflexive, addr) {
			r.offer.Main.Reflexive = append(r.offer.Main.Reflexive, addr)
		}
	}
	if lab {
		r.observation = make(chan NATReport, 1)
		go func() {
			report := w.diagnose(r.ctx, server, first, status6)
			report.Lighthouse = publicICE4(light.Addr())
			report.STUN = publicICE4(external.Addr())
			report.Destinations = mappingDelta(light, external)
			r.observation <- report
		}()
		if server.IsValid() {
			r.control, _ = w.gather(ctx, r.local, server, observer6, true, nil)
			if r.control != nil {
				r.offer.Control = &r.control.offer
			}
		}
	}
	return nil
}
func (r *iceRound) traceLocked(stage string, main ICEOutcome, quic string) {
	if r.reported {
		return
	}
	r.reported = true
	sum := sha256.Sum256([]byte("rhyaxon/topology/v1/" + r.peer.Node))
	trace := ICETrace{Peer: hex.EncodeToString(sum[:12]), Round: r.offer.Round, At: time.Now().UTC(), Stage: stage, Lead: r.lead, Main: main, QUIC: quic}
	for _, ap := range r.offer.Main.Host {
		if ap.Addr().Is4() {
			trace.Local4++
		} else {
			trace.Local6++
		}
	}
	st := &r.w.stats.ICE
	// Copy on write: snapshots already returned to callers are immutable.
	st.Recent = append(slices.Clone(st.Recent[max(0, len(st.Recent)-23):]), trace)
}
func (r *iceRound) finish() {
	r.cancel()
	r.main.close()
	r.control.close()
	if r.observation != nil {
		<-r.observation
	}
	w := r.w
	w.mu.Lock()
	r.active = false
	if !r.reported {
		r.traceLocked(r.stage, ICEOutcome{State: "incomplete"}, "")
	}
	// A peer can still be finishing a previous exchange. An unanswered
	// coordination RPC says nothing about reachability of the nominated tuple.
	if !r.checked {
		r.retryFresh = r.fresh
	}
	r.main, r.control = nil, nil
	r.offer.Main = ICEOffer{}
	r.offer.Control = nil
	r.next = time.Now().Add(45 * time.Second)
	if time.Now().Before(w.labUntil) {
		r.next = time.Now().Add(9 * time.Second)
	}
	if r.retryFresh || !r.checked {
		r.next = time.Now().Add(2 * time.Second)
	}
	w.mu.Unlock()
	w.node.wg.Done()
}
func (r *iceRound) run(other ICEExchange, lead bool, notify ICENotify) {
	w := r.w
	r.stage = "checks-interrupted"
	report := ICEReport{Round: r.offer.Round, At: time.Now().UTC(), QUIC: "not-selected"}
	w.mu.Lock()
	hint := w.ice.hints[r.peer.Node]
	w.mu.Unlock()
	if !samePair(hint.peer, r.peer) || time.Since(hint.at) > 25*time.Second {
		hint.addr = netip.AddrPort{}
	}
	checkBudget := 5 * time.Second
	if time.Now().Before(w.labUntil) {
		checkBudget = 11 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.ctx, checkBudget)
	defer cancel()
	baseline := make(chan ICEOutcome, 1)
	if r.control != nil && other.Control != nil {
		go func() { result, _ := r.control.check(ctx, *other.Control, lead, netip.AddrPort{}); baseline <- result }()
	} else {
		baseline <- ICEOutcome{State: "off"}
	}
	var dst netip.AddrPort
	report.Main, dst = r.main.check(ctx, other.Main, lead, hint.addr)
	r.checked = true
	if dst.IsValid() {
		report.QUIC = "not-verified"
		if current, ok := w.node.trust.get(r.peer.Node); ok && samePair(current, r.peer) && r.ctx.Err() == nil {
			attempt, stop := context.WithTimeout(r.ctx, 3*time.Second)
			// After nomination prefer a single QUIC handshake. If both ends
			// dial and immediately close their temporary listeners, the peer
			// may not yet have accepted either client handshake.
			if !lead {
				for i := 0; i < 25 && !w.node.HasDirectPath(r.peer.Node); i++ {
					if sleepContext(attempt, 20*time.Millisecond) != nil {
						break
					}
				}
			}
			path, err := w.dialFrom(attempt, r.peer, dst, r.alternate)
			stop()
			if err == nil && path != nil {
				report.QUIC = "other-direct"
				if seen := path.endpoint(); seen.Addr().Unmap() == dst.Addr() && seen.Port() == dst.Port() {
					if r.alternate == nil || !dst.Addr().Is6() || path.bound == r.alternate.bound {
						report.QUIC = "authenticated"
					}
				}
			}
		}
	}
	report.Control = <-baseline
	if r.observation != nil {
		report.NAT = <-r.observation
		r.observation = nil
	} else if !dst.IsValid() && report.Main.State == "timeout" {
		// Compare the UDP socket already used for ICE with a second
		// observer. No new public service or test socket. A matching pair
		// does not establish that traffic aimed at a peer is preserved.
		report.NAT = r.failureEvidence()
	}
	w.mu.Lock()
	if w.ice.rounds[r.peer.Node] != r || r.ctx.Err() != nil {
		w.mu.Unlock()
		return
	}
	if dst.IsValid() {
		w.stats.ICE.Selected++
	}
	r.retryFresh = r.alternate == nil && report.Main.State == "timeout" && report.Main.Sent6 > 0 && report.Main.Received6 == 0 && w.existingLocked(r.peer) == nil
	if report.QUIC == "authenticated" {
		if r.alternate != nil && report.Main.Family == "IPv6" {
			w.stats.ICE.FreshVerified++
		}
		w.stats.ICE.Verified++
	}
	w.stats.ICE.Last = &report
	r.traceLocked("checked", report.Main, report.QUIC)
	w.mu.Unlock()
	if notify != nil && time.Now().Before(w.labUntil) {
		call, stop := context.WithTimeout(r.ctx, 1800*time.Millisecond)
		defer stop()
		notify(call, report)
	}
}

func (n *Node) BeginICE(id, tag string, exchange ICECoordinate, notify ICENotify) bool {
	if exchange == nil {
		return false
	}
	r := n.newICERound(id, tag, rand.Text()[:12], true)
	if r == nil {
		return false
	}
	go func() {
		defer r.finish()
		if r.prepare() != nil {
			return
		}
		r.stage = "exchange"
		exchangeBudget := 4 * time.Second
		if time.Now().Before(r.w.labUntil) {
			exchangeBudget = 10 * time.Second
		}
		call, cancel := context.WithTimeout(r.ctx, exchangeBudget)
		other, err := exchange(call, r.offer)
		if errors.Is(err, context.DeadlineExceeded) || call.Err() == context.DeadlineExceeded {
			r.stage = "exchange-timeout"
		} else if err == nil {
			r.stage = "invalid-answer"
		}
		cancel()
		if err == nil && other.Round == r.offer.Round && other.Main.valid() {
			r.run(other, true, notify)
		}
	}()
	return true
}

func (n *Node) AnswerICE(id string, offer ICEExchange, notify ICENotify) (ICEExchange, error) {
	if !offer.Main.valid() || offer.Control != nil && !offer.Control.valid() {
		return ICEExchange{}, c.ErrInvalid
	}
	r := n.newICERound(id, offer.Network, offer.Round, false)
	if r == nil {
		return ICEExchange{}, c.ErrConflict
	}
	if err := r.prepare(); err != nil {
		r.finish()
		return ICEExchange{}, c.ErrOffline
	}
	answer := r.offer
	go func() { defer r.finish(); r.run(offer, false, notify) }()
	return answer, nil
}
func (n *Node) RecordICE(id string, report ICEReport) error {
	w := n.publicNet()
	if w == nil || !time.Now().Before(w.labUntil) {
		return c.ErrDenied
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if r := w.ice.rounds[id]; r == nil || r.offer.Round != report.Round {
		return c.ErrConflict
	}
	w.stats.ICE.Remote = &report
	return nil
}

func (n *Node) IPv6Declined() error {
	if w := n.publicNet(); w != nil {
		w.mu.Lock()
		w.stats.ICE.RejectedIPv6++
		w.mu.Unlock()
	}
	return errors.New("peer did not start IPv6 checks")
}

// Only a bilateral pin can negotiate paths. Project readers are not contacts.
func (n *Node) pathPeer(p TrustedPeer) bool {
	if p.Subject == n.cfg.Subject {
		return p.Audience == "own-device"
	}
	return p.Audience == "member" && p.Subject != ""
}

// Do not exchange private LAN or diagnostic candidates across account boundaries.
func (x *ICEExchange) ContactOnly() {
	x.Control = nil
	private := func(a netip.AddrPort) bool {
		return !publicICE4(a.Addr()) && !publicV6(a.Addr()) && !a.Addr().IsLoopback()
	}
	x.Main.Host = slices.DeleteFunc(slices.Clone(x.Main.Host), private)
	x.Main.Reflexive = slices.DeleteFunc(slices.Clone(x.Main.Reflexive), private)
}
