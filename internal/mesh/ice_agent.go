package mesh

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
)

// Only numeric UDP endpoints are signaled. Remote SDP, hostnames, TURN
// servers and arbitrary candidate extensions are never parsed.
type ICEOffer struct {
	Ufrag     string           `json:"u"`
	Password  string           `json:"p"`
	Host      []netip.AddrPort `json:"h,omitempty"`
	Reflexive []netip.AddrPort `json:"r,omitempty"`
}
type ICEExchange struct {
	Main    ICEOffer  `json:"main"`
	Control *ICEOffer `json:"control,omitempty"`
	Round   string    `json:"round"`
	Network string    `json:"network"`
}
type ICEOutcome struct {
	Learned4                           int    `json:"learned4,omitempty"`
	Reflexive                          bool   `json:"reflexive,omitempty"`
	State                              string `json:"state"`
	Pairs                              int    `json:"pairs"`
	Sent4, Sent6, Received4, Received6 uint64
	Responses                          uint64 `json:"responses"`
	Candidates4, Candidates6           int
	Family                             string `json:"family,omitempty"`
}
type iceAgent struct {
	a     *ice.Agent
	mux   sharedICEMux
	offer ICEOffer
}

var sharedCarrierRange = netip.MustParsePrefix("100.64.0.0/10")

func publicICE4(ip netip.Addr) bool {
	return ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedCarrierRange.Contains(ip) && ip.As4()[0] != 0 && ip.As4()[0] < 224
}
func (o ICEOffer) valid() bool {
	return len(o.Ufrag) >= 4 && len(o.Ufrag) <= 64 && len(o.Password) >= 22 && len(o.Password) <= 256 && len(o.Host) <= 5 && len(o.Reflexive) <= 3
}
func (a *iceAgent) close() {
	if a == nil {
		return
	}
	if a.a != nil {
		a.a.Close()
	}
	a.mux.Close()
}

func (w *publicNet) gather(ctx context.Context, local []netip.AddrPort, observer, observer6 netip.AddrPort, control bool, v6 *ipv6PathService) (*iceAgent, error) {
	var opts []ice.AgentOption
	opts = append(opts, ice.WithNetworkTypes([]ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6}),
		ice.WithMulticastDNSMode(ice.MulticastDNSModeDisabled), ice.WithSTUNGatherTimeout(1200*time.Millisecond),
		ice.WithCheckInterval(150*time.Millisecond), ice.WithIncludeLoopback())
	a := &iceAgent{}
	if !control {
		for _, ap := range local {
			a.mux = append(a.mux, w.addWire(ap, v6))
		}
		opts = append(opts, ice.WithUDPMux(a.mux), ice.WithCandidateTypes([]ice.CandidateType{ice.CandidateTypeHost}))
	} else {
		// Independent stock Pion sockets. Never promote their endpoint to QUIC.
		uri, err := stun.ParseURI("stun:" + observer.String())
		if err != nil {
			return nil, err
		}
		urls := []*stun.URI{uri}
		if observer6.IsValid() {
			if u, e := stun.ParseURI("stun:" + observer6.String()); e == nil {
				urls = append(urls, u)
			}
		}
		opts = append(opts, ice.WithUrls(urls), ice.WithCandidateTypes([]ice.CandidateType{ice.CandidateTypeHost, ice.CandidateTypeServerReflexive}), ice.WithIPFilter(func(ip net.IP) bool {
			addr, _ := netip.AddrFromSlice(ip)
			for _, ap := range local {
				if ap.Addr() == addr.Unmap() {
					return true
				}
			}
			return false
		}))
	}
	var err error
	a.a, err = ice.NewAgentWithOptions(opts...)
	if err != nil {
		a.close()
		return nil, err
	}
	done := make(chan struct{})
	if err = a.a.OnCandidate(func(c ice.Candidate) {
		if c == nil {
			close(done)
		}
	}); err == nil {
		err = a.a.GatherCandidates()
	}
	if err != nil {
		a.close()
		return nil, err
	}
	select {
	case <-done:
	case <-ctx.Done():
		a.close()
		return nil, ctx.Err()
	}
	a.offer.Ufrag, a.offer.Password, err = a.a.GetLocalUserCredentials()
	if err != nil {
		a.close()
		return nil, err
	}
	candidates, err := a.a.GetLocalCandidates()
	if err != nil || len(candidates) == 0 {
		a.close()
		return nil, errors.New("ICE local candidates unavailable")
	}
	for _, c := range candidates {
		ip, err := netip.ParseAddr(c.Address())
		if err != nil || c.Port() < 1024 {
			continue
		}
		ap := netip.AddrPortFrom(ip.Unmap(), uint16(c.Port()))
		if c.Type() == ice.CandidateTypeServerReflexive {
			a.offer.Reflexive = append(a.offer.Reflexive, ap)
		} else {
			a.offer.Host = append(a.offer.Host, ap)
		}
	}
	return a, nil
}

func (a *iceAgent) check(ctx context.Context, remote ICEOffer, lead bool, hint netip.AddrPort) (out ICEOutcome, dst netip.AddrPort) {
	out.State = "no-pair"
	if !remote.valid() {
		out.State = "invalid"
		return
	}
	lan := privateInterfaces()
	loop := [2]bool{}
	var have4, have6 bool
	for _, ap := range a.offer.Host {
		have4 = have4 || ap.Addr().Is4()
		have6 = have6 || ap.Addr().Is6()
		if ap.Addr().IsLoopback() {
			if ap.Addr().Is4() {
				loop[0] = true
			} else {
				loop[1] = true
			}
		}
	}
	if hint.IsValid() && !slices.Contains(remote.Reflexive, hint) {
		remote.Reflexive = append(remote.Reflexive, hint)
	}
	allowed := map[netip.Addr]bool{}
	add := func(ap netip.AddrPort, srflx bool) {
		ip := ap.Addr()
		// A remote address with no matching local transport cannot form
		// a pair. Don't burn the entire check window on a phantom timeout.
		if ip.Is4() && !have4 || ip.Is6() && !have6 {
			return
		}
		if !ap.IsValid() || ap.Port() < 1024 || ip.Zone() != "" || slices.Contains(a.offer.Host, ap) || slices.Contains(a.offer.Reflexive, ap) {
			return
		}
		if (ip.Is4() && loop[0]) || (ip.Is6() && loop[1]) {
			if !ip.IsLoopback() {
				return
			}
		} else if !publicICE4(ip) && !publicV6(ip) && !(ip.IsPrivate() && sameLAN(ap, lan)) {
			return
		}
		var c ice.Candidate
		var err error
		if srflx {
			c, err = ice.NewCandidateServerReflexive(&ice.CandidateServerReflexiveConfig{Network: "udp", Address: ip.String(), Port: int(ap.Port()), Component: 1})
		} else {
			c, err = ice.NewCandidateHost(&ice.CandidateHostConfig{Network: "udp", Address: ip.String(), Port: int(ap.Port()), Component: 1})
		}
		if err != nil || a.a.AddRemoteCandidate(c) != nil {
			return
		}
		allowed[ip] = true
		if ip.Is4() {
			out.Candidates4++
		} else {
			out.Candidates6++
		}
	}
	for _, ap := range remote.Host {
		add(ap, false)
	}
	for _, ap := range remote.Reflexive {
		add(ap, true)
	}
	// The peer may be able to send us an authenticated request even if
	// it could only gather a private host candidate.
	canLearn := len(a.mux) > 0 && have4 && !loop[0] && slices.ContainsFunc(remote.Host, func(ap netip.AddrPort) bool { return ap.Addr().Is4() && ap.Addr().IsPrivate() })
	if len(allowed) == 0 && !canLearn {
		return
	}
	for _, wire := range a.mux {
		wire.w.mu.Lock()
		wire.remote = map[netip.Addr]bool{}
		wire.username, wire.password = a.offer.Ufrag+":"+remote.Ufrag, a.offer.Password
		for ip := range allowed {
			if ip.Is6() == wire.local.Addr().Is6() {
				wire.remote[ip] = true
			}
		}
		wire.w.mu.Unlock()
	}
	out.State = "timeout"
	var conn *ice.Conn
	var err error
	if lead {
		conn, err = a.a.Dial(ctx, remote.Ufrag, remote.Password)
	} else {
		conn, err = a.a.Accept(ctx, remote.Ufrag, remote.Password)
	}
	learned := map[netip.AddrPort]bool{}
	for _, wire := range a.mux {
		wire.w.mu.Lock()
		for addr := range wire.learned {
			learned[addr] = true
		}
		wire.w.mu.Unlock()
	}
	out.Learned4 = len(learned)
	if len(allowed) == 0 && len(learned) == 0 {
		out.State = "no-pair"
	}
	if err == nil {
		if endpoint, ok := conn.RemoteAddr().(*net.UDPAddr); ok {
			ap := endpoint.AddrPort()
			ip := ap.Addr().Unmap()
			if ap.Port() >= 1024 && (allowed[ip] || learned[netip.AddrPortFrom(ip, ap.Port())]) {
				dst = netip.AddrPortFrom(ip, ap.Port())
				out.State = "selected"
				out.Reflexive = slices.Contains(remote.Reflexive, dst) && !slices.Contains(remote.Host, dst)
				out.Family = "IPv4"
				if ip.Is6() {
					out.Family = "IPv6"
				}
			}
		}
	} else if ctx.Err() == nil {
		out.State = "failed"
	}
	v6 := map[string]bool{}
	if locals, e := a.a.GetLocalCandidates(); e == nil {
		for _, c := range locals {
			v6[c.ID()] = c.NetworkType() == ice.NetworkTypeUDP6
		}
	}
	for _, pair := range a.a.GetCandidatePairsStats() {
		out.Pairs++
		if v6[pair.LocalCandidateID] {
			out.Sent6 += pair.RequestsSent
			out.Received6 += pair.RequestsReceived
		} else {
			out.Sent4 += pair.RequestsSent
			out.Received4 += pair.RequestsReceived
		}
		out.Responses += pair.ResponsesReceived
	}
	return
}
