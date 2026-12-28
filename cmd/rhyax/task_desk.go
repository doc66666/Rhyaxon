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
			if len(targets) > 1 {
				matches := 0
				for _, x := range targets {
					if strings.Contains(original, x.step) && len([]rune(x.step)) >= 2 {
						matches++
					}
				}
				if matches != 1 || !strings.Contains(original, t.step) || len([]rune(t.step)) < 2 {
					return "有多个环节在执行，请点选要补充的环节。", nil
				}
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
