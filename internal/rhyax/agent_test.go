package rhyax

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestQuotedImageExchangeOnWire(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []wireMessage }
		err := json.NewDecoder(r.Body).Decode(&req)
		m := req.Messages
		if err != nil || len(m) != 4 || m[0].Role != "system" || strings.Contains(m[0].Content, "726") || m[1].Role != "user" || !strings.Contains(m[1].Content, "图片里") || m[2].Role != "assistant" || m[2].Content != "726" || m[3].Content != "复述刚才的数字" {
			t.Error("wrong quoted exchange", err, m)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"726"}}]}`)
	}))
	defer ts.Close()
	model, err := NewChatModel(ts.URL, "mock", "")
	if err != nil {
		t.Fatal(err)
	}
	x := Session{Messages: []*Message{
		{ID: "1", Role: "user", Text: "图片里是什么数字", Images: []string{"id.png"}},
		{ID: "2", Role: "assistant", Text: "726", ReplyTo: "1"},
		{ID: "3", Role: "assistant", Text: "unrelated"},
	}}
	ref := x.reference(&Message{ID: "4", Text: "刚才回答图片问题时说了什么"})
	if ref == nil || ref.ID != "2" {
		t.Fatal(ref)
	}
	answer, err := model.Generate(context.Background(), Input{Role: "execute", Quote: x.exchange(ref.ID), Goal: "复述刚才的数字"})
	if err != nil || answer != "726" {
		t.Fatal(answer, err)
	}
}

func TestDeepSeekWireAndLocalTool(t *testing.T) {
	var n int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data struct {
			Model    string
			Messages []wireMessage
			Tools    []any
			Thinking struct{ Type string }
			Effort   string `json:"reasoning_effort"`
			Stream   bool
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
			return
		}
		if data.Stream {
			if data.Thinking.Type != "disabled" || data.Model != "deepseek-flash" || data.Effort != "" || len(data.Tools) != 5 || strings.Contains(fmt.Sprint(data.Tools), "deepseek_web_search") || !strings.Contains(fmt.Sprint(data.Tools), lookupName) || !strings.Contains(fmt.Sprint(data.Tools), "inspect_runtime") || !strings.Contains(fmt.Sprint(data.Tools), "dispatch") {
				t.Error("bad front routing")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"reasoning_content":"do-not-forward"}}]}

data: {"choices":[{"delta":{"content":"潮"}}]}

data: {"choices":[{"delta":{"content":"生"}}],"usage":{"total_tokens":18}}

data: [DONE]

`)
			return
		}
		n++
		if data.Model != "deepseek-v4-pro" || data.Thinking.Type != "enabled" || data.Effort != "high" || len(data.Tools) < 7 {
			t.Error("bad background routing")
		}
		if n == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","reasoning_content":"ephemeral-marker","tool_calls":[{"id":"f1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"summary.md\",\"text\":\"local draft\"}"}}]}}],"usage":{"total_tokens":56}}`)
			return
		}
		if len(data.Messages) != 4 || data.Messages[2].Reasoning != "ephemeral-marker" || data.Messages[3].ToolID != "f1" || !strings.Contains(data.Messages[3].Content, "summary.md") {
			t.Error("missing tool transcript")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"完成"}}],"usage":{"total_tokens":62}}`)
	}))
	defer ts.Close()
	model, err := NewChatModel(ts.URL, "deepseek-flash", "test-provider-credential")
	if err != nil {
		t.Fatal(err)
	}
	model.deep = true
	if err = model.Configure("deepseek-v4-pro", "high", false); err != nil {
		t.Fatal(err)
	}
	var chunks []string
	usage := Usage{}
	reply, err := model.Generate(context.Background(), Input{Role: "chat", Goal: "hello", Usage: &usage, Stream: func(text string) { chunks = append(chunks, text) }})
	if err != nil || reply != "潮生" || len(chunks) != 2 || chunks[0] != "潮" || usage.Tokens != 18 {
		t.Fatal(err, reply, chunks, usage)
	}
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	e, err := NewWithWorkspace("", model, w)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	send(t, e, "chat", "请写入一份摘要", "")
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	if x.Usage.Calls != 2 || x.Usage.Tokens != 118 || x.Axons[0].Result != "完成" {
		t.Fatal(x.Usage, x.Axons[0])
	}
	b, _ := os.ReadFile(filepath.Join(w.Path(), x.Axons[0].ID, x.Axons[0].Request, "summary.md"))
	if string(b) != "local draft" {
		t.Fatal("missing write")
	}
	view, _, _ := e.Snapshot()
	for _, s := range []string{"ephemeral-marker", "test-provider-credential", "local draft"} {
		if strings.Contains(string(view), s) {
			t.Fatal("private data escaped")
		}
	}
}

type writeProbe struct{}

func (writeProbe) Name() string { return "test" }
func (writeProbe) Generate(ctx context.Context, in Input) (string, error) {
	if in.Role == "chat" {
		return "ready", nil
	}
	args, _ := json.Marshal(workspace.Args{Path: strings.TrimPrefix(in.Goal, "写入工作区根目录 "), Text: "new"})
	return in.Tool(ctx, functionCall{Name: "write_file", Arguments: string(args)})
}

func TestApprovalReleasesCapacityAndBindsAttempt(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, path := range []string{"a.md", "b.md"} {
		if err := os.WriteFile(filepath.Join(w.Path(), path), []byte("old"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	e, err := NewWithWorkspace("", writeProbe{}, w)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for _, path := range []string{"a.md", "b.md", "c.md"} {
		send(t, e, "chat", "写入工作区根目录 "+path, "")
	}
	send(t, e, "chat", "chat", "")
	x := waitFor(t, e, func(x *Session) bool {
		return x.Axons[0].Approval != nil && x.Axons[1].Approval != nil && x.Axons[2].Status == "completed" && x.Messages[len(x.Messages)-2].Pending == false && hasAnswer(x)
	})
	a, b := x.Axons[0], x.Axons[1]
	decide := func(op, id, attempt string) error {
		_, err := e.Send(Command{Op: op, Target: id, Confirm: attempt, Session: "S01"})
		return err
	}
	if decide("approve", a.ID, b.Approval.ID) == nil {
		t.Fatal("wrong token allowed")
	}
	if err := decide("approve", a.ID, a.Approval.ID); err != nil {
		t.Fatal(err)
	}
	if decide("approve", a.ID, a.Approval.ID) == nil {
		t.Fatal("replay allowed")
	}
	if err := decide("reject", b.ID, b.Approval.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() && !x.Axons[1].active() })
	for k, want := range map[string]string{"a.md": "new", "b.md": "old", "c.md": "new"} {
		data, err := os.ReadFile(filepath.Join(w.Path(), k))
		if err != nil || string(data) != want {
			t.Fatal(k, string(data), err)
		}
	}
	send(t, e, "chat", "写入工作区根目录 b.md", "")
	pending := waitFor(t, e, func(x *Session) bool { return x.Axons[0].Approval != nil }).Axons[0]
	send(t, e, "cancel", "", pending.ID)
	if decide("approve", pending.ID, pending.Approval.ID) == nil {
		t.Fatal("late approval after cancel")
	}
}
func hasAnswer(x *Session) bool {
	for _, m := range x.Messages {
		if m.Text == "ready" {
			return true
		}
	}
	return false
}
