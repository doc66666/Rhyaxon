//go:build mesh

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func chatTestThread(t *testing.T, a, b *station) *chatThread {
	t.Helper()
	epoch, _ := a.chatPeer(b.host.Node, true)
	thread, err := a.chatRoom(b.host.Node, epoch, true)
	mustPlan(t, err)
	return thread
}

func TestChatOfflineAndReplay(t *testing.T) {
	a := coopNode(t, "alice/pc", offline{})
	b := coopNode(t, "bob/pad", offline{})
	pairPlan(t, a, b)
	source := chatTestThread(t, a, b)
	dest := chatTestThread(t, b, a)
	addr, dir := b.link.(*meshLink).Addr(), b.coop.dir
	mustPlan(t, b.link.Close())
	send := func(text string) chatMessage {
		msg := chatMessage{ID: rand.Text(), Text: text}
		mustPlan(t, a.chat.append(source, chatEntry{chatMessage: msg, Mine: true, From: "alice"}))
		return msg
	}
	m := send("first")
	send("second")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	a.flushChat(ctx, source)
	cancel()
	if len(source.queue) != 2 {
		t.Fatal("offline delivery reported as accepted")
	}
	// Start a fresh sender with only the durable state. The receiver must
	// still see exactly one copy if its previous ACK was lost.
	addrA, dirA := a.link.(*meshLink).Addr(), a.coop.dir
	mustPlan(t, a.link.Close())
	a = localStation(a.engine, "alice/pc")
	mustPlan(t, a.connect(dirA, addrA))
	defer a.link.Close()
	mustPlan(t, b.connect(dir, addr))
	source = chatTestThread(t, a, b)
	if _, ok := a.chat.pending.Load(source); !ok {
		t.Fatal("did not restore outbox")
	}
	var ack string
	mustPlan(t, a.host.Call(t.Context(), a.link, b.host.Node, bridge.Share{Task: "directory"}, "directory.chat", m, &ack))
	if ack != m.ID {
		t.Fatal(ack)
	}
	a.flushChat(t.Context(), source)
	page, err := dest.page(false, 0)
	mustPlan(t, err)
	if len(page.Items) != 2 || page.Items[0].Text != "first" || page.Items[1].Text != "second" {
		t.Fatalf("unexpected order: %+v", page)
	}
	page, err = source.page(false, 0)
	mustPlan(t, err)
	if len(source.queue) != 0 || page.Items[0].State != "sent" || page.Items[1].State != "sent" {
		t.Fatal(page)
	}
	m.Text = "collision"
	if err = a.host.Call(t.Context(), a.link, b.host.Node, bridge.Share{Task: "directory"}, "directory.chat", m, &ack); !errors.Is(err, c.ErrConflict) {
		t.Fatal("changed payload", err)
	}
	old := source.epoch
	mustPlan(t, a.link.(*meshLink).RevokePeer(b.host.Node))
	if _, err = a.chatRoom(b.host.Node, old, true); !errors.Is(err, c.ErrDenied) {
		t.Fatal("read after revocation")
	}
}

func TestChatAttachments(t *testing.T) {
	a := coopNode(t, "alice/pc", offline{})
	b := coopNode(t, "bob/pad", offline{})
	z := coopNode(t, "third/pc", offline{})
	pairPlan(t, a, b)
	pairPlan(t, a, z)
	source := chatTestThread(t, a, b)
	dest := chatTestThread(t, b, a)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "巡检记录.csv")
	mustPlan(t, err)
	data := bytes.Repeat([]byte("sample,8,7\n"), 50000)
	_, err = file.Write(data)
	mustPlan(t, err)
	mustPlan(t, form.Close())
	id := rand.Text()
	target := "/api/chat?kind=direct&op=send&peer=" + url.QueryEscape(b.host.Node) + "&epoch=" + source.epoch + "&id=" + id
	req := httptest.NewRequest("POST", target, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Rhyaxon-Chat", "1")
	res := httptest.NewRecorder()
	a.chatAPI(res, req)
	if res.Code != 200 {
		t.Fatal(res.Body.String())
	}
	a.flushChat(t.Context(), source)
	f, err := dest.attachment(id+".0", false)
	mustPlan(t, err)
	if !validChatBlob(dest.blob(f), f) || len(a.host.List("")) != 0 {
		t.Fatal("missing durable copy or published grant")
	}
	for _, from := range []*station{z, b} {
		q := chatChunk{ID: f.ID}
		if from == b {
			q.Offset = 1
		}
		var part []byte
		if err = from.host.Call(t.Context(), from.link, a.host.Node, bridge.Share{Task: "directory"}, "directory.chat.read", q, &part); err == nil {
			t.Fatal("unauthorized or unaligned read")
		}
	}
	// A legacy manifest or a missing cache is repaired via the original read path.
	mustPlan(t, os.Remove(dest.blob(f)))
	mustPlan(t, os.MkdirAll(filepath.Dir(dest.blob(f)), 0700))
	partial := dest.blob(f) + ".part"
	mustPlan(t, os.WriteFile(partial, bytes.Repeat([]byte("x"), bridge.ChunkSize), 0600))
	if _, err = b.fetchChat(t.Context(), dest, f, false); !errors.Is(err, c.ErrConflict) {
		t.Fatal("corrupt resume", err)
	}
	mustPlan(t, os.WriteFile(partial, data[:bridge.ChunkSize+13], 0600))
	path, err := b.fetchChat(t.Context(), dest, f, false)
	mustPlan(t, err)
	got, err := os.ReadFile(path)
	mustPlan(t, err)
	if !bytes.Equal(data, got) {
		t.Fatal("wrong bytes")
	}
	req = httptest.NewRequest("POST", strings.Replace(target, "kind=direct", "kind=nodes", 1), nil)
	req.Header.Set("X-Rhyaxon-Chat", "1")
	res = httptest.NewRecorder()
	a.chatAPI(res, req)
	if res.Code == 200 {
		t.Fatal("node thread writable")
	}
}

func TestChatHistory(t *testing.T) {
	a := coopNode(t, "alice/pc", offline{})
	b := coopNode(t, "alice/pad", offline{})
	pairPlan(t, a, b)
	if val, _ := a.chatPeer(b.host.Node, true); val != "" {
		t.Fatal("same owner direct message allowed")
	}
	epoch, _ := a.chatPeer(b.host.Node, false)
	for i := 0; i < 55; i++ {
		a.noteChat(b.host.Node, true, "task", fmt.Sprint(i), "委托", fmt.Sprint(i))
	}
	a.noteChat(b.host.Node, true, "task", "0", "委托", "0")
	room, err := a.chatRoom(b.host.Node, epoch, false)
	mustPlan(t, err)
	p, err := room.page(true, 0)
	mustPlan(t, err)
	if len(p.Items) != 48 || p.Before != 7 || p.Items[0].Text != "委托 · 7" {
		t.Fatal(p)
	}
	p, err = room.page(true, p.Before)
	mustPlan(t, err)
	if len(p.Items) != 7 || p.Before != 0 {
		t.Fatal(p)
	}
}

func TestChatPlanProjection(t *testing.T) {
	lead := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			return `{"steps":[{"id":"east","node":"lab/primary","check":"核账"}]}`, nil
		}
		return `{"answer":"ok"}`, nil
	}))
	primary := planNode(t, "primary", modelFunc(func(context.Context, rhyax.Input) (string, error) {
		return "东店已结清", nil
	}))
	grantPlan(t, lead, primary, "east")
	p := runPlan(t, lead, primary.host.Node)
	if p.Phase != "completed" {
		t.Fatal(p.Phase)
	}
	for i, n := range []*station{lead, primary} {
		peer := []string{primary.host.Node, lead.host.Node}[i]
		epoch, _ := n.chatPeer(peer, false)
		thread, err := n.chatRoom(peer, epoch, false)
		mustPlan(t, err)
		page, err := thread.page(true, 0)
		mustPlan(t, err)
		if len(page.Items) != 2 {
			t.Fatalf("expected only dispatch and returned result for %s: %+v", peer, page.Items)
		}
		first, last := page.Items[0], page.Items[1]
		if first.Task != p.ID || last.Task != p.ID || first.Mine != (i == 0) || last.Mine == first.Mine || !strings.Contains(last.Text, "东店已结清") {
			t.Fatal(page.Items)
		}
	}
}

func TestChatRetryAndProjection(t *testing.T) {
	var b chatBook
	b.dir = t.TempDir()
	t1, err := b.open("user/peer", coopSum("epoch"))
	mustPlan(t, err)
	m := chatMessage{ID: "1234567890123456789012", Text: `{"action":"complete","text":"请保留这段原文"}`}
	mustPlan(t, b.append(t1, chatEntry{chatMessage: m, Mine: true}))
	t1.Lock()
	err = t1.finishLocked(t1.queue[0], ".failed")
	t1.Unlock()
	mustPlan(t, err)
	mustPlan(t, b.retry(t1, m.ID))
	if b.retry(t1, m.ID) == nil || len(t1.queue) != 1 {
		t.Fatal("duplicate retry")
	}
	p, err := t1.page(false, 0)
	mustPlan(t, err)
	if len(p.Items) != 1 || p.Items[0].State != "out" || p.Items[0].Text != m.Text {
		t.Fatal(p)
	}
	m.Text = "交回结果 · " + m.Text
	mustPlan(t, b.append(t1, chatEntry{chatMessage: m, Task: "task"}))
	p, err = t1.page(true, 0)
	mustPlan(t, err)
	if len(p.Items) != 1 || p.Items[0].Text != "交回结果 · 请保留这段原文" {
		t.Fatal(p)
	}
}
