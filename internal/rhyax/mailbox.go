package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

var errTaskGone = errors.New("这项工作已结束或正在保存结果，请重新选择任务")

type steerRequest struct{ Request string }

func (*steerRequest) Error() string { return "steer_task" }

// The foreground addresses a specific invocation, not a reusable executor.
// All entry points end up in deliver with the original, immutable user turn.
func (e *Engine) targets(x *Session) []string {
	var ids []string
	for _, a := range x.Axons {
		if a.active() && !a.Local && a.Relay == "" {
			ids = append(ids, a.Request)
		}
	}
	for _, t := range e.state.Timers {
		if t.Relay != nil {
			ids = append(ids, t.ID)
		}
	}
	return ids
}
func (x *Session) invocation(id string) *Axon {
	for _, a := range x.Axons {
		if a.Request == id && id != "" && a.active() {
			return a
		}
	}
	return nil
}
func (x *Session) messageByID(id string) *Message {
	for i := len(x.Messages) - 1; i >= 0; i-- {
		if x.Messages[i].ID == id {
			return x.Messages[i]
		}
	}
	return nil
}
func correction(q string) bool {
	q = strings.TrimLeft(q, "，、。 ")
	if strings.HasPrefix(q, "+ ") || strings.HasPrefix(q, "＋ ") {
		return true
	}
	if strings.HasSuffix(q, "?") || strings.HasSuffix(q, "？") || anyText(q, "进度", "做完了吗", "还要多久", "状态怎么样", "在做什么", "为什么", "什么意思") {
		return false
	}
	if anyText(q, "正在写的", "正在做的", "刚才那份", "刚才说的", "正在生成的", "正在整理的") && anyText(q, "改", "加", "换", "删", "保留", "不用", "不要", "去掉") {
		return true
	}
	for _, prefix := range []string{"补充", "追加", "再加", "再补", "再改", "还要加", "再帮我加", "再带上", "顺便加", "顺便把", "别忘了", "纠正一下", "更正", "改成", "改为", "换成", "先别", "先不要", "刚才的任务", "正在做的任务", "这个任务", "当前任务", "把刚才的", "把刚才那个", "刚才说错了", "等一下，", "不对，", "另外还要", "记得加", "同时加", "还需要加"} {
		if strings.HasPrefix(q, prefix) || strings.HasPrefix(q, "请"+prefix) {
			return true
		}
	}
	return false
}

func (e *Engine) forward(x *Session, m *Message, id string) error {
	if id != "" && !slices.Contains(m.Candidates, id) {
		return errors.New("无法确定要补充的任务，请在任务栏选择")
	}
	if len(m.Candidates) == 1 {
		return e.deliver(x, m.Candidates[0], m)
	}
	// Multiple tasks can remain active between asking and answering. Only
	// explicit selection may disambiguate them, even if one finishes first.
	if id != "" && (x.invocation(id) != nil || e.project(id) != nil) {
		return e.deliver(x, id, m)
	}
	if len(m.Candidates) == 0 {
		return errTaskGone
	}
	m.Pending = false
	e.notice("这条补充交给哪项工作？", &Card{Kind: "route", Source: m.ID, Targets: slices.Clone(m.Candidates)})
	return nil
}
func (e *Engine) resolve(x *Session, c Command) error {
	notice := x.messageByID(c.Target)
	if notice == nil || notice.Card == nil || notice.Card.Kind != "route" {
		return errors.New("这条补充已处理")
	}
	card := notice.Card
	src := x.messageByID(card.Source)
	if src == nil || src.Role != "user" {
		return errTaskGone
	}
	switch c.Request {
	case "dismiss":
	case "new":
		if err := e.dispatch(x, src, src.Text); err != nil {
			return err
		}
	default:
		if !slices.Contains(card.Targets, c.Request) {
			return errTaskGone
		}
		if err := e.deliver(x, c.Request, src); err != nil {
			return err
		}
	}
	notice.Card = nil
	notice.Archived = true
	return nil
}

func (e *Engine) deliver(x *Session, request string, m *Message) error {
	a := x.invocation(request)
	if a != nil && a.Relay != "" {
		request = a.Relay
	}
	t := e.project(request)
	if t != nil {
		a = x.workingFor(request)
		if a == nil {
			a = &Axon{Relay: request, Inbox: slices.Clone(t.Relay.Inbox)}
		}
	}
	if x != e.owner() || a == nil || a.Local || m.Role != "user" || m.UpdateFor != "" {
		return errTaskGone
	}
	// During the final Git write a single invocation can no longer take input.
	// A relay still has a mandatory review ahead of it. Save the correction in
	// its inbox for that review without restarting the completed tool sequence.
	if j := e.running[a.ID]; j != nil && j.epoch == a.Epoch && (j.declined || j.finishing && t == nil) {
		return errTaskGone
	}
	if len(a.Inbox) >= 24 {
		return errors.New("本次任务已收到 24 条补充，请等待当前工作完成")
	}
	notes, imgs, err := x.instructions(a)
	if err != nil {
		return err
	}
	if utf8.RuneCountInString(notes)+utf8.RuneCountInString(m.Text) > 12000 {
		return errors.New("累计补充较长，请精简本次内容")
	}
	if len(m.Images) > 0 {
		ids := append(imgs, m.Images...)
		if len(ids) > 4 {
			return errors.New("同一任务最多使用四张图片")
		}
		var total int64
		for _, id := range ids {
			file, err := os.Stat(filepath.Join(e.media, id))
			if err != nil {
				return errors.New("无法读取任务图片")
			}
			total += file.Size()
		}
		if total > 8<<20 {
			return errors.New("同一任务的图片合计不能超过 8 MiB")
		}
	}
	m.UpdateFor = request
	m.Pending = false
	m.Candidates = nil
	a.Inbox = append(a.Inbox, m.ID)
	if t != nil {
		r := t.Relay
		r.Inbox = slices.Clone(a.Inbox)
		for _, helper := range x.helpers(t) {
			helper.Inbox = slices.Clone(r.Inbox)
		}
		if a.ID != "" && r.Team != nil && r.Team.Pending != nil {
			r.Epoch++
		}
		if a.ID == "" && r.Phase != "draining" {
			r.Epoch++
			r.Step = ""
			if r.Phase != "waiting" && r.Phase != "verify" {
				r.Phase = "review"
			}
			if a := r.Acceptance; a != nil && a.Auto && a.Plan != nil && r.Round > 0 && r.Phase == "review" {
				r.Phase = "verify"
			}
		}
	}
	a.LastActive = time.Now().UnixMilli()
	if a.Status == "approval" {
		// Discard the outdated ticket. Let the scheduler reacquire a worker
		// slot before resuming the task, exactly like regular approval.
		a.Approval = nil
		a.Status = "accepted"
	}
	return nil
}
func (x *Session) instructions(a *Axon) (string, []string, error) {
	var b strings.Builder
	imgs := slices.Clone(a.Images)
	for i, id := range a.Inbox {
		m := x.messageByID(id)
		if m == nil || m.Role != "user" || m.UpdateFor == "" || m.UpdateFor != a.Request && (a.Relay == "" || m.UpdateFor != a.Relay) {
			return "", nil, errors.New("任务的补充记录不完整，已停止执行")
		}
		fmt.Fprintf(&b, "%d. %s\n", i+1, m.Text)
		imgs = append(imgs, m.Images...)
	}
	return b.String(), imgs, nil
}

func (e *Engine) workSession(j *job) *Session {
	if j.plan != nil {
		return &j.plan.session
	}
	return e.state.session(j.session)
}

// Only cancel the model attempt. A tool already executing uses the parent
// job context, records its effects, and then returns to this loop.
func (e *Engine) attempt(j *job) (context.Context, string, []string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for {
		t := e.project(j.input.TaskID)
		if t == nil || t.Relay.Team == nil {
			break
		}
		g := t.Relay.Team
		if t.Relay.Paused || e.stopped || j.ctx.Err() != nil {
			return nil, "", nil, context.Canceled
		}
		if g.Pending == nil && !j.parked {
			j.teamVersion = g.Version
			j.teamContext = g.context()
			j.decisions = slices.Clone(g.Decisions)
			break
		}
		if !j.parked {
			j.parked = true
			if err := e.schedule(); err != nil {
				j.parked = false
				return nil, "", nil, err
			}
		}
		// Wait for both the ruling and a fresh worker slot.
		ch := e.changed
		e.mu.Unlock()
		select {
		case <-j.ctx.Done():
		case <-ch:
		}
		e.mu.Lock()
	}
	x := e.workSession(j)
	a := x.axon(j.key)
	if a == nil || a.Epoch != j.epoch || e.stopped || j.ctx.Err() != nil {
		return nil, "", nil, context.Canceled
	}
	notes, imgs, err := x.instructions(a)
	if err != nil {
		return nil, "", nil, err
	}
	j.seen = len(a.Inbox)
	j.guides = slices.Clone(a.Guides)
	delivered := false
	if t := e.project(a.Relay); t != nil && t.Relay.Team != nil {
		delivered = t.Relay.Team.ack(a)
	}
	if a.Applied != j.seen || delivered {
		a.Applied = j.seen
		if err := e.commit(); err != nil {
			e.rollback()
			return nil, "", nil, err
		}
	}
	ctx, cancel := context.WithCancel(j.ctx)
	j.interrupt = cancel
	return ctx, notes, imgs, nil
}
func (e *Engine) executeTurn(j *job, in Input) (string, error) {
	in.continuation = &j.chatLog
	history := in.Context
	recorded := 0
	guided := 0
	for {
		ctx, notes, images, err := e.attempt(j)
		if err != nil {
			return "", err
		}
		j.instructions = notes
		in.Guidance = notes
		in.Coordination = j.teamContext
		for guided < len(j.guides) {
			if err := j.turn.Record("主负责人补充 · " + j.guides[guided]); err != nil {
				return "", err
			}
			guided++
		}
		if len(j.guides) > 0 {
			in.Coordination += "\n主负责人对你的补充（按接收顺序）：\n" + strings.Join(j.guides, "\n")
		}
		for recorded < len(j.decisions) {
			d := j.decisions[recorded]
			if err := j.turn.Record("任务内部裁决 " + d.ID + " · " + d.Ruling); err != nil {
				return "", err
			}
			recorded++
		}
		if !j.delivery {
			in.Context = j.turn.History() + history
		}
		j.suggestion = ""
		if !slices.Equal(j.images, images) {
			// The attachment list normally grows by a suffix. Reuse the same
			// encoded prefix already in the active transcript.
			n := 0
			for n < len(images) && n < len(j.images) && n < len(in.Images) && images[n] == j.images[n] {
				n++
			}
			var added []string
			added, err = e.imageURLs(images[n:])
			if err == nil {
				in.Images = append(slices.Clone(in.Images[:n]), added...)
				j.images = images
			}
		}
		var result string
		if path := verbatimPath(in.Goal); err == nil && path != "" && in.Quote != nil &&
			in.Quote.original != "" && notes == "" && len(images) == 0 && in.Tool != nil {
			// Reuse the normal write gate and output routing. Never ask the
			// provider to retype the source, even when it exceeds the quote cap.
			data, _ := json.Marshal(workspace.Args{Path: path, Text: in.Quote.original})
			result, err = in.Tool(ctx, functionCall{Name: "write_file", Arguments: string(data)})
		} else if err == nil {
			result, err = e.currentModel().Generate(ctx, in)
		}
		e.mu.Lock()
		j.interrupt()
		j.interrupt = nil
		a := e.workSession(j).axon(j.key)
		retry := a != nil && a.Epoch == j.epoch && e.superseded(j, a) && j.ctx.Err() == nil
		j.finishing = !retry
		e.mu.Unlock()
		if retry {
			// Immediately invalidate the old inference, but combine a short
			// burst of edits into one replacement request. No scheduler lock.
			select {
			case <-j.ctx.Done():
				return "", j.ctx.Err()
			case <-time.After(90 * time.Millisecond):
			}
			continue
		}
		if notes != "" {
			j.turn.IndexUpdate(workspace.Redact(notes))
		}
		for rest := []rune(workspace.Redact(notes)); len(rest) > 0; {
			n := min(len(rest), 1100)
			if saveErr := j.turn.Record("执行中用户补充 · " + string(rest[:n])); saveErr != nil {
				return "", saveErr
			}
			rest = rest[n:]
		}
		return result, err
	}
}
