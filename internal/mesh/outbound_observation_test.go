package mesh

import "testing"

// Control and data messages can legitimately use different directions.
func TestDirectionalObservation(t *testing.T) {
	a, _, _, _ := pairedEnv(t, policyPrivate, policyPrivate)
	p := a.TrustedPeers()[0]
	w := a.publicNet()
	w.rememberFallback(p, directTCP, false)
	s := a.WANStatus()
	if s.LastOutboundTCP(p).IsZero() || !s.LastAuthenticated(p).IsZero() {
		t.Fatal("TCP proof was lost or marked as live QUIC")
	}
	changed := p
	changed.AddressSeq++
	if !s.LastOutboundTCP(changed).IsZero() {
		t.Fatal("old address observation survived address update")
	}
	changed = p
	changed.PairedAt = changed.PairedAt.Add(1)
	if !s.LastOutboundTCP(changed).IsZero() {
		t.Fatal("stale pairing")
	}
	w.rememberFallback(p, relay, true)
	if !a.WANStatus().LastOutboundTCP(p).IsZero() {
		t.Fatal("did not honor outbound failover")
	}
	if s.LastOutboundTCP(p).IsZero() {
		t.Fatal("snapshot mutated")
	}
}
