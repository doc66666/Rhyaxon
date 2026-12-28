package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func patrolEngine(t *testing.T, m Model) (*Engine, string) {
	t.Helper()
	dir := t.TempDir()
	w, err := workspace.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	e, err := NewWithWorkspace("", m, w)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e, dir
}

func patrolModel(t *testing.T, h http.HandlerFunc) *ChatModel {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	m, err := NewChatModel(s.URL, "local", "")
	if err != nil {
		t.Fatal(err)
	}
	m.retryWait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return m
}
func patrolReply(w http.ResponseWriter, msg wireMessage) {
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}, "usage": map[string]int{"total_tokens": 200, "prompt_cache_hit_tokens": 144, "prompt_cache_miss_tokens": 16}})
}
func patrolWrite() wireMessage {
	return wireMessage{Role: "assistant", Calls: []toolCall{{ID: "one", Type: "function", Function: functionCall{Name: "write_file", Arguments: `{"path":"once.txt","text":"saved"}`}}}}
}

func TestPatrolLongTaskSteering(t *testing.T) {
	p := make(probe, 8)
	e, dir := patrolEngine(t, p)
	issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{}})
	c := p.next(t, "execute")
	id := snapshot(t, e).Axons[0].Request
	for i := 1; i <= 100; i++ {
		if i == 40 {
			issue(t, e, Command{Op: "steer", Request: id, Text: "保留 CSV"})
			c = p.next(t, "execute")
			if !strings.Contains(c.Guidance, "CSV") {
				t.Fatal("lost steer")
			}
		}
		if i == 49 {
			send(t, e, "chat", "你好", "")
			front := p.next(t, "chat")
			front.output <- "可以继续聊天"
			waitFor(t, e, func(x *Session) bool { return hasText(x, "可以继续聊天") && x.Axons[0].active() })
		}
		name := fmt.Sprintf("item-%03d.txt", i)
		_, err := c.Tool(c.ctx, functionCall{Name: "write_file", Arguments: fmt.Sprintf(`{"path":%q,"text":"x"}`, name)})
		if err != nil {
			t.Fatalf("operation %d: %v", i, err)
		}
		if c.Usage.Patrols != i/48 || c.Usage.Interventions != 0 {
			t.Fatal(i, *c.Usage)
		}
	}
	c.output <- "已经写入"
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	a := x.Axons[0]
	if a.Status != "completed" || a.Actions != 100 || x.Usage.Patrols != 2 || a.Applied != 1 {
		t.Fatal(*a, x.Usage)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, a.ID, id, "item-100.txt")); err != nil || string(raw) != "x" {
		t.Fatal(err)
	}
}

func TestPatrolIntervention(t *testing.T) {
	var u Usage
	in := Input{Role: "execute", Usage: &u}
	in.monitorOperations()
	for i := 0; i < 48; i++ {
		in.patrol.observe(functionCall{Name: "read_file", Arguments: fmt.Sprint(i)}, "result", nil)
	}
	if u.Patrols != 1 || u.Interventions != 0 || in.patrol.paused {
		t.Fatal("distinct read-only work was stopped")
	}
	for i := 0; i < 48; i++ {
		in.patrol.observe(functionCall{Name: "run_command", Arguments: fmt.Sprint(i)}, "exit 1\n", nil)
	}
	if !in.patrol.guide || in.patrol.paused || u.Interventions != 1 {
		t.Fatal("missing warning")
	}
	for i := 0; i < 48; i++ {
		in.patrol.observe(functionCall{Name: "run_command", Arguments: fmt.Sprint(i)}, "exit 0\n", nil)
	}
	if in.patrol.warned || in.patrol.paused || u.Patrols != 3 {
		t.Fatal("did not recover")
	}
	for i := 0; i < 96; i++ {
		in.patrol.observe(functionCall{Name: "read_file", Arguments: fmt.Sprint(i)}, "", errors.New("persistent failure"))
	}
	if !in.patrol.paused || u.Patrols != 5 || u.Interventions != 3 {
		t.Fatal("persistent failure escaped intervention")
	}
}

func TestModelReconnectContinuesOnlyPendingRequest(t *testing.T) {
	var n atomic.Int32
	var previous string
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch n.Add(1) {
		case 1:
			patrolReply(w, patrolWrite())
		case 2:
			previous = string(body)
			http.Error(w, "temporary", 503)
		case 3, 4:
			if string(body) != previous || !strings.Contains(previous, "once.txt") || !strings.Contains(previous, "tool_call_id") {
				t.Error("retry lost checkpoint")
			}
			if n.Load() == 3 {
				fmt.Fprint(w, `{"choices":[{"message":{"tool_calls":[`)
				return
			}
			patrolReply(w, wireMessage{Role: "assistant", Content: "写完了"})
		default:
			t.Error("extra generation")
		}
	})
	e, _ := patrolEngine(t, m)
	issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{}})
	x := waitFor(t, e, func(x *Session) bool { return x.Axons[0].Status != "running" && x.Axons[0].Status != "queued" })
	if x.Axons[0].Status != "completed" || x.Axons[0].Actions != 1 || n.Load() != 4 || x.Usage.Retries != 2 || x.Usage.Calls != 4 || x.Usage.Reported != 2 || x.Usage.Tokens != 400 {
		t.Fatal(x.Axons[0], x.Usage)
	}
}

func TestModelOfflinePauseAndResume(t *testing.T) {
	var n atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		switch n.Add(1) {
		case 1:
			patrolReply(w, patrolWrite())
		case 2, 3, 4, 5, 6:
			http.Error(w, "offline", 502)
		case 7:
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "once.txt") || !strings.Contains(string(body), "不要重放") {
				t.Error("missing saved effects")
			}
			patrolReply(w, wireMessage{Role: "assistant", Content: "继续完成"})
		default:
			t.Error("extra request")
		}
	})
	e, _ := patrolEngine(t, m)
	issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{}})
	x := waitFor(t, e, func(x *Session) bool { return x.Axons[0].Status == "paused" || !x.Axons[0].active() })
	a := x.Axons[0]
	if a.Status != "paused" || a.Revision == "" || a.Actions != 1 || x.Usage.Retries != 4 || n.Load() != 6 {
		t.Fatal(*a, x.Usage)
	}
	issue(t, e, Command{Op: "resume", Target: a.ID, Request: a.Request})
	x = waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	if x.Axons[0].Actions != 1 || !hasText(x, "继续完成") || x.Axons[0].Error != "" {
		t.Fatal(x.Axons[0])
	}
}

func TestModelSteerDuringBackoff(t *testing.T) {
	waiting := make(chan struct{})
	var n atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "彩虹") {
			patrolReply(w, wireMessage{Role: "assistant", Content: "折射"})
			return
		}
		switch n.Add(1) {
		case 1:
			patrolReply(w, patrolWrite())
		case 2:
			http.Error(w, "offline", 504)
		case 3:
			if !strings.Contains(string(body), "新的要求") || !strings.Contains(string(body), "once.txt") {
				t.Error("stale request")
			}
			patrolReply(w, wireMessage{Role: "assistant", Content: "已采纳"})
		default:
			t.Error("retried stale input")
		}
	})
	m.retryWait = func(ctx context.Context, _ time.Duration) error { close(waiting); <-ctx.Done(); return ctx.Err() }
	e, _ := patrolEngine(t, m)
	issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{}})
	select {
	case <-waiting:
	case <-time.After(8 * time.Second):
		t.Fatal("no backoff")
	}
	send(t, e, "chat", "什么是彩虹？", "")
	x := waitFor(t, e, func(x *Session) bool { return hasText(x, "折射") })
	issue(t, e, Command{Op: "steer", Request: x.Axons[0].Request, Text: "新的要求"})
	x = waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	if x.Axons[0].Actions != 1 || !hasText(x, "已采纳") || n.Load() != 3 {
		t.Fatal(x.Axons[0])
	}
}

func TestIncompleteReplyIsResumable(t *testing.T) {
	for _, answer := range []string{"「未完成」还缺退票", "受本任务工具调用次数上限限制，尚未完成", "当前进度核对：本轮工具预算已耗尽"} {
		e, p := start(t, "")
		issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{}})
		p.next(t, "execute").output <- answer
		x := waitFor(t, e, func(x *Session) bool { return x.Axons[0].Status == "paused" || !x.Axons[0].active() })
		if x.Axons[0].Status != "paused" || x.Axons[0].Revision == "" {
			t.Fatal(x.Axons[0])
		}
	}
	if declaresIncomplete("已完成，附录里列出了未完成示例。") {
		t.Fatal("false positive")
	}
}
