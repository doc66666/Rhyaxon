package mesh

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/pion/stun/v4"
)

// Values are observations of a network path, not permanent device traits.
// Never send an IP, port, network name or ICE credential to telemetry.
type NATReport struct {
	Lighthouse         bool   `json:"lighthouse,omitempty"`
	STUN               bool   `json:"stun,omitempty"`
	Destinations       string `json:"destinations,omitempty"`
	Mapping            string `json:"mapping"`
	Filtering          string `json:"filtering"`
	Repeat             bool   `json:"repeat"`
	ChangedIPPort      bool   `json:"changedIPPort"`
	ChangedPort        bool   `json:"changedPort"`
	AlternateReachable bool   `json:"alternateReachable"`
	IPv6               string `json:"ipv6"`
}

func (r *iceRound) failureEvidence() NATReport {
	report := NATReport{Lighthouse: publicICE4(r.light.Addr()), STUN: publicICE4(r.external.Addr()), Mapping: "unknown", Filtering: "unknown", Destinations: mappingDelta(r.light, r.external)}
	if report.Lighthouse && !report.STUN {
		ctx, cancel := context.WithTimeout(r.ctx, 450*time.Millisecond)
		defer cancel()
		for _, l := range r.w.lights {
			if netip.MustParseAddrPort(l.config.Address) == r.lightServer {
				continue
			}
			if d := mappingDelta(r.light, l.observedSelf(ctx)); d != "unknown" {
				report.Destinations = d
				break
			}
		}
	}
	return report
}

func mappingDelta(a, b netip.AddrPort) string {
	if !publicICE4(a.Addr()) || !publicICE4(b.Addr()) || a.Port() == 0 || b.Port() == 0 {
		return "unknown"
	}
	if a.Addr() != b.Addr() {
		return "different-ip"
	}
	if a.Port() != b.Port() {
		return "different-port"
	}
	return "same-endpoint"
}

// Only used for the echo to the authenticated peer in an opted-in trial.
func (s *Session) TrialObservedIPv4() netip.AddrPort {
	if link, ok := s.conn.(*udpStream); ok && time.Now().Before(link.owner.labUntil) {
		ap := link.path.conn.RemoteAddr().(*net.UDPAddr).AddrPort()
		if ip := ap.Addr().Unmap(); publicICE4(ip) {
			return netip.AddrPortFrom(ip, ap.Port())
		}
	}
	return netip.AddrPort{}
}

// Compare two real observations of the business socket. Only report a
// same-host port test if the two remote destinations actually meet that rule.
func (s *Session) TrialPortComparison(ctx context.Context, echoed netip.AddrPort) string {
	link, ok := s.conn.(*udpStream)
	if !ok || !echoed.IsValid() || !time.Now().Before(link.owner.labUntil) {
		return "unknown"
	}
	self, observer := link.owner.observedSelf(ctx)
	server := link.path.conn.RemoteAddr().(*net.UDPAddr).AddrPort()
	if server.Addr().Unmap() != observer.Addr() || server.Port() == observer.Port() {
		return "unknown"
	}
	return mappingDelta(self, echoed)
}

func resolveObserver(ctx context.Context, server, network string) netip.AddrPort {
	host, p, err := net.SplitHostPort(server)
	if err != nil {
		return netip.AddrPort{}
	}
	port, err := strconv.ParseUint(p, 10, 16)
	if err != nil || port < 1024 {
		return netip.AddrPort{}
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, network, host)
	if err == nil {
		for _, ip := range ips {
			ip = ip.Unmap()
			if ip.IsGlobalUnicast() && !ip.IsPrivate() {
				return netip.AddrPortFrom(ip, uint16(port))
			}
		}
	}
	return netip.AddrPort{}
}
func stunMapped(msg *stun.Message) netip.AddrPort {
	var x stun.XORMappedAddress
	if msg == nil || x.GetFrom(msg) != nil {
		return netip.AddrPort{}
	}
	ap, _ := netip.ParseAddrPort(x.String())
	return ap
}
func stunAlternate(msg *stun.Message, primary netip.AddrPort) netip.AddrPort {
	var a stun.OtherAddress
	if msg == nil || a.GetFrom(msg) != nil {
		return netip.AddrPort{}
	}
	ip, ok := netip.AddrFromSlice(a.IP)
	ip = ip.Unmap()
	if !ok || !ip.Is4() || !publicICE4(ip) || ip == primary.Addr() || a.Port < 1024 || a.Port == int(primary.Port()) {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(ip, uint16(a.Port))
}

func classifyMapping(primary, otherIP, otherBoth, repeat netip.AddrPort) string {
	if !primary.IsValid() || !otherIP.IsValid() || !otherBoth.IsValid() || !repeat.IsValid() {
		return "unknown"
	}
	if primary != repeat {
		return "unstable"
	}
	if otherIP != otherBoth {
		return "address-port-dependent"
	}
	if primary != otherIP {
		return "address-dependent"
	}
	return "endpoint-independent"
}

// RFC 5780 §4.4 needs a fresh mapping. Sending to the alternative first
// would open the filter under test. Recheck the primary after both negative
// results, then verify that the alternative itself can be reached.
func filterBinding(ctx context.Context, s *net.UDPConn, dst, expected netip.AddrPort, change byte) *stun.Message {
	req := stun.MustBuild(stun.TransactionID, stun.BindingRequest)
	if change != 0 {
		req.Add(stun.AttrChangeRequest, []byte{0, 0, 0, change})
	}
	var b [1500]byte
	for _, dur := range []time.Duration{350 * time.Millisecond, 600 * time.Millisecond, 850 * time.Millisecond} {
		if ctx.Err() != nil {
			return nil
		}
		if _, err := s.WriteToUDPAddrPort(req.Raw, dst); err != nil {
			return nil
		}
		end := time.Now().Add(dur)
		if dl, ok := ctx.Deadline(); ok && dl.Before(end) {
			end = dl
		}
		s.SetReadDeadline(end)
		for ctx.Err() == nil {
			n, from, err := s.ReadFromUDPAddrPort(b[:])
			if err != nil {
				break
			}
			var reply stun.Message
			if stun.Decode(b[:n], &reply) != nil || reply.TransactionID != req.TransactionID {
				continue
			}
			if from != expected || reply.Type != stun.BindingSuccess {
				return &stun.Message{}
			}
			return &reply
		}
	}
	return nil
}
func inspectFilter(ctx context.Context, server netip.AddrPort) NATReport {
	out := NATReport{Filtering: "unknown"}
	s, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return out
	}
	defer s.Close()
	msg := filterBinding(ctx, s, server, server, 0)
	primary, other := stunMapped(msg), stunAlternate(msg, server)
	if !primary.IsValid() || !other.IsValid() {
		return out
	}
	altPort := netip.AddrPortFrom(server.Addr(), other.Port())
	a := filterBinding(ctx, s, server, other, 6)
	b := filterBinding(ctx, s, server, altPort, 2)
	out.ChangedIPPort = stunMapped(a) == primary
	out.ChangedPort = stunMapped(b) == primary
	if (a != nil && !out.ChangedIPPort) || (b != nil && !out.ChangedPort) || stunMapped(filterBinding(ctx, s, server, server, 0)) != primary {
		return out
	}
	out.AlternateReachable = stunMapped(filterBinding(ctx, s, other, other, 0)).IsValid() && stunMapped(filterBinding(ctx, s, altPort, altPort, 0)).IsValid()
	if !out.AlternateReachable || ctx.Err() != nil {
		return out
	}
	switch {
	case out.ChangedIPPort && out.ChangedPort:
		out.Filtering = "endpoint-independent"
	case !out.ChangedIPPort && out.ChangedPort:
		out.Filtering = "address-dependent"
	case !out.ChangedIPPort && !out.ChangedPort:
		out.Filtering = "address-port-dependent-observed"
	}
	return out
}

// The handset may replace a globally scoped IPv6 source address. Use the
// observed endpoint as an additional candidate, never overwrite a host address.
func (w *publicNet) mapped6(ctx context.Context, local []netip.AddrPort, v6 *ipv6PathService) (netip.AddrPort, netip.AddrPort, string) {
	var zero, base netip.AddrPort
	for _, ap := range local {
		if publicV6(ap.Addr()) {
			base = ap
		}
	}
	if !base.IsValid() {
		return zero, zero, "no-candidate"
	}
	observer := w.node.cfg.STUNServer
	if observer == "" || w.node.cfg.ICEDiagnostics != "" {
		observer = "stun.l.google.com:19302"
	}
	server := resolveObserver(ctx, observer, "ip6")
	if !server.IsValid() {
		return zero, zero, "no-observer"
	}
	got := stunMapped(w.binding(ctx, server, v6))
	if !publicV6(got.Addr()) || got.Port() < 1024 {
		return zero, server, "no-reply"
	}
	if got == base {
		return zero, server, "public-confirmed"
	}
	if got.Port() != base.Port() {
		return got, server, "port-changed"
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err == nil && p.Addr() == got.Addr() {
			return got, server, "other-local-source"
		}
	}
	return got, server, "address-translated"
}

func (w *publicNet) diagnose(ctx context.Context, server netip.AddrPort, first *stun.Message, v6 string) NATReport {
	if first == nil {
		return NATReport{Mapping: "unknown", Filtering: "unknown", IPv6: v6}
	}
	filtering := make(chan NATReport, 1)
	go func() { filtering <- inspectFilter(ctx, server) }()
	primary, alt := stunMapped(first), stunAlternate(first, server)
	var second, third, last netip.AddrPort
	if alt.IsValid() {
		altIP := netip.AddrPortFrom(alt.Addr(), server.Port())
		second = stunMapped(w.binding(ctx, altIP, nil))
		third = stunMapped(w.binding(ctx, alt, nil))
		last = stunMapped(w.binding(ctx, server, nil))
	}
	network := <-filtering
	network.IPv6 = v6
	network.Mapping = classifyMapping(primary, second, third, last)
	network.Repeat = primary.IsValid() && primary == last
	return network
}
