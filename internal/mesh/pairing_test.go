package mesh

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestPairingPinsIdentityAndPersistsTrust(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "a")
	dirB := filepath.Join(t.TempDir(), "b")
	a := newTestNode(t, dirA, "A/workstation", "A", nil, nil)
	b := newTestNode(t, dirB, "A/laptop", "A", nil, nil)

	inv, err := a.CreateInvitation(5*time.Minute, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if inv.Inviter.Node != "A/workstation" || len(inv.Nonce) != 32 || len(inv.Signature) != 64 || inv.JoinerAudience != "owner" {
		t.Fatalf("unexpected invitation: %+v", inv)
	}
	acc, err := b.AcceptInvitation(inv, AcceptOptions{InviterAudience: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	peerB, err := a.CompleteInvitation(acc)
	if err != nil {
		t.Fatal(err)
	}
	if peerB.Node != "A/laptop" || peerB.Subject != "A" || peerB.Audience != "owner" || len(peerB.PublicKey) != 32 {
		t.Fatalf("wrong pinned peer: %+v", peerB)
	}
	ta := a.TrustedPeers()
	tb := b.TrustedPeers()
	if len(ta) != 1 || len(tb) != 1 || ta[0].Node != "A/laptop" || tb[0].Node != "A/workstation" {
		t.Fatalf("trust not mutual: a=%+v b=%+v", ta, tb)
	}
	if ta[0].PublicKey == nil || tb[0].PublicKey == nil {
		t.Fatal("missing pinned keys")
	}
	// A replay of the same acceptance must not create another trust entry.
	if _, err := a.CompleteInvitation(acc); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("replay error = %v, want ErrConflict", err)
	}
	if len(a.TrustedPeers()) != 1 {
		t.Fatal("replay changed trust store")
	}
	// Reopen both nodes from disk and verify the pins survive.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	a2, err := NewNode(Config{Dir: dirA, Node: "A/workstation", Subject: "A"})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := NewNode(Config{Dir: dirB, Node: "A/laptop", Subject: "A"})
	if err != nil {
		t.Fatal(err)
	}
	if len(a2.TrustedPeers()) != 1 || len(b2.TrustedPeers()) != 1 {
		t.Fatalf("trust did not persist: a=%d b=%d", len(a2.TrustedPeers()), len(b2.TrustedPeers()))
	}
	if a2.LocalFingerprint() == b2.LocalFingerprint() {
		t.Fatal("independent devices share a fingerprint")
	}
}

func TestInvitationRejectsTamperExpiryAndWrongUse(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "a")
	dirB := filepath.Join(t.TempDir(), "b")
	now := time.Date(2027, 1, 7, 8, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	a := newTestNode(t, dirA, "A/workstation", "A", nil, func(cfg *Config) { cfg.Now = clock })
	b := newTestNode(t, dirB, "B/reviewer", "B", nil, func(cfg *Config) { cfg.Now = clock })

	inv, err := a.CreateInvitation(5*time.Minute, "peer")
	if err != nil {
		t.Fatal(err)
	}
	tampered := *inv
	tampered.JoinerAudience = "owner"
	if _, err := b.AcceptInvitation(&tampered, AcceptOptions{InviterAudience: "owner"}); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("tampered invitation error = %v, want ErrDenied", err)
	}
	tampered = *inv
	tampered.Inviter.Addresses = append([]string{}, inv.Inviter.Addresses...)
	if len(tampered.Inviter.Addresses) > 0 {
		tampered.Inviter.Addresses[0] = "127.0.0.1:1"
	}
	if _, err := b.AcceptInvitation(&tampered, AcceptOptions{InviterAudience: "owner"}); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("tampered addresses error = %v, want ErrDenied", err)
	}
	if _, err := b.AcceptInvitation(inv, AcceptOptions{}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("missing audience error = %v, want ErrInvalid", err)
	}
	acc, err := b.AcceptInvitation(inv, AcceptOptions{InviterAudience: "peer"})
	if err != nil {
		t.Fatal(err)
	}
	badDigest := *acc
	// Always change a hex digit, even when the original starts with zero.
	prefix := "0"
	if acc.InvitationDigest[0] == '0' {
		prefix = "1"
	}
	badDigest.InvitationDigest = prefix + acc.InvitationDigest[1:]
	if _, err := a.CompleteInvitation(&badDigest); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("bad digest error = %v, want ErrConflict", err)
	}
	badKey := *acc
	badKey.Accepter = acc.Accepter
	badKey.Accepter.PublicKey = append([]byte{}, acc.Accepter.PublicKey...)
	badKey.Accepter.PublicKey[0] ^= 0xff
	if _, err := a.CompleteInvitation(&badKey); !errors.Is(err, c.ErrDenied) && !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("bad accepter key error = %v, want ErrDenied/ErrInvalid", err)
	}
	// Failed attempts must not consume the invitation: the real acceptance works.
	p, err := a.CompleteInvitation(acc)
	if err != nil {
		t.Fatalf("valid acceptance after rejected ones: %v", err)
	}
	if p.Node != "B/reviewer" || p.Audience != "peer" {
		t.Fatalf("wrong completed peer: %+v", p)
	}
	// Expired invitations are rejected.
	expired, err := a.CreateInvitation(time.Minute, "peer")
	if err != nil {
		t.Fatal(err)
	}
	clock2 := now.Add(2 * time.Minute)
	b.cfg.Now = func() time.Time { return clock2 }
	if _, err := b.AcceptInvitation(expired, AcceptOptions{InviterAudience: "peer"}); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("expired invitation error = %v, want ErrConflict", err)
	}
}

func TestTrustStoreRefusesIdentityRebinding(t *testing.T) {
	a := newTestNode(t, filepath.Join(t.TempDir(), "a"), "A/workstation", "A", nil, nil)
	b := newTestNode(t, filepath.Join(t.TempDir(), "b"), "B/reviewer", "B", nil, nil)
	pairTestNodes(t, a, b)
	old := a.TrustedPeers()[0]

	// Another identity claiming B's node name cannot replace the pin.
	impostorKey := append([]byte{}, b.identity.PublicKey...)
	impostorKey[0] ^= 0xff
	impostor := old
	impostor.PublicKey = impostorKey
	if err := a.trust.put(impostor); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("rebind error = %v, want ErrConflict", err)
	}
	if got := a.TrustedPeers()[0]; string(got.PublicKey) != string(old.PublicKey) {
		t.Fatal("trust pin was overwritten")
	}
	// Reusing the same key under a different node name is also rejected.
	alias := old
	alias.Node = "B/alias"
	if err := a.trust.put(alias); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("alias error = %v, want ErrConflict", err)
	}
}

func TestIdentityFileRejectsMismatchedAlias(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a")
	if _, err := NewNode(Config{Dir: dir, Node: "A/workstation", Subject: "A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewNode(Config{Dir: dir, Node: "A/other", Subject: "A"}); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("alias mismatch error = %v, want ErrConflict", err)
	}
	if _, err := NewNode(Config{Dir: dir, Node: "A/workstation", Subject: "B"}); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("subject mismatch error = %v, want ErrConflict", err)
	}
}
