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

func TestRootSourceDoesNotSelectOutput(t *testing.T) {
	for _, c := range []struct {
		goal, path string
		root       bool
	}{
		{"读取工作区根目录的 a.csv，输出到 result.csv", "result.csv", false},
		{"从工作区根目录读取文本后生成 result.csv", "result.csv", false},
		{"不要写入工作区根目录 result.csv", "result.csv", false},
		{"不要写到 ./result.csv", "result.csv", false},
		{"在根目录创建 a.csv，另写出 result.csv", "result.csv", false},
		{"写入工作区根目录 result.csv", "result.csv", true},
		{"请在当前目录下保存 result.csv", "result.csv", true},
		{"写到 ./note.txt", "note.txt", true},
		{"写到 docs/result.csv", "docs/result.csv", true},
	} {
		if got := namedOutput(c.goal, c.path); got != c.root {
			t.Errorf("%q: %q root=%v", c.goal, c.path, got)
		}
	}
}

func TestVerbatimWholeReply(t *testing.T) {
	for _, q := range []string{"不要把上一条回答原样写入 a.md", "把上一条回答原样写入 a.md，再加上摘要", "把上一条回答原样写入 a.exe"} {
		if verbatimPath(q) != "" {
			t.Fatal("unexpected shortcut", q)
		}
	}
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := make(probe, 4)
	e, err := NewWithWorkspace("", p, w)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for _, pair := range []struct{ goal, copy string }{
		{"描述蓝色", "请把上一条回答原样保存为 answer.md"},
		{"后台处理，描述红色", "后台处理，把上一条回答原样写入 answer.md，不能增加标题。"},
	} {
		send(t, e, "chat", pair.goal, "")
		role := "chat"
		if strings.Contains(pair.goal, "后台") {
			role = "execute"
		}
		c := p.next(t, role)
		text := strings.Repeat("正文", 2500) + "\\\\" + "\n**" + pair.goal + "**"
		c.output <- text
		x := waitFor(t, e, func(x *Session) bool { return len(x.Messages) >= 2 && x.Messages[len(x.Messages)-1].Text == text })
		n := len(x.Messages)
		send(t, e, "chat", pair.copy, "")
		x = waitFor(t, e, func(x *Session) bool { return len(x.Messages) == n+2 && len(x.Axons) > 0 && !x.Axons[0].active() })
		file := filepath.Join(w.Path(), x.Axons[0].ID, x.Axons[0].Request, "answer.md")
		data, err := os.ReadFile(file)
		if err != nil || string(data) != text {
			t.Fatal("wrong verbatim output", err, len(data), len(text))
		}
		if err = os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAggregateRepairIsSingleAndTextOnly(t *testing.T) {
	for _, c := range []struct {
		note, draft string
		retry       bool
	}{
		{"1. 工单号和总数", "T-730/5/7", true},
		{"1. 工单号和总数", "T-730/12", false},
		{"1. 工单号和总数\n2. 只列各项", "T-730/5/7", false},
		{"1. 各自的总数", "T-730/5/7", false},
		{"1. 只要总数", "12.5", false},
		{"", "5/7", false},
	} {
		if needsAggregate(Input{Role: "execute", Guidance: c.note}, c.draft) != c.retry {
			t.Error(c)
		}
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data struct {
			Messages []wireMessage
			Tools    []any
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
			return
		}
		if len(data.Messages) == 2 {
			if len(data.Tools) == 0 {
				t.Error("first request has no tools")
			}
		} else if len(data.Messages) != 4 || len(data.Tools) > 0 {
			t.Error("repair must not request tools or loop")
		}
		// Even a stubborn model cannot trigger another repair.
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"T-730/5/7"}}]}`)
	}))
	defer ts.Close()
	model, err := NewChatModel(ts.URL, "mock", "")
	if err != nil {
		t.Fatal(err)
	}
	var u Usage
	_, err = model.Generate(context.Background(), Input{Role: "execute", Goal: "读工单", Guidance: "1. 工单号和总数", Usage: &u, Tool: func(context.Context, functionCall) (string, error) { t.Fatal("unexpected tool"); return "", nil }})
	if err != nil || u.Calls != 2 {
		t.Fatal(err, u)
	}
}

func TestCompactionReceiptSurvivesTranscriptReset(t *testing.T) {
	var n int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []wireMessage
			Tools    []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		offer := false
		for _, tool := range req.Tools {
			if tool.Function.Name == "compress_context" {
				offer = true
			}
		}
		if offer {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"compress_context","arguments":"{\"text\":\"saved\"}"}}]}}]}`)
			return
		}
		if len(req.Messages) != 2 || !strings.Contains(req.Messages[0].Content, "已成功执行") || !strings.Contains(req.Messages[1].Content, "saved") {
			t.Error("lost checkpoint or its receipt", req.Messages)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"done"}}]}`)
	}))
	defer ts.Close()
	model, err := NewChatModel(ts.URL, "mock", "")
	if err != nil {
		t.Fatal(err)
	}
	want := "123456789abc"
	input := Input{Role: "execute", Goal: "压缩一次并回复", Snapshots: []string{want},
		Tool:    func(context.Context, functionCall) (string, error) { t.Fatal("unexpected tool call"); return "", nil },
		Compact: func(s string) (string, error) { n++; return s, nil },
	}
	system, _, _ := prompt(input)
	if !strings.Contains(system, want) {
		t.Error("missing loaded snapshot")
	}
	reply, err := model.Generate(context.Background(), input)
	if err != nil || n != 1 || reply != "done" {
		t.Fatal(err, n, reply)
	}
}
