package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Observe only successful application exchanges. In particular no discovery,
// model input, tool arguments, source tree, invitation token or private chat
// is ever serialized into the device conversation.
type chatExecutor struct {
	c.Executor
	station *station
}

func (e chatExecutor) Accept(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	out, err := e.Executor.Accept(ctx, p, r)
	if err == nil {
		e.station.observeChat(p.Node, false, r, out)
	}
	return out, err
}
func (e chatExecutor) Lookup(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	out, err := e.Executor.Lookup(ctx, p, op)
	if err == nil && strings.HasPrefix(op.OperationID, bridge.PlanPrefix) {
		e.station.observeResult(p.Node, true, out)
	}
	return out, err
}

// Never expose JSON control envelopes to the conversation, including old
// records that were clipped in the middle of a payload.
func displayReceipt(text string) string {
	prefix, payload, found := strings.Cut(text, " · ")
	if !found || prefix != "交回结果" {
		prefix = ""
		payload = text
	} else {
		prefix += " · "
	}
	payload = strings.TrimSpace(payload)
	if !strings.HasPrefix(payload, "{") || !strings.Contains(payload, `"action"`) {
		return text
	}
	var obj map[string]any
	if json.Unmarshal([]byte(payload), &obj) == nil {
		for _, key := range []string{"text", "answer", "summary", "result", "message"} {
			if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
				return prefix + v
			}
		}
	}
	return strings.TrimSuffix(prefix, " · ")
}

func chatExcerpt(text string) string {
	r := []rune(strings.Join(strings.Fields(workspace.Redact(text)), " "))
	if len(r) > 240 {
		return string(r[:240]) + "…"
	}
	return string(r)
}
func (s *station) noteChat(peer string, mine bool, task, id, action, text string) {
	epoch, _ := s.chatPeer(peer, false)
	if epoch == "" || task == "" {
		return
	}
	t, err := s.chat.open(peer, epoch)
	if err != nil {
		return
	}
	from := peer
	if mine {
		from = s.host.Node
	}
	if action == "交回结果" {
		text = displayReceipt(text)
	}
	if value := chatExcerpt(text); value != "" {
		action += " · " + value
	}
	_ = s.chat.append(t, chatEntry{chatMessage: chatMessage{ID: coopSum([]string{task, id}), Text: action}, Task: task, Mine: mine, From: from})
}
func (s *station) observeResult(peer string, mine bool, out c.Receipt) {
	switch out.Status {
	case c.Committed:
		if out.Result != nil && out.Result.Summary != "" {
			s.noteChat(peer, mine, out.TaskID, "result/"+out.OperationID, "交回结果", out.Result.Summary)
		}
	case c.Denied, c.Expired, c.Cancelled, c.Uncertain:
		title := map[c.Status]string{c.Denied: "未获授权", c.Expired: "执行已过期", c.Cancelled: "执行已取消", c.Uncertain: "等待确认结果"}
		s.noteChat(peer, mine, out.TaskID, "result/"+out.OperationID, title[out.Status], "")
	}
}
func (s *station) observeChat(peer string, mine bool, r c.Request, out c.Receipt) {
	if out.TaskID != r.TaskID || out.Operation != r.Operation() {
		return
	}
	switch r.Capability {
	case bridge.PlanCapability, bridge.ProjectCapability:
		if out.Status == c.Accepted || out.Status == c.Committed {
			var w bridge.TextWork
			if json.Unmarshal(r.Arguments, &w) != nil {
				return
			}
			action := "委托执行"
			if w.Project {
				action = "交接工程"
			} else if w.Swarm != nil {
				action = "蜂群委托"
			}
			s.noteChat(peer, mine, r.TaskID, "work/"+r.OperationID, action, w.Instruction)
		}
		s.observeResult(peer, !mine, out)
	case bridge.GuideCapability:
		var guide bridge.PlanGuide
		if out.Status == c.Committed && json.Unmarshal(r.Arguments, &guide) == nil {
			s.noteChat(peer, mine, r.TaskID, "guide/"+r.OperationID, "追加需求", guide.Text)
		}
	case "collab.offer", "collab.control", "collab.leave":
		var m coopWire
		if out.Status != c.Committed || json.Unmarshal(r.Arguments, &m) != nil || !validCoopID.MatchString(m.ID) {
			return
		}
		if r.Capability == "collab.leave" {
			s.noteChat(peer, mine, m.ID, "leave", "退出协作", "")
			return
		}
		if r.Capability == "collab.offer" && m.Spec != nil {
			action := "发起跨网委托"
			if m.Spec.Mode == "joint" {
				action = "邀请联合计划"
			}
			s.noteChat(peer, mine, m.ID, "offer", action, m.Spec.Goal)
		} else if m.Action == "stop" || m.Action == "finish" {
			s.noteChat(peer, mine, m.ID, m.Action, map[string]string{"stop": "停止协作", "finish": "结束协作"}[m.Action], "")
		} else if m.Action == "revise" && len(m.Notes) > 0 {
			s.noteChat(peer, mine, m.ID, "revise/"+strconv.Itoa(len(m.Notes)), "追加需求", m.Notes[len(m.Notes)-1])
		}
		var report coopReport
		if out.Result == nil || json.Unmarshal(out.Result.Data, &report) != nil {
			return
		}
		label := map[string]string{"accepted": "接受委托", "ready": "已就绪", "running": "开始执行", "done": "交回结果", "failed": "执行受阻", "left": "退出协作"}[report.State]
		if label == "" {
			return
		}
		detail := ""
		if report.State == "done" {
			detail = report.Text
		}
		s.noteChat(peer, !mine, m.ID, "report/"+report.State+"/"+strconv.Itoa(report.Version), label, detail)
	}
}
