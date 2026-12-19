package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

type testClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.at = c.at.Add(d)
	c.mu.Unlock()
}

func clockedPair(t *testing.T, clock *testClock, tuneA, tuneB func(*Config)) (*Node, *Node, *ct.Executor, ct.Lab) {
	t.Helper()
	lab := ct.Load(t)
	fake := ct.NewExecutor(lab.Clock)
	withClock := func(next func(*Config)) func(*Config) {
		return func(cfg *Config) {
			cfg.Now = clock.Now
			if next != nil {
				next(cfg)
			}
		}
	}
	b := newTestNode(t, filepath.Join(t.TempDir(), "b"), lab.Request.To, "B", fake, withClock(tuneB))
	a := newTestNode(t, filepath.Join(t.TempDir(), "a"), lab.Owner.Node, lab.Owner.Subject, nil, withClock(tuneA))
	pairTestNodes(t, a, b)
	if err := fake.Allow(lab.Owner, lab.Request); err != nil {
		t.Fatal(err)
	}
	return a, b, fake, lab
}

func certPublic(cert tls.Certificate) ed25519.PublicKey {
	pub, _ := cert.Leaf.PublicKey.(ed25519.PublicKey)
	return append(ed25519.PublicKey(nil), pub...)
}

func TestCertificateRenewsBeforeExpiryKeepingPinnedIdentity(t *testing.T) {
	clock := &testClock{at: time.Date(2027, 1, 7, 8, 0, 0, 0, time.UTC)}
	a, b, fake, lab := clockedPair(t, clock, nil, nil)
	ctx := context.Background()
	initial := clock.Now()
	oldClient, err := a.currentCertificate()
	if err != nil {
		t.Fatal(err)
	}
	oldServer, err := b.currentCertificate()
	if err != nil {
		t.Fatal(err)
	}
	if oldClient.Leaf.NotAfter != initial.Add(24*time.Hour) || oldServer.Leaf.NotAfter != initial.Add(24*time.Hour) {
		t.Fatalf("unexpected initial certificate lifetime: client=%s server=%s", oldClient.Leaf.NotAfter, oldServer.Leaf.NotAfter)
	}
	pinnedBefore := append(ed25519.PublicKey(nil), b.TrustedPeers()[0].PublicKey...)
	rotationsA, rotationsB := a.certRotations, b.certRotations

	// Well before the renewal window the existing TLS credentials are reused.
	clock.Advance(12 * time.Hour)
	if got, err := a.currentCertificate(); err != nil || !bytes.Equal(got.Certificate[0], oldClient.Certificate[0]) {
		t.Fatalf("certificate rotated too early: err=%v same=%v", err, err == nil && bytes.Equal(got.Certificate[0], oldClient.Certificate[0]))
	}
	if a.certRotations != rotationsA {
		t.Fatalf("early rotation count = %d, want %d", a.certRotations, rotationsA)
	}
	if got, err := a.Send(ctx, lab.Owner, lab.Request); err != nil || got.Status != c.Committed {
		t.Fatalf("Send before renewal: %+v %v", got, err)
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("initial counts = %d/%d", writes, receipts)
	}

	// Once inside the final six hours both peers renew for their next
	// handshakes. The pinned identity key and trust record stay unchanged.
	clock.Advance(6*time.Hour + time.Minute) // T0 + 18h1m
	if got, err := a.Send(ctx, lab.Owner, lab.Request); err != nil || got.Status != c.Committed {
		t.Fatalf("Send inside renewal window: %+v %v", got, err)
	}
	rotatedA, err := a.currentCertificate()
	if err != nil {
		t.Fatal(err)
	}
	rotatedB, err := b.currentCertificate()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(rotatedA.Certificate[0], oldClient.Certificate[0]) || bytes.Equal(rotatedB.Certificate[0], oldServer.Certificate[0]) {
		t.Fatal("certificate was not renewed inside the renewal window")
	}
	if a.certRotations != rotationsA+1 || b.certRotations != rotationsB+1 {
		t.Fatalf("rotation counts = a:%d b:%d, want a:%d b:%d", a.certRotations, b.certRotations, rotationsA+1, rotationsB+1)
	}
	if !bytes.Equal(certPublic(rotatedA), a.identity.PublicKey) || !bytes.Equal(certPublic(rotatedB), b.identity.PublicKey) {
		t.Fatal("renewal changed the long-term identity key")
	}
	if got := b.TrustedPeers()[0].PublicKey; !bytes.Equal(got, pinnedBefore) || !bytes.Equal(got, a.identity.PublicKey) {
		t.Fatal("renewal changed the peer pin")
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("renewal retry duplicated operation: %d/%d", writes, receipts)
	}

	// Move beyond the renewed certificate's own expiry. A new handshake must
	// renew again transparently instead of failing with an expired certificate.
	clock.Advance(24*time.Hour + time.Minute) // T0 + 42h2m
	if got, err := a.Send(ctx, lab.Owner, lab.Request); err != nil || got.Status != c.Committed {
		t.Fatalf("Send after second expiry: %+v %v", got, err)
	}
	if a.certRotations != rotationsA+2 || b.certRotations != rotationsB+2 {
		t.Fatalf("rotations after expiry = a:%d b:%d, want a:%d b:%d", a.certRotations, b.certRotations, rotationsA+2, rotationsB+2)
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("post-expiry retry duplicated operation: %d/%d", writes, receipts)
	}
	if _, err := a.Provider().Invoke(ctx, lab.Owner, peersRequest(lab.Owner, clock.Now().Add(time.Minute))); err != nil {
		t.Fatalf("Provider after renewal: %v", err)
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("Provider probe duplicated operation: %d/%d", writes, receipts)
	}

	// An old certificate is no longer accepted at the later clock.
	if _, err := peerPublicKey(tls.ConnectionState{PeerCertificates: []*x509.Certificate{oldClient.Leaf}}, clock.Now()); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("expired certificate validation error = %v, want ErrDenied", err)
	}
	// A stranger key is still untrusted after both peers renewed.
	stranger := newTestNode(t, filepath.Join(t.TempDir(), "stranger"), "C/stranger", "C", nil, func(cfg *Config) { cfg.Now = clock.Now })
	if _, ok := b.trust.byKey(stranger.identity.PublicKey); ok {
		t.Fatal("stranger key became trusted after renewal")
	}
	strangerCert, err := stranger.currentCertificate()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.DialTimeout("tcp", b.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(2 * time.Second))
	conn := tls.Client(raw, clientTLSConfig(strangerCert))
	if err := conn.Handshake(); err == nil {
		_ = writeFrame(conn, wireFrame{Version: uint32(c.Version), RPCID: "stranger-after-renewal", Kind: kindPing})
		if reply, err := readReply(conn); err == nil {
			t.Fatalf("stranger received reply after renewal: %+v", reply)
		}
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("stranger reached executor after renewal: %d/%d", writes, receipts)
	}
}

func TestLostReplyQueryAcrossCertificateRenewal(t *testing.T) {
	clock := &testClock{at: time.Date(2027, 1, 7, 8, 0, 0, 0, time.UTC)}
	a, b, fake, lab := clockedPair(t, clock,
		func(cfg *Config) { cfg.Attempts = 1; cfg.RetryDelay = time.Millisecond },
		func(cfg *Config) { cfg.ReplyFault = dropFirstReply(kindSend) })
	ctx := context.Background()
	got, err := a.Send(ctx, lab.Owner, lab.Request)
	if !errors.Is(err, c.ErrOffline) || got.Status != "" {
		t.Fatalf("first Send after dropped reply = %+v err=%v, want ErrOffline", got, err)
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("counts after lost reply = %d/%d, want 1/1", writes, receipts)
	}
	beforeA, beforeB := a.certRotations, b.certRotations
	pinnedKey := append([]byte(nil), b.TrustedPeers()[0].PublicKey...)

	// Both original certificates have expired. Query needs a fresh TLS
	// handshake with renewed certificates; it must retrieve the same receipt
	// rather than execute the write again.
	clock.Advance(25 * time.Hour)
	recovered, err := a.Query(ctx, lab.Owner, lab.Request.Operation())
	if err != nil || recovered.Status != c.Committed || recovered.TaskID != "T07" || recovered.Operation != lab.Request.Operation() {
		t.Fatalf("Query across renewal = %+v err=%v", recovered, err)
	}
	if a.certRotations != beforeA+1 || b.certRotations != beforeB+1 {
		t.Fatalf("Query did not renew certificates exactly once: a:%d b:%d", a.certRotations, b.certRotations)
	}
	if got := b.TrustedPeers()[0].PublicKey; !bytes.Equal(got, pinnedKey) {
		t.Fatal("Query changed the pinned identity")
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("Query across renewal changed counts: %d/%d", writes, receipts)
	}
	// Explicit resend after renewal still maps to the same operation.
	resent, err := a.Send(ctx, lab.Owner, lab.Request)
	if err != nil || resent.Status != c.Committed || resent.Operation != lab.Request.Operation() {
		t.Fatalf("resend after renewal = %+v err=%v", resent, err)
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("resend after renewal duplicated writes: %d/%d", writes, receipts)
	}
}

func TestConcurrentHandshakesShareOneCertificateRenewal(t *testing.T) {
	clock := &testClock{at: time.Date(2027, 1, 7, 8, 0, 0, 0, time.UTC)}
	a, b, fake, lab := clockedPair(t, clock, nil, nil)
	beforeA, beforeB := a.certRotations, b.certRotations
	clock.Advance(19 * time.Hour) // inside renewal window
	const workers = 24
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := a.Send(context.Background(), lab.Owner, lab.Request)
			if err != nil || got.Status != c.Committed {
				t.Errorf("concurrent Send during renewal = %+v err=%v", got, err)
			}
		}()
	}
	wg.Wait()
	if a.certRotations != beforeA+1 || b.certRotations != beforeB+1 {
		t.Fatalf("concurrent renewal generated multiple certificates: a:%d b:%d, want single rotation", a.certRotations-beforeA, b.certRotations-beforeB)
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatalf("concurrent renewal duplicated writes: %d/%d", writes, receipts)
	}
	// The renewed credentials remain pinned to the same long-term keys.
	if !bytes.Equal(certPublic(mustCert(t, a)), a.identity.PublicKey) || !bytes.Equal(certPublic(mustCert(t, b)), b.identity.PublicKey) {
		t.Fatal("concurrent renewal changed a long-term identity key")
	}
}

func mustCert(t *testing.T, n *Node) tls.Certificate {
	t.Helper()
	cert, err := n.currentCertificate()
	if err != nil {
		t.Fatal(err)
	}
	return cert
}
