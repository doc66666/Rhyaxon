package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/netip"
	"path/filepath"
	"testing"
	"time"
)

func TestTrialRoster(t *testing.T) {
	one, _, _ := ed25519.GenerateKey(rand.Reader)
	two, _, _ := ed25519.GenerateKey(rand.Reader)
	outsider, _, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now()
	grant := &TrialEnrollment{Keys: []ed25519.PublicKey{one, two}, Until: now.Add(time.Hour), Access: make([]byte, 32)}
	rand.Read(grant.Access)
	if !grant.admits(one, grant.Access, now) || grant.admits(outsider, grant.Access, now) || grant.admits(one, make([]byte, 32), now) || grant.admits(two, grant.Access, grant.Until) || (*TrialEnrollment)(nil).admits(one, grant.Access, now) {
		t.Fatal("trial admission mismatch")
	}
	grant.Keys[1] = one
	if grant.valid(now) {
		t.Fatal("duplicated device admitted")
	}
}

func TestTrialCannotRelayToNormalDevice(t *testing.T) {
	dir := t.TempDir()
	id, err := loadOrCreateIdentity(dir, "A/lab", "A")
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	trial := &TrialEnrollment{Keys: []ed25519.PublicKey{id.PublicKey, other}, Controller: other, Access: make([]byte, 32), Until: time.Now().Add(time.Minute)}
	rand.Read(trial.Access)
	h, normal, _ := startLightWithTrial(t, false, trial)
	temp := h.access
	temp.Access = trial.Access
	cfg := filepath.Join(dir, "lighthouse.json")
	if err = writeJSONAtomic(cfg, temp, 0600); err != nil {
		t.Fatal(err)
	}
	a := newTestNode(t, dir, "A/lab", "A", nil, func(c *Config) { c.LighthouseFile = cfg; c.MuxHandler = soakMuxHandler })
	b := lightNode(t, "A/normal", normal)
	pairTestNodes(t, a, b)
	lightAwait(t, func() bool { return a.WANStatus().Reserved && b.WANStatus().Reserved })
	if a.EndTrial(t.Context()) == nil || b.EndTrial(t.Context()) == nil {
		t.Fatal("participant or normal device ended the trial")
	}
	// Both devices have a live reservation and would accept each other.
	// Isolation must still be enforced by the shared lighthouse.
	for _, pair := range [][2]*Node{{a, b}, {b, a}} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		session, err := pair[0].DialMux(ctx, pair[1].identity.Node)
		cancel()
		if err == nil {
			session.Close()
			t.Fatal("cross-group relay admitted")
		}
	}
}

func TestLighthouseObserverSource(t *testing.T) {
	loop := netip.MustParseAddrPort("127.0.0.1:4242")
	dst := netip.MustParseAddrPort("192.0.2.1:3478")
	wild := netip.MustParseAddrPort("0.0.0.0:4242")
	v6 := netip.MustParseAddrPort("[::1]:4242")
	local := []netip.AddrPort{loop, v6}
	observerSource(local, loop, dst)
	observerSource(local, wild, netip.AddrPort{})
	if local[0] != loop || local[1] != v6 {
		t.Fatal("explicit bind changed")
	}
	observerSource(local, wild, dst)
	if local[0].Port() != loop.Port() || local[1] != v6 {
		t.Fatal("port or family changed")
	}
	if local[0] == loop {
		t.Skip("no non-loopback IPv4 route")
	}
}
