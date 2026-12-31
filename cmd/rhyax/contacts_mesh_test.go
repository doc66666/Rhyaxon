//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/mesh"
)

func networkPeople(t *testing.T, n int) []*station {
	t.Helper()
	_, addr, key := memberLight(t)
	var group []*station
	for i := range n {
		w := memberWizard(t, addr, key)
		group = append(group, memberJoin(t, w, string(rune('A'+i)), ""))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	waitStrict(t, ctx, func() bool {
		for _, s := range group {
			if !s.link.(*meshLink).WANStatus().Reserved {
				return false
			}
		}
		return true
	})
	return group
}
func contactOp(s *station, ctx context.Context, op, value string, in any) (any, error) {
	b, _ := json.Marshal(in)
	return s.action(ctx, request{Op: "contacts." + op, ID: s.host.Node, Material: value, Payload: b})
}
func contactReq(t *testing.T, s *station, op, value string, in any) any {
	t.Helper()
	out, err := contactOp(s, t.Context(), op, value, in)
	mustPlan(t, err)
	return out
}
func TestContactBoard(t *testing.T) {
	nodes := networkPeople(t, 4)
	a, b, c, d := nodes[0], nodes[1], nodes[2], nodes[3]
	get := func(s *station, op, name string) mesh.ContactView {
		t.Helper()
		r := contactReq(t, s, op, name, nil).(mesh.ContactView)
		if r.Status != "ready" {
			t.Fatal(op, r.Status)
		}
		return r
	}
	if len(get(b, "list", "").Cards) != 0 {
		t.Fatal("not opted in")
	}
	if _, err := a.action(t.Context(), request{Op: "contacts.show", ID: b.host.Node, Material: "bad"}); err == nil {
		t.Fatal("wrong local identity")
	}
	visible := get(a, "show", "山岚")
	other := get(b, "list", "")
	if visible.Public == nil || len(other.Cards) != 1 || other.Cards[0].Name != "山岚" || len(other.Cards[0].Invite.Inviter.Addresses) > 0 {
		t.Fatal("bad directory")
	}
	changed := other.Cards[0]
	changed.Name = "冒名"
	if _, err := contactOp(b, t.Context(), "add", "", changed); err == nil {
		t.Fatal("forged name accepted")
	}
	if contactReq(t, b, "add", "", other.Cards[0]) != true || a.coopEpoch(b.host.Node) == "" {
		t.Fatal("pair failed")
	}
	if contactReq(t, b, "labels", "", nil).(map[string]string)[a.host.Node] != "山岚" || len(contactReq(t, c, "labels", "", nil).(map[string]string)) != 0 {
		t.Fatal("labels are limited to matched contacts")
	}
	peers := b.link.(*meshLink).TrustedPeers()
	peers[0].PublicKey = nil
	if len(contactLabels(peers, other.Cards)) != 0 {
		t.Fatal("name followed a different key")
	}
	priv := get(a, "code", "小山")
	if priv.Private == nil || priv.Private.Code == "" || get(a, "code", "小山").Private.Code != priv.Private.Code {
		t.Fatal("private code lost")
	}
	get(a, "hide", "")
	if len(contactReq(t, b, "labels", "", nil).(map[string]string)) != 0 {
		t.Fatal("hidden or private card still visible")
	}
	if len(get(c, "list", "").Cards) > 0 || a.link.(*meshLink).OwnInvitationPending(other.Cards[0].Invite.ID) {
		t.Fatal("hide did not revoke")
	}
	for _, s := range []*station{c, d} {
		card := contactReq(t, s, "lookup", priv.Private.Code, nil).(mesh.ContactCard)
		if card.Name != "小山" || contactReq(t, s, "add", "", card) != true || a.coopEpoch(s.host.Node) == "" {
			t.Fatal("code reuse failed")
		}
	}
	if get(a, "revoke", "").Private != nil {
		t.Fatal("not revoked")
	}
	if _, err := contactOp(b, t.Context(), "lookup", priv.Private.Code, nil); err == nil {
		t.Fatal("revoked code works")
	}
	if _, err := contactOp(b, t.Context(), "lookup", "NET1-not-a-contact", nil); err == nil {
		t.Fatal("wrong audience")
	}
	if len(a.link.(*meshLink).ownerEpochs()) != 0 || len(a.link.(*meshLink).TrustedPeers()) != 3 {
		t.Fatal("unexpected relationship")
	}
	_, status := auditText(t, a, b, "你好", 1)
	if status != 200 {
		t.Fatal(status)
	}
	a.flushChat(t.Context(), chatTestThread(t, a, b))
	page, err := chatTestThread(t, b, a).page(false, 0)
	mustPlan(t, err)
	if len(page.Items) != 1 || len(page.Items[0].Attachments) != 1 {
		t.Fatal("chat not delivered")
	}
	t.Log("private by default, signed card, auto reply, 2 redemptions, hide, revoke, established chat+file verified")
}
func TestContactDesktopFixture(t *testing.T) {
	path := os.Getenv("RHY_CONTACT_FIXTURE")
	if path == "" {
		t.Skip("manual desktop harness")
	}
	t.Chdir("../..")
	nodes := networkPeople(t, 3)
	contactReq(t, nodes[1], "show", "林川", nil)
	contactReq(t, nodes[2], "show", "许青禾", nil)
	var urls []string
	for _, s := range nodes {
		go s.watch(t.Context())
		h := httptest.NewUnstartedServer(nil)
		h.Config.Handler = s.handler(s.engine, h.Listener.Addr().String())
		h.Start()
		defer h.Close()
		urls = append(urls, h.URL)
	}
	b, _ := json.Marshal(urls)
	mustPlan(t, os.WriteFile(path, b, 0600))
	for i := 0; i < 1200; i++ {
		if _, err := os.Stat(path + ".done"); err == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("fixture client did not finish")
}

// Run against an unmodified v0.5.2 service binary, on an isolated loopback address.
func TestContactLegacyLight(t *testing.T) {
	bin := os.Getenv("RHY_052_LIGHTHOUSE")
	if bin == "" {
		t.Skip("requires v0.5.2 service binary")
	}
	dir := t.TempDir()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	mustPlan(t, err)
	addr := l.Addr().String()
	mustPlan(t, l.Close())
	mustPlan(t, mesh.InitLighthouse(dir, addr))
	ticket, _, err := mesh.IssueLighthouseEntry(dir)
	mustPlan(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, bin, "-state", dir, "-listen", addr)
	mustPlan(t, cmd.Start())
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	start, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	waitStrict(t, start, func() bool {
		c, e := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if e != nil {
			return false
		}
		_ = c.Close()
		return true
	})
	a := memberJoin(t, memberWizard(t, addr, ticket), "甲", "")
	b := memberJoin(t, memberWizard(t, addr, ticket), "乙", "")
	ready, end := context.WithTimeout(ctx, 15*time.Second)
	defer end()
	waitStrict(t, ready, func() bool { return a.link.(*meshLink).WANStatus().Reserved && b.link.(*meshLink).WANStatus().Reserved })
	if v := contactReq(t, a, "list", "", nil).(mesh.ContactView); v.Status != "unavailable" || len(v.Cards) > 0 {
		t.Fatal("old directory response", v.Status)
	}
	v := contactReq(t, a, "code", "山川", nil).(mesh.ContactView)
	if v.Private == nil {
		t.Fatal("private invitation missing")
	}
	card := contactReq(t, b, "lookup", v.Private.Code, nil).(mesh.ContactCard)
	if contactReq(t, b, "add", "", card) != true || a.coopEpoch(b.host.Node) == "" {
		t.Fatal("contact failed")
	}
	_, status := auditText(t, b, a, "旧灯塔联测", 1)
	if status != 200 {
		t.Fatal(status)
	}
	b.flushChat(t.Context(), chatTestThread(t, b, a))
	page, err := chatTestThread(t, a, b).page(false, 0)
	mustPlan(t, err)
	if len(page.Items) != 1 || len(page.Items[0].Attachments) != 1 {
		t.Fatal("message or file not delivered")
	}
	t.Log("v0.5.2 lighthouse: directory unavailable, private code, automatic receipt, direct message and attachment passed")
}

func TestContactReboot(t *testing.T) {
	_, addr, ticket := memberLight(t)
	wa, wb := memberWizard(t, addr, ticket), memberWizard(t, addr, ticket)
	a, b := memberJoin(t, wa, "甲", ""), memberJoin(t, wb, "乙", "")
	ctx, stop := context.WithTimeout(t.Context(), 40*time.Second)
	defer stop()
	waitStrict(t, ctx, func() bool { return a.link.(*meshLink).WANStatus().Reserved && b.link.(*meshLink).WANStatus().Reserved })
	pub := contactReq(t, a, "show", "公开", nil).(mesh.ContactView).Public
	v := contactReq(t, a, "code", "仅凭码", nil).(mesh.ContactView)
	if pub == nil || v.Private == nil {
		t.Fatal("missing credentials")
	}
	other := networkPeople(t, 1)[0]
	if len(contactReq(t, other, "list", "", nil).(mesh.ContactView).Cards) != 0 {
		t.Fatal("directory crossed lighthouses")
	}
	if _, err := contactOp(other, ctx, "lookup", v.Private.Code, nil); err == nil {
		t.Fatal("wrong lighthouse accepted code")
	}
	wa.b.stop()
	waitStrict(t, ctx, func() bool {
		r := contactReq(t, b, "list", "", nil).(mesh.ContactView)
		return r.Status == "ready" && len(r.Cards) == 0
	})
	card := contactReq(t, b, "lookup", v.Private.Code, nil).(mesh.ContactCard)
	r := contactReq(t, b, "add", "", card)
	if q, ok := r.(map[string]any); !ok || q["queued"] != true {
		t.Fatal("no pending receipt")
	}
	wb.b.stop()
	mustPlan(t, wa.b.start(a.host.Node))
	mustPlan(t, wb.b.start(b.host.Node))
	again, remote := wa.hub.station.Load(), wb.hub.station.Load()
	waitStrict(t, ctx, func() bool {
		remote.link.(*meshLink).RetryContactReply(ctx)
		return again.link.(*meshLink).WANStatus().Reserved && again.coopEpoch(b.host.Node) != "" && remote.coopEpoch(a.host.Node) != ""
	})
	next := contactReq(t, again, "list", "", nil).(mesh.ContactView)
	if next.Status != "ready" || next.Public != nil || next.Private == nil || next.Private.Code != v.Private.Code || again.link.(*meshLink).OwnInvitationPending(pub.Invite.ID) {
		t.Fatal("wrong visibility after restart")
	}
	t.Log("separate lighthouses, listing removed on exit, offline code and queued receipt across both restarts verified")
}
