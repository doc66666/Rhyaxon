package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
	"sync"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const guideDelivered = "已将补充发到正在执行的环节。"

// The foreground gets one short-lived selection per conversation turn.
// Neither a target identity, a ticket, nor the amendment is model-authored.
func (s *station) taskDesk(original string) rhyax.CapabilityPort {
	type target struct {
		plan, step, attempt string
		version             uint64
	}
	type stage struct {
		Step, Node, State string
		Select            string `json:"select,omitempty"`
	}
	type summary struct {
		Goal, Coordinator, Phase string
		Steps                    []stage
		Answer                   string `json:"answer,omitempty"`
	}
	var mu sync.Mutex
	targets := map[string]target{}
	used := false
	return func(ctx context.Context, op string, args json.RawMessage) (string, error) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		if used {
			return "", c.ErrConflict
		}
		switch op {
		case "list_network_tasks":
			if decodeLocal(args, &struct{}{}) != nil {
				return "", c.ErrInvalid
			}
			clear(targets)
			var tasks []summary
			for _, p := range s.allPlans() {
				r := summary{Goal: deskClip(workspace.Redact(p.Goal), 120), Coordinator: p.Coordinator, Phase: p.Phase}
				if p.Phase == "completed" || p.Phase == "blocked" {
					r.Answer = deskClip(workspace.Redact(p.Answer), 240)
				}
				for _, step := range p.Steps {
					st := stage{Step: step.ID, Node: step.Node, State: p.State[step.ID]}
					if ticket := p.Targets[step.ID]; ticket != "" && p.Phase == "running" && p.Editable && (step.Requires == nil || !step.Requires.Evidence()) {
						st.Select = rand.Text()[:12]
						targets[st.Select] = target{p.ID, step.ID, ticket, p.Revision}
					}
					r.Steps = append(r.Steps, st)
				}
				tasks = append(tasks, r)
			}
			stats := s.engine.Delegations()
			raw, err := json.Marshal(map[string]any{"tasks": tasks, "localRunning": stats.Running, "localWaiting": stats.Waiting})
			return string(raw), err
		case "guide_network_step":
			var q struct{ Select string }
			if decodeLocal(args, &q) != nil || original == "" || workspace.Redact(original) != original {
				return "", c.ErrDenied
			}
			t, ok := targets[q.Select]
			if !ok {
				return "", c.ErrConflict
			}
			used = true
			b, _ := json.Marshal(bridge.PlanEdit{ID: rand.Text(), Kind: "guide", Step: t.step, Attempt: t.attempt, Revision: t.version, Text: original})
			if _, err := s.action(ctx, request{Op: "editPlan", ID: t.plan, Payload: b}); err != nil {
				return "", err
			}
			return guideDelivered, nil
		}
		return "", c.ErrDenied
	}
}

// Shared across navigator and swarm. This view exposes no edit handles,
// pending work, client transcripts, handoff credentials or cross-owner jobs.
func (s *station) readOnlyTaskLookup() rhyax.ExternalTool {
	return rhyax.ExternalTool{
		Name: "list_network_tasks", Description: "查找本子网已结束任务的要求、执行设备和结果。query 按关键词筛选，id 读取某项的分步结果。",
		Parameters: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"id":{"type":"string"}},"additionalProperties":false}`),
		Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
			var q struct{ Query, ID string }
			if decodeLocal(raw, &q) != nil {
				return "", c.ErrInvalid
			}
			needle := strings.ToLower(strings.TrimSpace(q.Query))
			type source struct {
				ID, Goal, Phase, Coordinator, Answer string
				Steps                                []map[string]string
				Unavailable                          bool
			}
			out := []source{}
			plans := s.allPlans()
			budget := 0
			for i := len(plans) - 1; i >= 0; i-- {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				p := plans[i]
				if p.Parent != "" || p.Detail != "" || !validManagedNode(p.Creator, s.host.Owner) || !validManagedNode(p.Coordinator, s.host.Owner) || q.ID != "" && q.ID != p.ID || p.Phase != "completed" && p.Phase != "blocked" {
					continue
				}
				p = presentedPlan(p, s.host.Node)
				item := source{ID: p.ID, Goal: workspace.Redact(p.Goal), Phase: p.Phase, Coordinator: p.Coordinator, Answer: workspace.Redact(p.Answer), Unavailable: len(p.Unavailable) > 0}
				searchable := p.Goal + "\n" + p.Answer
				for _, st := range p.Steps {
					if !validManagedNode(st.Node, s.host.Owner) {
						continue
					}
					label := p.Assignments[st.ID].Name
					row := map[string]string{"step": st.ID, "node": st.Node, "name": label, "state": p.State[st.ID]}
					searchable += "\n" + label + " " + st.Node + " " + st.ID + "\n" + p.Partial[st.ID]
					if q.ID != "" {
						row["result"] = workspace.Redact(p.Partial[st.ID])
					}
					item.Steps = append(item.Steps, row)
				}
				if !strings.Contains(strings.ToLower(searchable), needle) {
					continue
				}
				if q.ID == "" {
					item.Answer = deskClip(item.Answer, 480)
				}
				out = append(out, item)
				budget += len(item.Answer) + len(item.Goal)
				if q.ID == "" && budget >= 8192 {
					break
				}
			}
			b, err := json.Marshal(out)
			return string(b), err
		},
	}
}
