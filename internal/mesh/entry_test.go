package mesh

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLighthouseEntry(t *testing.T) {
	h, admin, _ := startLight(t, true)
	ctx := context.Background()
	dir := filepath.Dir(admin)
	code, expiry, e := IssueLighthouseEntry(dir)
	if e != nil || time.Until(expiry) < 23*time.Hour || time.Until(expiry) > 24*time.Hour {
		t.Fatal(e)
	}
	register := func() string {
		file := filepath.Join(t.TempDir(), "client")
		if e := RegisterLighthouse(ctx, file, h.access.Address, code); e != nil {
			t.Fatal(e)
		}
		if e := CheckLighthouse(ctx, file); e != nil {
			t.Fatal(e)
		}
		return file
	}
	a, b, c := register(), register(), register()
	other, _, _ := startLight(t, false)
	if RegisterLighthouse(ctx, b+"wrong", other.access.Address, code) == nil {
		t.Fatal("wrong key")
	}
	raw, _ := decodeCode(code, "LH1-", 32)
	if h.entry(entryRequest{Op: "register", Key: append(raw[16:], make([]byte, 16)...)}, time.Now().Add(25*time.Hour)).Error == "" {
		t.Fatal("accepted expired code")
	}
	n := lightNode(t, "A/one", a)
	inv, err := n.OwnInvitation()
	if err != nil {
		t.Fatal(err)
	}
	netCode, err := PublishNetwork(ctx, a, "My classroom", *inv)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := decodeCode(netCode, "NET1-", 16)
	slot := sumEntry(key)
	files, _ := os.ReadDir(filepath.Join(dir, "invitations"))
	blob, _ := os.ReadFile(filepath.Join(dir, "invitations", files[0].Name()))
	if bytes.Contains(blob, []byte("My classroom")) || bytes.Contains(blob, []byte(netCode)) {
		t.Fatal("plain text invite")
	}
	for _, claim := range []bool{false, true, true} {
		v, e := ReadNetwork(ctx, b, netCode, claim)
		if e != nil || v.Network != "My classroom" || v.Invite.ID != inv.ID {
			t.Fatal(e)
		}
	}
	if v, e := ReadNetwork(ctx, c, netCode, true); e != nil || v.Invite.ID != inv.ID {
		t.Fatal("second join", e)
	}
	if CancelNetwork(ctx, c, netCode) == nil {
		t.Fatal("another device revoked")
	}
	auth, _ := readLight(b)
	if h.entry(entryRequest{Op: "view", Slot: slot, Key: auth.Access}, time.Now().Add(25*time.Hour)).Error == "" {
		t.Fatal("expired invitation")
	}
	if !h.validAccess(auth.Access) {
		t.Fatal("registration lost")
	}
	if CancelNetwork(ctx, a, netCode) != nil {
		t.Fatal("publisher revoke")
	}
	if _, e := ReadNetwork(ctx, b, netCode, true); e == nil {
		t.Fatal("revoked invitation")
	}
}

func TestNetworkOfferRestartAndLostAck(t *testing.T) {
	dir := t.TempDir()
	open := func() *Node { return newTestNode(t, dir, "A/first", "A", nil, nil) }
	a := open()
	publish := func() *Invitation {
		inv, err := a.OwnInvitation()
		if err != nil {
			t.Fatal(err)
		}
		if err = a.SaveNetworkOffer(inv.ID); err != nil {
			t.Fatal(err)
		}
		return inv
	}
	old := publish()
	inv := publish()
	if a.OwnInvitationPending(old.ID) {
		t.Fatal("replaced invitation still usable")
	}
	_ = a.Close()
	a = open()
	if !a.OwnInvitationPending(inv.ID) || a.OwnInvitationPending(old.ID) {
		t.Fatal("incorrect invitation restored")
	}
	accept := func(name string) *Acceptance {
		b := newTestNode(t, t.TempDir(), name, "A", nil, nil)
		acc, err := b.AcceptInvitation(inv, AcceptOptions{InviterAudience: "own-device"})
		if err != nil {
			t.Fatal(err)
		}
		return acc
	}
	first, second := accept("A/second"), accept("A/third")
	if _, err := a.CompletePair(first, nil); err != nil {
		t.Fatal(err)
	}
	_ = a.Close()
	a = open()
	if !a.OwnInvitationPending(inv.ID) {
		t.Fatal("active code lost on restart")
	}
	a.pendingMu.Lock()
	good, bad := a.alreadyPairedLocked(*first), a.alreadyPairedLocked(*second)
	a.pendingMu.Unlock()
	if !good || bad {
		t.Fatal("receipt retry did not bind to the accepted key")
	}
	if _, err := a.CompletePair(second, nil); err != nil || len(a.TrustedPeers()) != 2 {
		t.Fatal("second device rejected", err)
	}
	if _, err := a.CompletePair(first, nil); err != nil || len(a.TrustedPeers()) != 2 {
		t.Fatal("duplicate receipt changed trust", err)
	}
	if !a.CancelOwnInvitation(inv.ID) {
		t.Fatal("cancel")
	}
	_ = a.Close()
	a = open()
	if a.OwnInvitationPending(inv.ID) {
		t.Fatal("cancelled invitation restored")
	}
	if _, err := a.CompletePair(first, nil); err == nil || len(a.TrustedPeers()) != 2 {
		t.Fatal("cancellation did not close new admissions or removed a member")
	}
}

func TestSharedCodesConcurrentAndLegacy(t *testing.T) {
	h, admin, _ := startLight(t, true)
	ctx, dir := t.Context(), filepath.Dir(admin)
	code, until, err := IssueLighthouseEntry(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := decodeCode(code, "LH1-", 32)
	legacy := append(bytes.Clone(raw[16:]), bytes.Repeat([]byte{7}, 16)...)
	path := passPath(dir, raw[16:])
	if err := writeJSONAtomic(path, entryPass{Until: until, Digest: sumEntry(legacy)}, 0600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	a := newTestNode(t, home, "A/source", "A", nil, nil)
	inv, err := a.OwnInvitation()
	if err != nil {
		t.Fatal(err)
	}
	first := newTestNode(t, t.TempDir(), "A/old", "A", nil, nil)
	acc, err := first.AcceptInvitation(inv, AcceptOptions{InviterAudience: "own-device"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.CompletePair(acc, nil); err != nil {
		t.Fatal(err)
	}
	if err = writeJSONAtomic(a.offerPath(), savedOffer{Invite: *inv, Node: acc.Accepter.Node, PublicKey: acc.Accepter.PublicKey}, 0600); err != nil {
		t.Fatal(err)
	}
	_ = a.Close()
	a = newTestNode(t, home, "A/source", "A", nil, nil)
	codeNet, err := PublishNetwork(ctx, admin, "team", *inv)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := decodeCode(codeNet, "NET1-", 16)
	f := filepath.Join(dir, "invitations", fmt.Sprintf("%x.json", sumEntry(k)))
	var slot entrySlot
	b, err := os.ReadFile(f)
	if err != nil || decodeStrict(b, &slot) != nil {
		t.Fatal("slot missing")
	}
	slot.Claim = sumEntry(legacy)
	if err = writeJSONAtomic(f, slot, 0600); err != nil {
		t.Fatal(err)
	}
	const total = 8
	var wg sync.WaitGroup
	keys := make([][]byte, total)
	for i := range total {
		client := newTestNode(t, t.TempDir(), fmt.Sprintf("A/device%d", i), "A", nil, nil)
		file := filepath.Join(t.TempDir(), "access")
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := RegisterLighthouse(ctx, file, h.access.Address, code); err != nil {
				t.Error(err)
				return
			}
			access, err := readLight(file)
			if err != nil {
				t.Error(err)
				return
			}
			keys[i] = access.Access
			v, err := ReadNetwork(ctx, file, codeNet, true)
			if err != nil {
				t.Error(err)
				return
			}
			receipt, err := client.AcceptInvitation(&v.Invite, AcceptOptions{InviterAudience: "own-device"})
			if err != nil {
				t.Error(err)
				return
			}
			if _, err = a.CompletePair(receipt, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(a.TrustedPeers()) != total+1 {
		t.Fatal("lost concurrent pairings", len(a.TrustedPeers()))
	}
	seen := map[string]bool{}
	for _, key := range append(keys, legacy) {
		if !h.validAccess(key) || seen[string(key)] {
			t.Fatal("invalid or duplicate key")
		}
		seen[string(key)] = true
	}
	if err := writeJSONAtomic(path, entryPass{Until: time.Now().Add(-time.Minute)}, 0600); err != nil {
		t.Fatal(err)
	}
	stopCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go h.expireEntries(stopCtx)
	if RegisterLighthouse(ctx, filepath.Join(t.TempDir(), "new"), h.access.Address, code) == nil {
		t.Fatal("expired code admitted a new device")
	}
	for _, key := range keys {
		if !h.validAccess(key) {
			t.Fatal("expiration invalidated a registered client")
		}
	}
	if err := RevokeLighthouseEntry(dir, code); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if h.validAccess(key) {
			t.Fatal("revoked pass admitted a client")
		}
	}
}
func TestLighthouseLostRegistrationReply(t *testing.T) {
	h, admin, _ := startLight(t, false)
	dir := filepath.Dir(admin)
	code, _, err := IssueLighthouseEntry(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := decodeCode(code, "LH1-", 32)
	key := append(bytes.Clone(raw[16:]), bytes.Repeat([]byte{4}, 16)...)
	file := filepath.Join(t.TempDir(), "desktop-network")
	if err = writeJSONAtomic(file+".pending", lightAccess{Address: h.access.Address, Access: key, PublicKey: raw}, 0600); err != nil {
		t.Fatal(err)
	}
	if reply := h.entry(entryRequest{Op: "register", Key: key}, time.Now()); reply.Error != "" {
		t.Fatal(reply.Error)
	}
	if err = RegisterLighthouse(t.Context(), file, h.access.Address, code); err != nil {
		t.Fatal(err)
	}
	if err = RevokeLighthouseEntry(dir, code); err != nil {
		t.Fatal(err)
	}
	if CheckLighthouse(t.Context(), file) == nil {
		t.Fatal("revocation not enforced")
	}
}
