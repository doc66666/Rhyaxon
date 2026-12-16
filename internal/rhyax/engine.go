package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type Model interface {
	Name() string
	Generate(context.Context, Input) (string, error)
}

type Input struct {
	Targets                                []string
	Snapshots                              []string
	Guidance                               string
	Preference, Output                     string
	Quote                                  *Exchange
	Usage                                  *Usage
	Role, Goal, Context, Roster, Workspace string
	Images                                 []string
	Compact                                func(string) (string, error)
	Stream                                 func(string)
	Tool                                   func(context.Context, functionCall) (string, error)
}

type job struct {
	previewAt             time.Time
	interrupt             context.CancelFunc
	seen                  int
	finishing             bool
	instructions          string
	effects               map[string]effect
	suggestion            string
	outputs               map[string]string
	timer                 bool
	session, key, message string
	epoch                 int
	input                 Input
	ctx                   context.Context
	cancel                context.CancelFunc
	parents, tags, images []string
	turn                  *pool.Turn
	gate                  chan bool
	accepted              bool
}

// The manager and workers share a single commit point, never a model lock.
// Only a bounded number of actual inference calls exist, regardless of how many
// sessions, pending messages and suspended actors the manager is tracking.
type Engine struct {
	owned           bool
	days, recallDay string
	recalled        []*Message
	quit            chan struct{}
	subnet          chan SubnetNotice
	checked         uint64
	retryAt         int64
	mu              sync.Mutex
	state           State
	view            []byte
	console         []byte
	changed         chan struct{}
	path            string
	model           Model
	running         map[string]*job
	stopped         bool
	wg              sync.WaitGroup
	space           *workspace.Workspace
	preview         Preview
	stream          chan struct{}
	pool            *pool.Store
	media, temp     string
}

func New(path string, model Model) (*Engine, error) {
	return NewWithWorkspace(path, model, nil)
}

func NewWithWorkspace(path string, model Model, w *workspace.Workspace) (*Engine, error) {
	return NewAt(path, model, w, false)
}

func NewAt(path string, model Model, w *workspace.Workspace, explicit bool) (*Engine, error) {
	if model == nil {
		return nil, errors.New("missing model")
	}
	s, err := load(path)
	if err != nil {
		return nil, err
	}
	base := path
	temp := ""
	if path == "" {
		temp, err = os.MkdirTemp("", "rhyax-runtime-")
		if err != nil {
			return nil, err
		}
		base = temp + "/state"
	}
	p, err := pool.Open(base + ".pool.git")
	if err != nil {
		return nil, err
	}
	p.Join(s.Sessions[0].ID, s.Legacy)
	owned := false
	if explicit && w != nil {
		s.Root = w.Path()
	}
	if s.Root != "" && !explicit {
		w, err = workspace.Open(s.Root)
		if err != nil {
			return nil, fmt.Errorf("工作目录不可用，请通过 -Workspace 重新指定: %w", err)
		}
		owned = true
	}
	s.Model = model.Name()
	s.Provider = "OpenAI 兼容"
	s.WorkerModel = s.Model
	s.Effort = ""
	s.Workspace = ""
	if w != nil {
		s.Workspace = w.Path()
	}
	if m, ok := model.(*ChatModel); ok {
		s.WorkerModel = m.worker
		if m.deep {
			s.Provider = "DeepSeek"
			s.Effort = m.effort
		}
		if m.bundled {
			s.Provider = "本地模型"
		}
	}
	e := &Engine{pool: p, media: base + ".media", temp: temp, state: s, path: path, model: model, running: make(map[string]*job), changed: make(chan struct{}), space: w, stream: make(chan struct{})}
	e.days = base + ".days"
	e.owned = owned
	e.quit = make(chan struct{})
	e.subnet = make(chan SubnetNotice, 32)
	if err = e.commit(); err != nil {
		e.Close()
		return nil, err
	}
	if err = e.tick(time.Now()); err != nil {
		e.Close()
		return nil, err
	}
	e.wg.Add(1)
	go e.clockLoop()
	return e, nil
}

// Snapshot bytes are immutable. SSE consumers subscribe to a version, so slow
// browsers coalesce notifications rather than delaying dispatch.
func (e *Engine) Snapshot() ([]byte, uint64, <-chan struct{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.view, e.state.Version, e.changed
}

func (e *Engine) rollback() {
	e.state = State{}
	if err := json.Unmarshal(e.view, &e.state); err != nil {
		panic(err)
	}
}

func (e *Engine) commit() error {
	e.state.Version++
	data, err := json.Marshal(e.state)
	if err == nil {
		err = save(e.path, data)
	}
	if err != nil {
		return fmt.Errorf("保存本地状态失败: %w", err)
	}
	e.view = data
	e.console = nil
	close(e.changed)
	e.changed = make(chan struct{})
	return nil
}

func (e *Engine) Send(c Command) (string, error) {
	if len(c.Images) > 0 {
		if c.Op != "chat" && c.Op != "steer" {
			return "", errors.New("附件只允许随消息提交")
		}
		if m, ok := e.model.(*ChatModel); ok && m.bundled {
			return "", errors.New("当前本地文本模型不支持图片，请连接视觉模型")
		}
	}
	images, err := e.storeImages(c.Images)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return "", errors.New("服务已停止")
	}
	if c.Session == "" {
		c.Session = e.owner().ID
	}
	if c.Session != e.owner().ID && c.Op != "approve" && c.Op != "reject" {
		return "", errors.New("仅限当前用户")
	}
	if c.Op == "approve" || c.Op == "reject" {
		return e.decideTool(c)
	}
	id, err := e.command(c, images)
	if err != nil {
		e.rollback()
		return "", err
	}
	if c.Op == "workspace" {
		return id, nil
	}
	if err = e.schedule(); err != nil {
		return "", err
	}
	return id, nil
}

func (e *Engine) Close() {
	e.mu.Lock()
	select {
	case <-e.quit:
		e.mu.Unlock()
		return
	default:
		close(e.quit)
	}
	e.stopped = true
	for _, j := range e.running {
		j.cancel()
	}
	e.mu.Unlock()
	e.wg.Wait()
	if e.owned && e.space != nil {
		e.space.Close()
	}
	if e.temp != "" {
		os.RemoveAll(e.temp)
	}
}

func (e *Engine) schedule() error {
	var launch, stop []*job
	var resume []*job
	fore, bg := 0, 0
	for _, j := range e.running {
		if j.message != "" {
			fore++
			continue
		}
		a := e.state.session(j.session).axon(j.key)
		if a == nil || a.Epoch != j.epoch {
			stop = append(stop, j)
		}
		if j.gate == nil {
			bg++
		}
	}
	for _, j := range e.running {
		if j.gate == nil || bg >= backgroundSlots {
			continue
		}
		a := e.state.session(j.session).axon(j.key)
		if a != nil && a.Epoch == j.epoch && a.Status == "accepted" {
			a.Status = "running"
			resume = append(resume, j)
			bg++
		}
	}
	for _, x := range e.state.Sessions {
		if fore < 1 {
			for _, m := range x.Messages {
				if !m.Pending {
					continue
				}
				j := &job{key: m.ID, message: m.ID, session: x.ID, images: m.Images, input: Input{Role: "chat", Goal: m.Text, Workspace: e.state.Workspace, Context: e.foregroundContext(x, m), Roster: x.rosterForModel(m.Candidates), Preference: e.preference("front"), Targets: m.Candidates}}
				launch = append(launch, j)
				fore++
				break
			}
		}
		for _, a := range x.Axons {
			if bg >= backgroundSlots {
				break
			}
			if a.Status != "queued" || e.running[a.ID] != nil {
				continue
			}
			a.Status = "running"
			a.Epoch++
			pref := ""
			if x.Peer == "" {
				pref = e.preference(a.ID)
			}
			var excerpt string
			if x == e.owner() && a.Timer == "" && len(e.recalled) > 0 && !pool.HasSelector(a.Goal) &&
				anyText(a.Goal, "暂存", "调回", "调取", "载入", "找回", e.recallDay) {
				excerpt = e.recalledContext(a.Goal)
			}
			launch = append(launch, &job{key: a.ID, epoch: a.Epoch, session: x.ID, parents: a.Parents, tags: a.Tags, images: a.Images, timer: a.Timer != "",
				input: Input{Role: "execute", Goal: a.Goal, Workspace: e.state.Workspace, Quote: x.exchange(a.Quote), Preference: pref, Output: a.ID, Context: excerpt}})
			bg++
		}
	}
	// Do not change live workers until a durable version exists.
	if err := e.commit(); err != nil {
		e.rollback()
		return err
	}
	for _, j := range stop {
		j.cancel()
	}
	for _, j := range resume {
		j.gate <- j.accepted
		j.gate = nil
	}
	// Wake once after the inbox and any invalidated approval are durable.
	for _, j := range e.running {
		if j.interrupt == nil || j.gate != nil {
			continue
		}
		a := e.state.session(j.session).axon(j.key)
		if a != nil && a.Epoch == j.epoch && len(a.Inbox) > j.seen {
			j.interrupt()
		}
	}
	for _, j := range launch {
		timeout := 90 * time.Second
		if j.input.Role == "execute" {
			timeout = 10 * time.Minute
		}
		j.ctx, j.cancel = context.WithTimeout(context.Background(), timeout)
		e.running[j.key] = j
		e.wg.Add(1)
		go e.run(j)
	}
	return nil
}

var errDispatch = errors.New("dispatch")

// A foreground turn can delegate work but cannot choose an actor, authorize
// an operation or inject a fabricated goal. Manager always receives user text.
func (e *Engine) infer(j *job, in Input) (string, error) {
	images, err := e.imageURLs(j.images)
	if err != nil {
		return "", err
	}
	in.Images = images
	if j.message != "" {
		in.Stream = func(text string) { e.partial(j, text) }
		return e.model.Generate(j.ctx, in)
	}
	t, err := e.pool.Begin(j.session, j.key, workspace.Redact(in.Goal), j.tags, j.parents)
	if err != nil {
		return "", err
	}
	j.turn = t
	in.Snapshots = j.parents
	if len(j.parents) > 0 {
		e.mu.Lock()
		for _, v := range j.parents {
			if r := e.pool.Invocation(v); r != "" {
				e.touch("run:"+r, time.Now())
			}
		}
		e.mu.Unlock()
	}
	in.Compact = func(summary string) (string, error) {
		if err := t.Compact(workspace.Redact(summary)); err != nil {
			return "", err
		}
		return t.History(), nil
	}
	if e.space != nil {
		in.Tool = func(ctx context.Context, f functionCall) (string, error) {
			if f.Name == "suggest_preference" {
				var request struct{ Text string }
				if json.Unmarshal([]byte(f.Arguments), &request) != nil || strings.TrimSpace(request.Text) == "" {
					return "", errors.New("请提供建议内容")
				}
				j.suggestion = clip(workspace.Redact(request.Text), 240)
				return "仅提出建议，等待用户确认，继续本次任务", nil
			}
			text, err := e.tool(ctx, j, f)
			if err == nil {
				summary := f.Name + " · " + clip(workspace.Redact(text), 700)
				if _, direct := directTool(in.Goal); direct && len(in.Images) == 0 {
					summary = f.Name + " · 本机操作已完成"
				}
				if err := t.Record(summary); err != nil {
					return "", err
				}
			}
			return text, err
		}
	}
	result, err := e.executeTurn(j, in)
	if in.Quote != nil {
		// Already sent with its original message roles. Store it once for
		// future invocations, never twice in the current model input.
		reference := "上轮问题 · " + in.Quote.Question + "\n上轮答复 · " + in.Quote.Answer
		if saveErr := t.Record(reference); saveErr != nil {
			return "", saveErr
		}
	}
	if err == nil {
		err = j.ctx.Err()
	}
	result = clip(strings.TrimSpace(result), 16384)
	if result == "" && err == nil {
		err = errors.New("模型没有返回内容")
	}
	stage := "end"
	if j.timer {
		stage = "scheduled"
	}
	record := workspace.Redact(result)
	if err != nil {
		stage = "interrupted"
		record = ""
	}
	if _, direct := directTool(in.Goal); direct && len(in.Images) == 0 && err == nil {
		stage = "local"
		record = "本机操作完成"
	}
	if saveErr := t.Finish(stage, record); saveErr != nil {
		return "", saveErr
	}
	return result, err
}

func (e *Engine) run(j *job) {
	defer e.wg.Done()
	defer j.cancel()
	in := j.input
	in.Usage = &Usage{}
	result, err := e.infer(j, in)
	if err == nil {
		err = j.ctx.Err()
	}
	result = clip(strings.TrimSpace(result), 16384)
	if result == "" && err == nil {
		err = errors.New("模型没有返回内容")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.running, j.key)
	if e.stopped {
		return
	}
	x := e.state.session(j.session)
	x.Usage.Calls += in.Usage.Calls
	x.Usage.Tokens += in.Usage.Tokens
	x.Usage.Reported += in.Usage.Reported
	if j.message != "" {
		e.setPreview(Preview{})
		for _, m := range x.Messages {
			if m.ID != j.message {
				continue
			}
			m.Pending = false
			var steer *steerRequest
			if errors.As(err, &steer) {
				err = e.forward(x, m, steer.Request)
				if err == nil {
					break
				}
			}
			if errors.Is(err, errSuggestTimer) {
				e.proposeTimer(m.Text, time.Now())
				break
			}
			if errors.Is(err, errSuggestPreference) {
				e.proposePreference(m.Text, "front")
				m.Reviewed = true
				break
			}
			if errors.Is(err, errDispatch) {
				err = e.dispatch(x, m, m.Text)
				if err == nil {
					break
				}
			}
			if err != nil {
				result = "这次没能完成，" + err.Error()
			}
			reply := e.state.message(x, "assistant", result)
			reply.ReplyTo = m.ID
			reply.Failed = err != nil
			break
		}
	} else if a := x.axon(j.key); a != nil {
		a.LastActive = time.Now().UnixMilli()
		if j.turn != nil {
			a.Revision = j.turn.Head()
		}
		if a.Epoch == j.epoch {
			a.Approval = nil
			a.Quote = ""
			if err != nil {
				a.Status = "failed"
				a.Error = err.Error()
				result = "这次没能完成，" + err.Error()
				if errors.Is(err, errDenied) {
					a.Status = "cancelled"
					result = "已停止，没有执行这项操作。"
				}
			} else {
				a.Status = "completed"
				a.Result = clip(result, 300)
			}
			m := e.state.message(x, "assistant", result)
			m.Failed = err != nil
			if j.timer {
				m.Text = "定时任务 · " + clip(a.Goal, 60) + "\n\n" + result
			}
			m.ReplyTo = a.Request
			m.Version = a.Revision
			_, direct := directTool(a.Goal)
			m.Local = direct && len(j.images) == 0
			if j.suggestion != "" && x == e.owner() {
				e.proposePreference(j.suggestion, a.ID)
			}
		} else if a.Status == "queued" && a.Revision != "" {
			a.Parents = []string{a.Revision}
		}
	}
	if err := e.schedule(); err != nil {
		e.stopped = true
		for _, other := range e.running {
			other.cancel()
		}
		log.Print(err)
	}
}
