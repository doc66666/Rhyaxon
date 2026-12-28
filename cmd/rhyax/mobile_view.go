package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type mobileTarget struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
	peer   string
}

// Re-pairing changes the handle. A grant cannot migrate to a newly
// enrolled device that happens to use the former one's name.
func (s *station) mobileTargets() map[string]mobileTarget {
	name := s.localResources().DisplayName
	if name == "" {
		name = "本机"
	}
	targets := map[string]mobileTarget{"local": {ID: "local", Name: name, Online: true, peer: s.host.Node}}
	epochs := s.ownerEpochs()
	if len(epochs) == 0 {
		return targets
	}
	for _, p := range s.deskIndex().Peers {
		epoch := epochs[p.Node]
		if !p.Allowed || epoch == "" {
			continue
		}
		key := sha256.Sum256([]byte(p.Node + "\x00" + epoch))
		id := fmt.Sprintf("%x", key[:16])
		name := p.Name
		if name == "" {
			name = "设备 " + p.Node[max(0, len(p.Node)-6):]
		}
		targets[id] = mobileTarget{ID: id, Name: deskClip(name, 64), Online: p.Online, peer: p.Node}
	}
	return targets
}

type mobileMessage struct {
	ID   string `json:"id,omitempty"`
	Card *struct {
		Kind string `json:"kind"`
	} `json:"card,omitempty"`
	Role    string `json:"role"`
	Text    string `json:"text"`
	At      int64  `json:"at"`
	Pending bool   `json:"pending,omitempty"`
}
type mobileTask struct {
	InviteFrom string       `json:"inviteFrom,omitempty"`
	Invitation string       `json:"invitation,omitempty"`
	ID         string       `json:"id,omitempty"`
	Steps      []mobileStep `json:"steps,omitempty"`
	Editable   bool         `json:"editable,omitempty"`
	Revision   uint64       `json:"revision,omitempty"`
	Control    bool         `json:"control,omitempty"`
	Resumable  bool         `json:"resumable,omitempty"`
	Steer      string       `json:"steer,omitempty"`
	Project    bool         `json:"project,omitempty"`
	Kind       string       `json:"kind"`
	Title      string       `json:"title"`
	Phase      string       `json:"phase"`
	Updated    int64        `json:"updated,omitempty"`
	Answer     string       `json:"answer,omitempty"`
	Done       int          `json:"done,omitempty"`
	Total      int          `json:"total,omitempty"`
}
type mobileView struct {
	Studio   bool            `json:"studio,omitempty"`
	Entry    []mobileEntry   `json:"entry,omitempty"`
	Messages []mobileMessage `json:"messages"`
	Tasks    []mobileTask    `json:"tasks"`
}

var mobileRoles = regexp.MustCompile(`(?i)\b(?:axons?|manager)\b`)

func mobileText(t string, n int) string {
	return deskClip(mobileRoles.ReplaceAllString(workspace.Redact(t), "任务"), n)
}
func mobilePhase(p string, paused bool) string {
	switch strings.ToLower(p) {
	case "done", "committed", "completed", "complete", "delivered", "finished":
		return "已完成"
	case "failed", "error", "aborted":
		return "未完成"
	case "canceled", "cancelled", "stopped", "withdrawn":
		return "已停止"
	case "left":
		return "已退出"
	case "hung":
		return "已挂起"
	}
	if paused {
		return "已暂停"
	}
	switch strings.ToLower(p) {
	case "paused":
		return "已暂停"
	case "recovering":
		return "待恢复"
	case "invited":
		return "请在电脑确认"
	case "asking":
		return "等待各方同意"
	case "accepted":
		return "已同意"
	case "draft", "preparing":
		return "安排中"
	case "ready", "binding":
		return "同步中"
	case "bound":
		return "等待上一步"
	case "blocked", "waiting", "approval", "confirm", "frozen", "awaiting", "pending":
		return "待处理"
	case "queued":
		return "排队中"
	}
	return "进行中"
}

func mobileCollaboration(j *coopJob) mobileTask {
	row := mobileTask{Kind: "跨子网", Title: mobileText(j.Spec.Goal, 210), Phase: mobilePhase(j.Phase, j.Paused), Updated: j.Updated, Answer: mobileText(j.Answer, 2400)}
	// Reports represent parties, not individual steps of their private plans.
	completed := 0
	for _, report := range j.Reports {
		if report.State == "done" {
			completed++
		}
		if !j.Paused && j.Spec.Project && j.Phase == "running" && report.State == "left" {
			row.Phase = "待选接手方"
		}
	}
	active := j.Phase == "running" || j.Phase == "review"
	if len(j.Reports) == len(j.Spec.Parties) && (active || (j.Phase == "done" && completed == len(j.Reports))) {
		row.Done, row.Total = completed, len(j.Reports)
	}
	return row
}

// Return only selected-device content, never mirrored tasks, management
// requests, tool metadata, approval cards, workspace or local credentials.
func (s *station) mobileSnapshot(studio bool) (mobileView, error) {
	var raw struct {
		Messages []mobileMessage
		Tasks    []struct {
			Goal, Status, Request, Relay string
			Approval                     json.RawMessage
		}
	}
	var v mobileView
	if err := json.Unmarshal(s.engine.Console(), &raw); err != nil {
		return v, err
	}
	for _, m := range raw.Messages[max(0, len(raw.Messages)-40):] {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		if !studio || m.Card == nil || m.Card.Kind != "timer" {
			m.ID = ""
			m.Card = nil
		}
		m.Text = mobileText(m.Text, 2400)
		if m.Text != "" || m.Pending {
			v.Messages = append(v.Messages, m)
		}
	}
	for _, job := range raw.Tasks {
		phase := mobilePhase(job.Status, false)
		if len(job.Approval) > 0 {
			phase = "请在电脑确认"
		}
		row := mobileTask{Kind: "本机", Title: mobileText(job.Goal, 210), Phase: phase}
		if studio {
			row.ID = mobileRef("local", job.Request)
			row.Steer = job.Request
		}
		v.Tasks = append(v.Tasks, row)
	}
	var rows []mobileTask
	if studio {
		v.Studio = true
		v.Entry = s.mobileEntries()
		for _, f := range s.engine.Flows() {
			row := mobileFlow(f)
			for i, t := range raw.Tasks {
				if t.Request == f.TaskID || t.Relay != "" && t.Relay == f.TaskID {
					row.Title = v.Tasks[i].Title
					row.Steer = t.Request
					v.Tasks[i].ID = ""
					break
				}
			}
			rows = append(rows, row)
		}
		v.Tasks = slices.DeleteFunc(v.Tasks, func(t mobileTask) bool { return t.ID == "" })
	}
	children := map[string]bool{}
	s.coop.Lock()
	for _, j := range s.coop.state.Jobs {
		if j.Child != "" {
			children[j.Child] = true
		}
		row := mobileCollaboration(j)
		if studio {
			mobileParties(&row, j)
		}
		rows = append(rows, row)
	}
	s.coop.Unlock()
	for _, p := range s.plans.list() {
		if children[p.ID] {
			continue
		}
		kind := "计划"
		if p.Swarm {
			kind = "蜂群"
		}
		row := mobileTask{Kind: kind, Title: mobileText(p.Goal, 210), Phase: mobilePhase(p.Phase, p.Paused), Updated: p.Updated, Answer: mobileText(p.Answer, 2400), Total: len(p.Steps)}
		for _, step := range p.Steps {
			if p.State[step.ID] == "completed" {
				row.Done++
			}
		}
		if studio {
			mobilePlan(&row, p)
		}
		rows = append(rows, row)
	}
	runs := s.engine.TimerRuns()
	for _, r := range runs[max(0, len(runs)-6):] {
		detail, err := s.engine.RunDetail(r.ID)
		if err != nil {
			continue
		}
		phase := "已完成"
		if r.Failed {
			phase = "未完成"
		}
		row := mobileTask{Kind: "定时", Title: mobileText(r.Title, 210), Phase: phase, Updated: r.At, Answer: mobileText(detail.Body, 2400)}
		if studio {
			row.ID = r.ID
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b mobileTask) int {
		return cmp.Or(cmp.Compare(b.Updated, a.Updated), strings.Compare(a.Title, b.Title))
	})
	v.Tasks = append(v.Tasks, rows[:min(len(rows), 16)]...)
	return v, nil
}
