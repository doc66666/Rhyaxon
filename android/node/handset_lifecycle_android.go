//go:build android && mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/doc66666/Rhyaxon/internal/bridge"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Only an explicit UI command may control an existing, synchronized plan.
// No raw node, operation, plan id or arbitrary action comes from the model.
type phonePlanState struct {
	Outputs        map[string]phoneFiles `json:"outputs,omitempty"`
	Round          int                   `json:"round"`
	Home           string                `json:"home,omitempty"`
	Former         string                `json:"former,omitempty"`
	StartedBy      string                `json:"startedBy,omitempty"`
	Copy           bool                  `json:"copy,omitempty"`
	Required       map[string]uint64     `json:"required,omitempty"`
	Applied        map[string]uint64     `json:"applied,omitempty"`
	Editable       bool                  `json:"editable,omitempty"`
	Redo           map[string]bool       `json:"redo,omitempty"`
	PendingDetail  string                `json:"detailDigest,omitempty"`
	PendingFiles   bool                  `json:"pendingFiles,omitempty"`
	Creator        bool                  `json:"creator,omitempty"`
	Problem        string                `json:"problem,omitempty"`
	Stamp          string                `json:"stamp"`
	Phase          string                `json:"phase"`
	Paused         bool                  `json:"paused"`
	Control        bool                  `json:"control"`
	Resumable      bool                  `json:"resumable"`
	Deadline       int64                 `json:"deadline"`
	Revision       uint64                `json:"revision"`
	Coordinator    string                `json:"coordinator"`
	Term           uint64                `json:"term"`
	Pinned         map[string]bool       `json:"pinned,omitempty"`
	AwaitingAccess bool                  `json:"awaitingAccess,omitempty"`
}

func planState(s *station, p planProgress) phonePlanState {
	r := phonePlanState{Phase: p.Phase, Paused: p.Paused, Control: p.Parent == "", Resumable: p.Resumable, Deadline: p.Deadline, Revision: p.Revision, Term: p.Term, Coordinator: mobileRef(p.Coordinator), AwaitingAccess: p.AwaitingAccess, Pinned: map[string]bool{}}
	r.Round = p.Round
	r.StartedBy = mobileRef(p.Creator)
	if p.Home != "" {
		r.Home = mobileRef(p.Home)
	}
	if p.Former != "" {
		r.Former = mobileRef(p.Former)
	}
	r.Copy = p.Coordinator != s.host.Node && s.link.Pin(p.Coordinator) == ""
	r.Control = r.Control && !r.Copy
	r.Editable = p.Editable && !r.Copy
	r.Required = map[string]uint64{}
	r.Applied = map[string]uint64{}
	r.Redo = map[string]bool{}
	r.PendingDetail = p.Detail
	r.Creator = p.Creator == s.host.Node
	r.PendingFiles = pendingFiles(p, s.host.Node) || p.Phase == "receiving"
	if p.Detail == "" && p.Phase == "completed" {
		for id, d := range p.Deliveries {
			if !phoneCurrentDelivery(p, id, d) {
				continue
			}
			if r.Outputs == nil {
				r.Outputs = map[string]phoneFiles{}
			}
			r.Outputs[mobileRef("step", id)] = phoneAvailability(s, p, id, d)
		}
	}
	r.Stamp = stampDesk([]any{p.Updated, p.Term, p.Revision, p.Detail, r.PendingFiles, p.Coordinator, p.Editable, r.Outputs})
	for _, step := range p.Steps {
		r.Required[mobileRef("step", step.ID)] = p.Required[step.ID]
		r.Applied[mobileRef("step", step.ID)] = p.Applied[step.ID]
		if r.Editable && p.canAmendBlock() && p.Detail == "" && step.Delivery != "" && p.State[step.ID] == "failed" {
			r.Redo[mobileRef("step", step.ID)] = true
		}
		if p.Detail == "" && p.Phase == "completed" && !p.Project && !p.Swarm && !evidenceStep(step) {
			d := p.Deliveries[step.ID]
			if step.Delivery == "" {
				r.Problem = "旧版司南未提供交付凭据，结果仅供查看"
			} else if d.Kind != step.Delivery || p.Applied[step.ID] != p.Required[step.ID] || p.State[step.ID] != "completed" || step.Delivery == "files" && (len(d.Files) == 0 || d.Digest == "") || (step.Delivery == "action" || step.Delivery == "verify") && len(d.Checks) == 0 {
				r.Problem = "未完成 · 缺少有效的执行或文件凭据"
			}
		}
		if step.Pinned {
			r.Pinned[mobileRef("step", step.ID)] = true
		}
	}
	return r
}
func handsetControl(ctx context.Context, s *station, t mobileTarget, targets map[string]mobileTarget, op, id, key string, revision, term uint64, step, text, digest, node, coordinator string) (any, error) {
	stale := errors.New("任务或设备状态已变化，请刷新后重试")
	for _, p := range s.allPlans() {
		if mobileRef("plan", p.ID) != id {
			continue
		}
		if t.ID != "local" && p.Coordinator != t.peer {
			return nil, stale
		}
		var owner mobileTarget
		for _, remote := range targets {
			if remote.ID != "local" && remote.peer == p.Coordinator {
				owner = remote
				break
			}
		}
		if p.Term != term {
			return nil, stale
		}
		if p.Revision != revision || coordinator != "" && mobileRef(p.Coordinator) != coordinator {
			return nil, stale
		}
		if op == "detail" {
			// Read the locally verified snapshot even when the coordinator is offline.
			// Desk sync fetches and verifies plan.detail before replacing the summary.
			return phonePlanDetail(s, p), nil
		}
		if op == "output" {
			if node != s.host.Node || coordinator == "" {
				return nil, stale
			}
			return phoneOutput(s, p, step, text, digest, key)
		}
		// allPlans already verified the origin and the incoming epoch for
		// indirect copies. Reading them above grants no remote control.
		if owner.ID == "" || s.link.Pin(owner.peer) != p.CoordinatorPin {
			return nil, stale
		}
		if !mobileMessageKey.MatchString(key) || p.Parent != "" || p.Revision != revision {
			return nil, stale
		}
		live := p.Phase == "planning" || p.Phase == "running" || p.Phase == "review"
		switch op {
		case "redo":
			if node != s.host.Node || coordinator == "" || !planState(s, p).Redo[step] {
				return nil, stale
			}
			for _, item := range p.Steps {
				if mobileRef("step", item.ID) != step {
					continue
				}
				payload, _ := json.Marshal(bridge.PlanEdit{ID: key, Step: item.ID, Revision: p.Revision, Kind: "redo", Text: text})
				_, err := s.callDesk(ctx, owner.peer, deskRequest{Action: "editPlan", ID: p.ID, Data: payload})
				if err != nil {
					return nil, errors.New("未确认修改，请刷新查看版本和回执。没有重新派发任务。")
				}
				return true, nil
			}
			return nil, stale
		case "pause":
			if !live || p.Paused {
				return nil, stale
			}
		case "resume":
			if !p.Paused && !p.Resumable {
				return nil, stale
			}
		case "stop":
			if !live && p.Phase != "blocked" {
				return nil, stale
			}
		default:
			return nil, stale
		}
		_, err := s.mobileAction(ctx, owner, mobileRequest{Action: op, ID: id, Key: key, Revision: revision})
		if err != nil {
			return nil, errors.New("未收到控制回执，请核对任务进度。没有重新派发任务。")
		}
		return true, nil
	}
	return nil, stale
}

type phoneCapacity struct {
	Sample    any    `json:"sample,omitempty"`
	Slots     int    `json:"slots"`
	Unlimited bool   `json:"unlimited"`
	Queueable bool   `json:"queueable"`
	Dispatch  bool   `json:"dispatch"`
	Measured  bool   `json:"measured"`
	Online    bool   `json:"online"`
	Path      string `json:"path,omitempty"`
	Family    string `json:"family,omitempty"`
}

func capacityView(r c.Resources, ok, online, allowed bool) phoneCapacity {
	if r.CommunicationOnly() {
		return phoneCapacity{Measured: ok, Online: online}
	}
	return phoneCapacity{Slots: r.Slots, Queueable: r.Queueable, Unlimited: r.Unlimited, Dispatch: ok && online && allowed && handsetWorker(&r), Online: online, Measured: ok}
}
func handsetCapacity(s *station, targets map[string]mobileTarget) map[string]phoneCapacity {
	out := map[string]phoneCapacity{mobileRef(s.host.Node): capacityView(s.localResources(), true, true, false)}
	allowed := map[string]bool{}
	for _, t := range targets {
		allowed[t.peer] = t.Online
	}
	executable := map[string]bool{}
	for _, peer := range s.deskIndex().Peers {
		executable[peer.Node] = peer.Allowed && peer.Executable
	}
	for _, p := range s.deviceNetwork().Peers {
		var card c.Resources
		found := false
		for _, g := range p.Shares {
			if (g.Kind == "plan" || g.Kind == "swarm") && g.Peer == s.host.Node && g.BoundTask == "" && g.Expires.After(time.Now()) && g.Profile != nil && g.Profile.ProfileVersion >= card.ProfileVersion {
				card = *g.Profile
				found = true
			}
		}
		r := capacityView(card, found, p.Connected || p.Online, allowed[p.Node] && executable[p.Node])
		r.Sample = p.Sample
		r.Path = p.Route
		r.Family = p.DirectFamily
		out[mobileRef(p.Node)] = r
	}
	return out
}
