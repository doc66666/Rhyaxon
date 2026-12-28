package rhyax

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Only an index travels to the other devices. Bodies follow the same
// archive, explicit recall and deletion policy as the original conversation.
type TimerRun struct {
	ID      string `json:"id"`
	Timer   string `json:"timer"`
	Request string `json:"request"`
	Message string `json:"message"`
	Day     string `json:"day"`
	At      int64  `json:"at"`
	Title   string `json:"title"`
	Failed  bool   `json:"failed,omitempty"`
	Read    bool   `json:"read"`
}
type RunDetail struct {
	TimerRun
	Body     string     `json:"body"`
	Revision string     `json:"revision,omitempty"`
	Files    []Delivery `json:"files,omitempty"`
}

func (e *Engine) recordRun(m *Message, timer, goal, request string) {
	m.RunID = rand.Text()
	runs := append(e.state.Runs, TimerRun{ID: m.RunID, Timer: timer, Request: request, Message: m.ID, Day: dayOf(m), At: m.At, Title: clip(consoleText(workspace.Redact(goal)), 72), Failed: m.Failed})
	e.state.Runs = runs[max(0, len(runs)-256):]
}
func (e *Engine) TimerRuns() []TimerRun {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.state.Runs)
}

var errRunGone = errors.New("原定时结果已清理或不可用")

func (e *Engine) runDetail(id string) (RunDetail, error) {
	for _, r := range e.state.Runs {
		if r.ID != id {
			continue
		}
		m := e.owner().messageByID(r.Message)
		if m == nil && e.state.Archives[r.Day].Count > 0 {
			messages, err := e.readDay(r.Day)
			if err != nil {
				return RunDetail{}, errRunGone
			}
			for _, v := range messages {
				if v.ID == r.Message {
					m = v
					break
				}
			}
		}
		if m == nil || m.RunID != id || m.Archived || m.Role != "assistant" {
			break
		}
		d := RunDetail{TimerRun: r, Body: workspace.Redact(consoleMessage(m).Text), Revision: m.Version}
		for _, f := range e.visibleDeliveries() {
			if f.Task == r.Request {
				d.Files = append(d.Files, f)
			}
		}
		return d, nil
	}
	return RunDetail{}, errRunGone
}
func (e *Engine) RunDetail(id string) (RunDetail, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.runDetail(id)
}

func (e *Engine) OpenTimerRun(id string) (RunDetail, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	result, err := e.runDetail(id)
	if err != nil || result.Read {
		return result, err
	}
	for i, r := range e.state.Runs {
		if r.ID != id {
			continue
		}
		e.state.Runs[i].Read = true
		if err = e.commit(); err != nil {
			e.rollback()
			return RunDetail{}, err
		}
		result.Read = true
		break
	}
	return result, nil
}

type DeviceInput struct {
	Key       string      `json:"key"`
	Text      string      `json:"text"`
	Run       string      `json:"run,omitempty"`
	TimerCard string      `json:"timerCard,omitempty"`
	Steer     string      `json:"steer,omitempty"`
	Work      WorkOptions `json:"work,omitempty"`
}
type deviceReceipt struct {
	Key, Message string
	Hash         [32]byte
}

// SubmitDevice is only for a verified device of the owner. There is no
// generic command proxy, tool approval, session selection or path argument.
// Commit the deduplication receipt with the work, before starting any job.
func (e *Engine) SubmitDevice(origin string, in DeviceInput) (string, error) {
	return e.SubmitDeviceDocument(origin, in, "", nil)
}

// Deduplicate the original request before importing. A retry cannot create
// another copy simply because the workspace assigns a random inbox path.
func (e *Engine) SubmitDeviceDocument(origin string, in DeviceInput, name string, doc []byte) (string, error) {
	if len(doc) > 512<<10 || (name == "") != (len(doc) == 0) || name != "" && (in.TimerCard != "" || in.Run != "" || in.Steer != "") {
		return "", errors.New("附件无效")
	}
	in.Text = strings.TrimSpace(in.Text)
	if origin == "" || len(in.Key) < 8 || len(in.Key) > 128 || in.Text == "" || utf8.RuneCountInString(in.Text) > maxText ||
		in.Run != "" && (in.TimerCard != "" || in.Steer != "") || in.TimerCard != "" && in.Steer != "" {
		return "", errors.New("无效的设备消息")
	}
	key := origin + "\x00" + in.Key
	b, _ := json.Marshal(in)
	hash := sha256.Sum256(b)
	if name != "" {
		raw, _ := json.Marshal([]any{hash, name, sha256.Sum256(doc)})
		hash = sha256.Sum256(raw)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return "", errors.New("服务已停止")
	}
	for _, r := range e.state.DeviceRequests {
		if r.Key == key {
			if hash != r.Hash {
				return "", errors.New("消息编号冲突")
			}
			return r.Message, nil
		}
	}
	if name != "" {
		if e.space == nil {
			return "", errors.New("没有活动工作区")
		}
		w, err := e.space.FileView()
		if err != nil {
			return "", err
		}
		path, err := w.Import(name, bytes.NewReader(doc))
		w.Close()
		if err != nil {
			return "", err
		}
		in.Text += "\n附件已存入本机工作目录\n" + path
	}
	x := e.owner()
	var err error
	start := len(x.Messages)
	switch {
	case in.TimerCard != "":
		m := x.messageByID(in.TimerCard)
		if m == nil || m.Card == nil || m.Card.Kind != "timer" {
			return "", errors.New("找不到待确认的定时任务")
		}
		_, err = e.command(Command{Op: "answer", Session: x.ID, Target: in.TimerCard, Text: in.Text}, nil)
	case in.Steer != "":
		_, err = e.command(Command{Op: "steer", Session: x.ID, Request: in.Steer, Text: in.Text}, nil)
	case in.Run != "":
		d, find := e.runDetail(in.Run)
		if find != nil {
			return "", find
		}
		var parents []pool.Version
		if d.Revision != "" {
			if vs, ex := e.candidates(x, "版本 "+d.Revision); ex == nil && len(vs) == 1 && vs[0].ID == d.Revision {
				parents = vs
			}
		}
		spec, ex := (Manager{}).assign(e.slots(x), parents, in.Text)
		if ex != nil {
			return "", ex
		}
		m := e.state.message(x, "user", in.Text)
		m.RunID, m.ReplyTo = d.ID, d.Message
		a := e.enqueue(x, spec, m.ID, in.Text)
		a.RunQuote = &Exchange{Question: d.Title, Answer: clip(d.Body, 4800), original: d.Body}
	default:
		err = e.submit(x, in.Text, nil, false, &in.Work)
	}
	if err != nil {
		e.rollback()
		return "", err
	}
	id := in.TimerCard
	if start < len(x.Messages) {
		id = x.Messages[start].ID
	}
	rec := append(e.state.DeviceRequests, deviceReceipt{key, id, hash})
	e.state.DeviceRequests = rec[max(0, len(rec)-1024):]
	if err = e.schedule(); err != nil {
		return "", err
	}
	return id, nil
}
