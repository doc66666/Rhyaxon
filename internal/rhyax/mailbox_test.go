package rhyax

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestSteerNonBlockingAndNoLateDelivery(t *testing.T) {
	e, p := start(t, "")
	send(t, e, "chat", "后台处理 #海潮 报告", "")
	first := p.next(t, "execute")
	a := snapshot(t, e).Axons[0]
	send(t, e, "chat", "你好吗", "")
	front := p.next(t, "chat")
	if len(front.Targets) != 1 || front.Targets[0] != a.Request {
		t.Fatal(front.Targets)
	}
	// This message must not queue behind the busy foreground.
	issue(t, e, Command{Op: "chat", Text: "再加一个图表"})
	next := p.next(t, "execute")
	if !strings.Contains(next.Guidance, "再加一个图表") || first.ctx.Err() == nil || front.ctx.Err() != nil {
		t.Fatal("interruption crossed job boundary")
	}
	first.output <- "late answer"
	front.output <- "我很好"
	issue(t, e, Command{Op: "steer", Request: a.Request, Text: "图表换成折线图"})
	final := p.next(t, "execute")
	if !strings.Contains(final.Guidance, "1. 再加一个图表\n2. 图表换成折线图") {
		t.Fatal(final.Guidance)
	}
	final.output <- "final"
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() && hasText(x, "我很好") })
	if hasText(x, "late answer") || !hasText(x, "final") || len(x.Axons) != 1 || x.Axons[0].Applied != 2 || len(e.pool.Runs(x.ID)) != 1 {
		t.Fatal("lost update or extra work")
	}
	issue(t, e, Command{Op: "chat", Text: "后台处理 #其他"})
	reused := p.next(t, "execute")
	if reused.Guidance != "" || reused.Output != a.ID {
		t.Fatal("reused guidance")
	}
	if _, err := e.Send(Command{Op: "steer", Request: a.Request, Text: "发送给旧任务"}); err == nil {
		t.Fatal("steered a reused actor")
	}
	if _, err := e.Send(Command{Op: "cancel", Target: a.ID, Request: a.Request}); err == nil {
		t.Fatal("cancelled a reused actor")
	}
	if reused.ctx.Err() != nil {
		t.Fatal("unrelated work interrupted")
	}
}
func hasText(x *Session, text string) bool {
	for _, m := range x.Messages {
		if m.Text == text {
			return true
		}
	}
	return false
}
func TestSteeringAmbiguousAndPaused(t *testing.T) {
	e, p := start(t, "")
	send(t, e, "chat", "后台处理 #red", "")
	red := p.next(t, "execute")
	send(t, e, "chat", "后台处理 #blue", "")
	blue := p.next(t, "execute")
	send(t, e, "chat", "补充一行来源", "")
	x := snapshot(t, e)
	a, b := x.Axons[0], x.Axons[1]
	id := cardID(t, e, "route")
	if len(x.Axons) != 2 || red.ctx.Err() != nil || blue.ctx.Err() != nil {
		t.Fatal("premature routing")
	}
	issue(t, e, Command{Op: "route", Request: b.Request, Target: id})
	next := p.next(t, "execute")
	if next.Output != b.ID || !strings.Contains(next.Guidance, "补充一行来源") || red.ctx.Err() != nil {
		t.Fatal(next.Input)
	}
	if _, err := e.Send(Command{Op: "route", Request: a.Request, Target: id}); err == nil {
		t.Fatal("card replay")
	}
	send(t, e, "pause", "", a.ID)
	issue(t, e, Command{Op: "steer", Request: a.Request, Text: "缩短到三行"})
	if snapshot(t, e).Axons[0].Status != "paused" {
		t.Fatal("unexpected resume")
	}
	send(t, e, "resume", "", a.ID)
	resumed := p.next(t, "execute")
	if resumed.Output != a.ID || !strings.Contains(resumed.Guidance, "三行") {
		t.Fatal(resumed.Input)
	}
}

func TestApprovalSupersededBySteering(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := make(probe, 10)
	e, err := NewWithWorkspace("", p, w)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	path := filepath.Join(w.Path(), "data.md")
	if err = os.WriteFile(path, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	send(t, e, "chat", "写入工作区根目录 data.md", "")
	c := p.next(t, "execute")
	finished := make(chan error, 1)
	go func() {
		_, err := c.Tool(c.ctx, functionCall{Name: "write_file", Arguments: `{"path":"data.md","text":"after"}`})
		finished <- err
	}()
	pending := waitFor(t, e, func(x *Session) bool { return x.Axons[0].Approval != nil }).Axons[0]
	issue(t, e, Command{Op: "steer", Request: pending.Request, Text: "不要写文件了，只给预览"})
	if _, err := e.Send(Command{Op: "approve", Target: pending.ID, Confirm: pending.Approval.ID}); err == nil {
		t.Fatal("old ticket still valid")
	}
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("stale write")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("stuck waiting for old approval")
	}
	retry := p.next(t, "execute")
	retry.output <- "预览"
	waitFor(t, e, func(x *Session) bool { return hasText(x, "预览") })
	data, _ := os.ReadFile(path)
	if string(data) != "before" {
		t.Fatal("superseded tool changed file")
	}
}

type checkpointModel struct{ written chan struct{} }

func (checkpointModel) Name() string { return "checkpoint" }
func (m checkpointModel) Generate(ctx context.Context, in Input) (string, error) {
	call := functionCall{Name: "write_file", Arguments: `{"path":"once.txt","text":"saved"}`}
	result, err := in.Tool(ctx, call)
	if err != nil {
		return "", err
	}
	if in.Guidance == "" {
		close(m.written)
		<-ctx.Done()
		return "obsolete result", nil // provider may ignore cancellation
	}
	if !strings.Contains(in.Context, "once.txt") || !strings.Contains(result, "未重复") {
		return "lost progress", nil
	}
	return "updated", nil
}
func TestCompletedEffectPreservedAcrossGuidance(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	m := checkpointModel{make(chan struct{})}
	e, err := NewWithWorkspace("", m, w)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	send(t, e, "chat", "后台处理，写入一次", "")
	select {
	case <-m.written:
	case <-time.After(6 * time.Second):
		t.Fatal("write not completed")
	}
	send(t, e, "chat", "补充说明", "")
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() || x.Axons[0].Approval != nil })
	if !hasText(x, "updated") || hasText(x, "obsolete result") || x.Axons[0].Actions != 1 {
		t.Fatal(x.Axons[0])
	}
}
func TestStreamedRouteUsesOnlyOriginalMessage(t *testing.T) {
	var data strings.Builder
	for _, chunk := range []functionCall{{Name: "steer_task", Arguments: `{"req`}, {Arguments: `uest":"M02"}`}} {
		line, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []toolCall{{Function: chunk}}}}}})
		data.WriteString("data: " + string(line) + "\n\n")
	}
	data.WriteString("data: [DONE]\n\n")
	msg, err := readStream(strings.NewReader(data.String()), func(string) {}, nil)
	if err != nil || len(msg.Calls) != 1 || msg.Calls[0].Function.Arguments != `{"request":"M02"}` {
		t.Fatal(msg, err)
	}
}
func TestQueuedCorrectionsPersistAndCoalesce(t *testing.T) {
	file := filepath.Join(t.TempDir(), "mail.json")
	e, p := start(t, file)
	limit := 2
	issue(t, e, Command{Op: "axonLimit", AxonLimit: &limit})
	for _, tag := range []string{"one", "two"} {
		send(t, e, "chat", "后台处理 #"+tag, "")
		p.next(t, "execute")
	}
	send(t, e, "chat", "后台处理 #three", "")
	a := snapshot(t, e).Axons[2]
	if a.Status != "queued" {
		t.Fatal(a.Status)
	}
	for _, line := range []string{"只写中文", "最多三段"} {
		issue(t, e, Command{Op: "steer", Request: a.Request, Text: line})
	}
	if len(p) > 0 {
		t.Fatal("queued work bypassed capacity")
	}
	e.Close()
	e, p = start(t, file)
	b := snapshot(t, e).Axons[2]
	if b.Status != "paused" || len(b.Inbox) != 2 || b.Applied != 0 {
		t.Fatal(b)
	}
	issue(t, e, Command{Op: "resume", Target: b.ID, Request: b.Request})
	resumed := p.next(t, "execute")
	if resumed.Guidance != "1. 只写中文\n2. 最多三段\n" {
		t.Fatal(resumed.Guidance)
	}
	resumed.output <- "好"
	waitFor(t, e, func(x *Session) bool { return !x.Axons[2].active() })
}
func TestProgressQuestionDoesNotReplaceTask(t *testing.T) {
	e, p := start(t, "")
	send(t, e, "chat", "后台处理 #blue", "")
	job := p.next(t, "execute")
	send(t, e, "chat", "这个任务进度怎么样", "")
	if job.ctx.Err() != nil || len(snapshot(t, e).Axons[0].Inbox) != 0 {
		t.Fatal("question changed work")
	}
	send(t, e, "chat", "+ 再多写一段", "")
	if c := p.next(t, "execute"); !strings.Contains(c.Guidance, "再多写一段") {
		t.Fatal(c.Guidance)
	}
}
