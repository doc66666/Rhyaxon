package rhyax

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type call struct {
	Input
	ctx    context.Context
	output chan string
}
type probe chan call

func (probe) Name() string { return "probe" }
func (p probe) Generate(ctx context.Context, input Input) (string, error) {
	c := call{input, ctx, make(chan string, 1)}
	select {
	case p <- c:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case answer := <-c.output:
		return answer, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
func (p probe) next(t *testing.T, role string) call {
	t.Helper()
	select {
	case c := <-p:
		if c.Role != role {
			t.Fatalf("expected %s, got %+v", role, c.Input)
		}
		return c
	case <-time.After(12 * time.Second):
		t.Fatalf("timeout waiting for %s", role)
	}
	return call{}
}
func start(t *testing.T, file string) (*Engine, probe) {
	t.Helper()
	p := make(probe, 16)
	e, err := New(file, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	e.mu.Lock()
	e.probeSandbox = func(context.Context) error { return nil }
	e.mu.Unlock()
	return e, p
}
func send(t *testing.T, e *Engine, op, text, target string) string {
	t.Helper()
	id, err := e.Send(Command{Session: "S01", Op: op, Text: text, Target: target})
	if err != nil {
		t.Fatal(err)
	}
	return id
}
func waitFor(t *testing.T, e *Engine, ok func(*Session) bool) *Session {
	t.Helper()
	timer := time.NewTimer(12 * time.Second)
	defer timer.Stop()
	for {
		b, _, ch := e.Snapshot()
		var state State
		if err := json.Unmarshal(b, &state); err != nil {
			t.Fatal(err)
		}
		x := state.Sessions[0]
		if ok(x) {
			return x
		}
		select {
		case <-ch:
		case <-timer.C:
			t.Fatalf("condition failed: %s", b)
		}
	}
}
func snapshot(t *testing.T, e *Engine) *Session {
	return waitFor(t, e, func(*Session) bool { return true })
}

func TestModelHTTP(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test" {
			t.Error("invalid model request")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer ts.Close()
	model, err := NewChatModel(ts.URL+"/v1", "demo", "test")
	if err != nil {
		t.Fatal(err)
	}
	answer, err := model.Generate(context.Background(), Input{Role: "chat", Goal: "hello"})
	if err != nil || answer != "ok" {
		t.Fatal(answer, err)
	}
}

func TestForegroundAndDispatch(t *testing.T) {
	e, p := start(t, "")
	const backgroundSlots = 2
	limit := backgroundSlots
	if _, err := e.Send(Command{Op: "axonLimit", AxonLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	send(t, e, "chat", "后台处理 #blue 提案", "")
	bg := p.next(t, "execute")
	send(t, e, "chat", "后台处理 #green 资料", "")
	p.next(t, "execute")
	send(t, e, "chat", "后台处理 #purple 资料", "")
	send(t, e, "chat", "你好", "")
	q := p.next(t, "chat")
	if !strings.Contains(q.Roster, "blue") {
		t.Fatal("front lacks live state")
	}
	send(t, e, "chat", "第二个问题", "")
	send(t, e, "chat", "未来输入", "")
	q.output <- "自然回复"
	second := p.next(t, "chat")
	if !strings.Contains(second.Context, "自然回复") || strings.Contains(second.Context, "未来输入") {
		t.Fatal(second.Context)
	}
	x := snapshot(t, e)
	if len(x.Axons) != 3 || x.Axons[2].Status != "queued" || bg.ctx.Err() != nil {
		t.Fatal("multiplexing")
	}
	send(t, e, "pause", "", x.Axons[0].ID)
	if next := p.next(t, "execute"); !strings.Contains(next.Goal, "purple") {
		t.Fatal(next.Goal)
	}
	send(t, e, "cancel", "", x.Axons[0].ID)
	if snapshot(t, e).Axons[0].Status != "cancelled" {
		t.Fatal("cancel failed")
	}
}
func TestPlainChatAndWorkspace(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := make(probe, 5)
	e, err := NewWithWorkspace("", p, w)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	send(t, e, "chat", "帮我看一下当前的空间在哪里", "")
	x := snapshot(t, e)
	if len(x.Messages) != 2 || !strings.Contains(x.Messages[1].Text, w.Path()) || len(x.Axons) != 0 {
		t.Fatal(x.Messages)
	}
	if _, err = e.Send(Command{Op: "pair", Session: x.ID}); err == nil {
		t.Fatal("obsolete mode accepted")
	}
	send(t, e, "chat", "你好", "")
	c := p.next(t, "chat")
	if c.Workspace != w.Path() {
		t.Fatal(c.Workspace)
	}
	c.output <- "你好！"
	x = waitFor(t, e, func(x *Session) bool { return len(x.Messages) == 4 })
	if x.Messages[3].Text != "你好！" {
		t.Fatal(x.Messages[3])
	}
}

func TestReuseVersionsAndIsolation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	e, p := start(t, file)
	send(t, e, "chat", "后台处理 #ocean", "")
	a := p.next(t, "execute")
	if _, err := a.Compact("first digest"); err != nil {
		t.Fatal(err)
	}
	a.output <- "finished blue"
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	id := x.Axons[0].ID
	first := x.Axons[0].Revision
	send(t, e, "chat", "后台处理 #desert", "")
	b := p.next(t, "execute")
	if strings.Contains(b.Context, "finished blue") {
		t.Fatal("reused actor leaked its private history")
	}
	b.output <- "finished sand"
	x = waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	if len(x.Axons) != 1 || x.Axons[0].ID != id {
		t.Fatal("actor not reused")
	}
	second := x.Axons[0].Revision
	e.Close()
	e, p = start(t, file)
	send(t, e, "chat", "合并版本 "+first[:10]+" #"+second[:10], "")
	c := p.next(t, "execute")
	if !strings.Contains(c.Context, "finished blue") || !strings.Contains(c.Context, "finished sand") {
		t.Fatal(c.Context)
	}
	c.output <- "delivered"
	waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	if _, err := e.Send(Command{Op: "new"}); err == nil {
		t.Fatal("unexpected new session")
	}
	if _, err := e.SubmitPeer("peer-1", "从版本 "+first[:10]+" 继续"); err == nil {
		t.Fatal("cross-owner commit accepted")
	}
	if _, err := e.SubmitPeer("peer-1", "后台处理 #ocean"); err != nil {
		t.Fatal(err)
	}
	if remote := p.next(t, "execute"); strings.Contains(remote.Context, "finished blue") {
		t.Fatal("peer leak")
	}
}
func TestForegroundFollowupAndHistoricalSelection(t *testing.T) {
	e, p := start(t, "")
	send(t, e, "chat", "后台处理 #lighthouse", "")
	first := p.next(t, "execute")
	if first.Context != "" {
		t.Fatal("duplicated task or implicit context", first.Context)
	}
	first.output <- "old result"
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	version := x.Axons[0].Revision
	send(t, e, "chat", "给我一句标语", "")
	p.next(t, "chat").output <- "every device a peer"
	waitFor(t, e, func(x *Session) bool { return len(x.Messages) == 4 })
	send(t, e, "chat", "把刚才的回答写入 slogan.txt", "")
	next := p.next(t, "execute")
	if next.Quote == nil || next.Quote.Question != "给我一句标语" || next.Quote.Answer != "every device a peer" || strings.Contains(next.Context, "old result") {
		t.Fatal(next.Context, next.Quote)
	}
	next.output <- "saved a file"
	waitFor(t, e, func(x *Session) bool { return len(x.Messages) == 6 })
	send(t, e, "chat", "从版本 "+version[:12]+" 继续刚才的思路", "")
	fork := p.next(t, "execute")
	if !strings.Contains(fork.Context, "old result") || strings.Contains(fork.Context, "saved a file") || strings.Contains(fork.Context, "every device") {
		t.Fatal(fork.Context)
	}
	fork.output <- "new branch"
	waitFor(t, e, func(x *Session) bool { return len(x.Messages) == 8 })
	for i := 0; i < 5; i++ {
		send(t, e, "chat", "hi", "")
		p.next(t, "chat").output <- "hello"
	}
	send(t, e, "chat", "你还记得 #lighthouse 吗", "")
	front := p.next(t, "chat")
	if !strings.Contains(front.Context, "old result") {
		t.Fatal("missing older reply", front.Context)
	}
}

func TestRestartAndResume(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	e, p := start(t, file)
	send(t, e, "chat", "后台处理 #resume", "")
	p.next(t, "execute")
	e.Close()
	e, p = start(t, file)
	x := snapshot(t, e)
	if x.Axons[0].Status != "paused" {
		t.Fatal("unexpected auto replay")
	}
	send(t, e, "resume", "", x.Axons[0].ID)
	p.next(t, "execute").output <- "done"
	waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
}
func TestPasteAndImageFormat(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 24, 24)))
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	e, p := start(t, "")
	if _, err := e.Send(Command{Session: "S01", Op: "chat", Images: []string{url}}); err != nil {
		t.Fatal(err)
	}
	msg := p.next(t, "chat")
	if len(msg.Images) != 1 || msg.Images[0] != url {
		t.Fatal("lost image")
	}
	data, _ := json.Marshal(wireMessage{Role: "user", Content: msg.Goal, Images: msg.Images})
	if !bytes.Contains(data, []byte("image_url")) || !bytes.Contains(data, []byte(url)) {
		t.Fatal("wire mismatch")
	}
	x := snapshot(t, e)
	if _, _, err := e.Image(x.Messages[0].Images[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Send(Command{Session: "S01", Op: "chat", Images: []string{"https://example.invalid"}}); err == nil {
		t.Fatal("remote URL accepted")
	}
	if _, _, err := e.Image("../a"); err == nil {
		t.Fatal("unsafe id accepted")
	}
	if bytes.Contains(mustSnapshot(e), []byte(url)) {
		t.Fatal("base64 persisted in view")
	}
}
func mustSnapshot(e *Engine) []byte { data, _, _ := e.Snapshot(); return data }

func TestStreamingDelegation(t *testing.T) {
	r := strings.NewReader("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"name\":\"dispatch\"}}]}}]}\n\ndata: [DONE]\n")
	result, err := readStream(r, func(s string) { t.Fatal(s) }, nil)
	if err != nil || len(result.Calls) != 1 || result.Calls[0].Function.Name != "dispatch" {
		t.Fatal(result, err)
	}
}
func TestOldHistoryKept(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.json")
	os.WriteFile(file, []byte(`{"next":4,"sessions":[{"id":"S01","title":"/manage 你好","messages":[{"role":"user","text":"/manage 你好"}]}]}`), 0600)
	e, _ := start(t, file)
	if !strings.Contains(string(mustSnapshot(e)), "你好") || strings.Contains(string(mustSnapshot(e)), "/manage") {
		t.Fatal("bad migration")
	}
	if _, err := os.Stat(file + ".v2.bak"); err != nil {
		t.Fatal(err)
	}
}
