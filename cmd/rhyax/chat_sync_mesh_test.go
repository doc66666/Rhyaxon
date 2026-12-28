//go:build mesh

package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func connectChatDevices(t *testing.T, a, b *station) {
	t.Helper()
	pairForProfile(t, a, b)
	mustPlan(t, a.grantChat(b.host.Node, true))
	mustPlan(t, b.grantChat(a.host.Node, true))
}
func testChatReplica(t *testing.T, device *station, key string) *chatThread {
	t.Helper()
	v, err := device.action(t.Context(), request{Op: "network"})
	mustPlan(t, err)
	for _, m := range v.(localNetwork).Mirrors {
		if m.Node == "@"+key {
			thread, err := device.chatRoom(m.Node, m.ChatEpoch, true)
			mustPlan(t, err)
			return thread
		}
	}
	t.Fatal("no local contact for", key)
	return nil
}

func TestChatOwnerSync(t *testing.T) {
	ctx := t.Context()
	alice, bob := freshID("u-")+"/", freshID("u-")+"/"
	node := func(owner string) *station { return enrolledStation(t, owner+freshID("d-"), offline{}) }
	a, b, phone, tablet, pc := node(alice), node(bob), node(bob), node(bob), node(alice)
	pairPlan(t, a, b)
	pairForProfile(t, b, phone)
	connectChatDevices(t, phone, tablet)
	connectChatDevices(t, a, pc)
	src, dst := chatTestThread(t, a, b), chatTestThread(t, b, a)
	send := func(n *station, thread *chatThread, text string, data []byte) chatMessage {
		m := chatMessage{ID: rand.Text(), Text: text}
		if data != nil {
			f := chatFile{ID: m.ID + ".0", Name: "北厅交班.csv", Digest: reportSum(data), Bytes: int64(len(data))}
			m.Attachments = []chatFile{f}
			mustPlan(t, os.MkdirAll(filepath.Dir(thread.blob(f)), 0700))
			mustPlan(t, os.WriteFile(thread.blob(f), data, 0600))
		}
		mustPlan(t, n.chat.append(thread, chatEntry{chatMessage: m, From: n.host.Owner, Mine: true}))
		n.flushChat(ctx, thread)
		return m
	}
	data := bytes.Repeat([]byte("hall,a,312\r\n"), 55000)
	msg := send(a, src, "北展厅交接，请核对", data)
	if len(src.queue) > 0 || !validChatBlob(dst.blob(msg.Attachments[0]), msg.Attachments[0]) {
		t.Fatal("ACK without durable attachment")
	}
	if err := b.grantChat(a.host.Node, true); !errors.Is(err, c.ErrDenied) {
		t.Fatal("external grant", err)
	}
	mustPlan(t, phone.syncChat(ctx, b.host.Node))
	if !phone.chatAllowed(b.host.Node) || !b.chatAllowed(phone.host.Node) {
		t.Fatal("owner chat not synced at pairing")
	}
	var leaked []chatRoute
	if err := a.host.Call(ctx, a.link, b.host.Node, bridge.Share{Task: "directory"}, "directory.chat.owner.rooms", nil, &leaked); !errors.Is(err, c.ErrDenied) {
		t.Fatal("external member read contact list", err)
	}
	mustPlan(t, b.grantChat(phone.host.Node, true))
	mustPlan(t, pc.syncChat(ctx, a.host.Node))
	if len(testChatReplica(t, pc, src.epoch).queue) != 0 {
		t.Fatal("sender replica re-dispatched message")
	}
	addr, dir := a.link.(*meshLink).Addr(), a.coop.dir
	mustPlan(t, a.link.Close())
	// The other user's phone and tablet never paired with Alice. Even their
	// first synchronization starts after the original sender disappears.
	mustPlan(t, phone.syncChat(ctx, b.host.Node))
	mustPlan(t, tablet.syncChat(ctx, phone.host.Node))
	copy := testChatReplica(t, tablet, dst.epoch)
	// A mirrored read goes back through the same two authorized devices.
	mustPlan(t, copy.markRead(1, ""))
	mustPlan(t, tablet.syncChat(ctx, phone.host.Node))
	mustPlan(t, phone.syncChat(ctx, b.host.Node))
	if dst.readCount.Load() != 1 || src.readCount.Load() != 0 {
		t.Fatal("read cursor did not stay within one user's devices")
	}
	if err := copy.markRead(2, ""); err == nil {
		t.Fatal("future cursor accepted")
	}
	f, err := copy.attachment(msg.ID+".0", false)
	mustPlan(t, err)
	path, err := tablet.fetchChat(ctx, copy, f, false)
	mustPlan(t, err)
	content, err := os.ReadFile(path)
	mustPlan(t, err)
	if !bytes.Equal(content, data) {
		t.Fatal("wrong offline attachment")
	}
	mustPlan(t, tablet.syncChat(ctx, phone.host.Node))
	if copy.incoming.Load() != 1 {
		t.Fatal("sync duplicated message")
	}
	if _, ok := tablet.link.Identity(a.host.Node); ok {
		t.Fatal("synced chat leaked a mesh pairing")
	}
	// Reply over two owner links, then restore the external pair.
	response := send(tablet, copy, "已核验", data[:170000])
	phoneCopy := testChatReplica(t, phone, dst.epoch)
	phone.flushChat(ctx, phoneCopy)
	if len(dst.queue) != 1 {
		t.Fatal("gateway did not queue reply", len(dst.queue))
	}
	mustPlan(t, a.connect(dir, addr))
	b.flushChat(ctx, dst)
	if len(dst.queue) > 0 {
		t.Fatal("reply not delivered")
	}
	mustPlan(t, phone.syncChat(ctx, b.host.Node))
	mustPlan(t, tablet.syncChat(ctx, phone.host.Node))
	mustPlan(t, pc.syncChat(ctx, a.host.Node))
	for _, th := range []*chatThread{copy, phoneCopy, dst, src, testChatReplica(t, pc, src.epoch)} {
		page, err := th.page(false, 0)
		mustPlan(t, err)
		if len(page.Items) != 2 || len(th.queue) != 0 || page.Items[1].ID != response.ID || page.Items[1].Mine && page.Items[1].State != "sent" {
			t.Fatal("wrong receipt or duplicate", page)
		}
		if !validChatBlob(th.blob(response.Attachments[0]), response.Attachments[0]) {
			t.Fatal("reply not available offline")
		}
	}
	// Receipts and queues survive cold restart, without the original route online.
	tablet2 := localStation(tablet.engine, tablet.host.Node)
	tabletDir := tablet.coop.dir
	mustPlan(t, tablet.link.Close())
	mustPlan(t, tablet2.connect(tabletDir, "127.0.0.1:0"))
	defer tablet2.link.Close()
	restored := testChatReplica(t, tablet2, dst.epoch)
	if len(restored.queue) != 0 || len(restored.published) != 2 {
		t.Fatal("replayed on restart")
	}
	mustPlan(t, b.grantChat(phone.host.Node, false))
	if err = phone.syncChat(ctx, b.host.Node); !errors.Is(err, c.ErrDenied) {
		t.Fatal("read after revocation", err)
	}
	if _, err = phone.chatRoom(phoneCopy.peer, phoneCopy.epoch, true); !errors.Is(err, c.ErrDenied) {
		t.Fatal("stale route")
	}
	mustPlan(t, tablet2.syncChat(ctx, phone.host.Node))
	if len(tablet2.mirrorRooms()) != 0 {
		t.Fatal("stale route propagated")
	}
}

func TestChatSyncPages(t *testing.T) {
	owner := freshID("u-") + "/"
	a := enrolledStation(t, owner+freshID("d-"), offline{})
	phone := enrolledStation(t, owner+freshID("d-"), offline{})
	b := coopNode(t, "guest/pc", offline{})
	pairPlan(t, a, b)
	connectChatDevices(t, a, phone)
	dest := chatTestThread(t, a, b)
	for i := 0; i < 53; i++ {
		m := chatMessage{ID: rand.Text(), Text: fmt.Sprint(i)}
		mustPlan(t, a.chat.append(dest, chatEntry{chatMessage: m, From: "guest"}))
	}
	mustPlan(t, phone.syncChat(t.Context(), a.host.Node))
	mirror := testChatReplica(t, phone, dest.epoch)
	if mirror.incoming.Load() != 53 {
		t.Fatal("incomplete backfill")
	}
	if len(phone.shareableRooms(a.host.Node)) != 0 {
		t.Fatal("echoed own path")
	}
	if err := phone.grantChat(a.host.Node, false); err != nil || len(phone.mirrorRooms()) != 0 {
		t.Fatal("local revoke failed", err)
	}
}

func TestChatMissingLegacyAttachment(t *testing.T) {
	owner := freshID("u-") + "/"
	desk := enrolledStation(t, owner+freshID("d-"), offline{})
	mobile := enrolledStation(t, owner+freshID("d-"), offline{})
	sender := coopNode(t, "guest/pc", offline{})
	pairPlan(t, sender, desk)
	connectChatDevices(t, desk, mobile)
	src, dst := chatTestThread(t, sender, desk), chatTestThread(t, desk, sender)
	data := []byte("old invitation")
	id := rand.Text()
	f := chatFile{ID: id + ".0", Name: "legacy.txt", Bytes: int64(len(data)), Digest: reportSum(data)}
	old := chatMessage{ID: id, Attachments: []chatFile{f}}
	mustPlan(t, sender.chat.append(src, chatEntry{chatMessage: old, From: "guest", Mine: true, State: "sent"}))
	mustPlan(t, desk.chat.append(dst, chatEntry{chatMessage: old, From: "guest"}))
	mustPlan(t, desk.chat.append(dst, chatEntry{chatMessage: chatMessage{ID: rand.Text(), Text: "later"}, From: "guest"}))
	mustPlan(t, mobile.syncChat(t.Context(), desk.host.Node))
	copy := testChatReplica(t, mobile, dst.epoch)
	if copy.incoming.Load() != 2 {
		t.Fatal("legacy manifest stalled subsequent messages")
	}
	mustPlan(t, os.MkdirAll(filepath.Dir(src.blob(f)), 0700))
	mustPlan(t, os.WriteFile(src.blob(f), data, 0600))
	path, err := mobile.fetchChat(t.Context(), copy, f, false)
	mustPlan(t, err)
	if !validChatBlob(path, f) || !validChatBlob(dst.blob(f), f) {
		t.Fatal("lazy repair did not restore durable copies")
	}
}

func TestChatStagedFileResume(t *testing.T) {
	a := coopNode(t, "press/desk", offline{})
	b := coopNode(t, "venue/phone", offline{})
	pairPlan(t, a, b)
	src, dst := chatTestThread(t, a, b), chatTestThread(t, b, a)
	id := rand.Text()
	data := bytes.Repeat([]byte("abc"), chatBlock)
	f := chatFile{ID: id + ".0", Name: "draft.csv", Digest: reportSum(data), Bytes: int64(len(data))}
	m := chatMessage{ID: id, Attachments: []chatFile{f}}
	mustPlan(t, os.MkdirAll(filepath.Dir(src.blob(f)), 0700))
	mustPlan(t, os.WriteFile(src.blob(f), data, 0600))
	mustPlan(t, a.chat.append(src, chatEntry{chatMessage: m, Mine: true, From: "press"}))
	var ack chatAck
	mustPlan(t, a.host.Call(t.Context(), a.link, b.host.Node, bridge.Share{Task: "directory"}, "directory.chat.deliver", chatDelivery{Message: m, Data: data[:chatBlock]}, &ack))
	if dst.incoming.Load() != 0 || ack.Offset != chatBlock || ack.State != "need" {
		t.Fatal("partial file was committed", ack)
	}
	addr, dir := b.link.(*meshLink).Addr(), b.coop.dir
	mustPlan(t, b.link.Close())
	mustPlan(t, b.connect(dir, addr))
	ack = chatAck{}
	mustPlan(t, a.host.Call(t.Context(), a.link, b.host.Node, bridge.Share{Task: "directory"}, "directory.chat.deliver", chatDelivery{Message: m}, &ack))
	if ack.State != "need" || ack.Offset != chatBlock {
		t.Fatal("lost checkpoint on reconnect", ack)
	}
	a.flushChat(t.Context(), src)
	if len(src.queue) != 0 || dst.incoming.Load() != 1 || !validChatBlob(dst.blob(f), f) {
		t.Fatal("bad completion")
	}
}

func TestChatMultiplePaths(t *testing.T) {
	ctx := t.Context()
	owner := freshID("u-") + "/"
	device := func() *station { return enrolledStation(t, owner+freshID("d-"), offline{}) }
	a, b, c1 := device(), device(), device()
	outside := coopNode(t, "guest/pc", offline{})
	pairPlan(t, outside, a)
	connectChatDevices(t, a, b)
	connectChatDevices(t, b, c1)
	connectChatDevices(t, c1, a)
	thread := chatTestThread(t, a, outside)
	add := func(text string) {
		mustPlan(t, a.chat.append(thread, chatEntry{chatMessage: chatMessage{ID: rand.Text(), Text: text}, From: "guest"}))
	}
	add("first")
	mustPlan(t, b.syncChat(ctx, a.host.Node))
	mustPlan(t, c1.syncChat(ctx, b.host.Node))
	mustPlan(t, c1.syncChat(ctx, a.host.Node))
	mustPlan(t, b.syncChat(ctx, c1.host.Node))
	copy := testChatReplica(t, c1, thread.epoch)
	if copy.incoming.Load() != 1 || c1.mirrorRooms()[thread.epoch].via != a.host.Node {
		t.Fatal("duplicate or longer route selected")
	}
	add("second")
	mustPlan(t, b.syncChat(ctx, a.host.Node))
	mustPlan(t, c1.syncChat(ctx, b.host.Node))
	if copy.incoming.Load() != 2 {
		t.Fatal("preferred but stale path blocked a fresh update")
	}
	mustPlan(t, c1.syncChat(ctx, a.host.Node))
	mustPlan(t, c1.grantChat(a.host.Node, false))
	if copy.incoming.Load() != 2 || len(c1.mirrorRooms()) != 1 || c1.mirrorRooms()[thread.epoch].via != b.host.Node {
		t.Fatal("alternate path lost history")
	}
	if _, echo := c1.shareableRooms(a.host.Node)[thread.epoch]; echo {
		t.Fatal("reintroduced route to its source")
	}
}
