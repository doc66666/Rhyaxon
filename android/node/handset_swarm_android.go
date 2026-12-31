//go:build android && mesh

package main

import (
	"errors"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// The stock mobile RPC runs on the selected computer, so the wire ID is
// derived from that computer. Keep both sides of this binding in the existing
// owner desk journal before sending. Neither entry contains dialogue or keys.
func reservePhoneSwarm(s *station, t mobileTarget, targets map[string]mobileTarget, q mobileRequest) (mobileTarget, bool, error) {
	stale := errors.New("蜂群请求已绑定原设备，请等待它恢复连接")
	local := "S-" + stampDesk([]string{s.host.Node, q.Key})
	choice, err := s.reservePlan(local, planInput{Goal: q.Text, Swarm: true, Entry: q.Peer}, deskChoice{t.peer, s.link.Pin(t.peer), 1, s.host.Node})
	if err != nil || choice.Pin == "" {
		return t, false, stale
	}
	for _, target := range targets {
		if target.peer == choice.Node {
			t = target
			break
		}
	}
	if t.peer != choice.Node || s.link.Pin(t.peer) != choice.Pin {
		return t, false, stale
	}
	id := "S-" + stampDesk([]string{t.peer, q.Key})
	if _, err = s.reservePlan(id, planInput{Goal: strings.TrimSpace(q.Text), Swarm: true}, choice); err != nil {
		return t, false, stale
	}
	for _, p := range s.allPlans() {
		if p.ID == id && p.Swarm && p.Parent == "" && p.Detail == "" {
			ready, e := syncPhoneSwarm(s, p)
			return t, ready, e
		}
	}
	return t, false, nil
}

func syncPhoneSwarm(s *station, p planProgress) (bool, error) {
	s.desk.mu.Lock()
	req, exists := s.desk.state.Submitted[p.ID]
	s.desk.mu.Unlock()
	if !exists || p.Creator != req.Choice.Node || p.Coordinator != req.Choice.Node || p.CoordinatorPin != req.Choice.Pin || req.Digest != stampDesk(planInput{Goal: p.Goal, Swarm: true}) {
		return false, nil
	}
	v := presentedPlan(p, s.host.Node)
	phase := v.Phase
	if v.Paused {
		phase = "paused"
	}
	return true, syncHandsetTurn(s, rhyax.PlanTurn{ID: v.ID, Goal: v.Goal, Mode: "蜂群协作", Phase: phase, Answer: v.Answer, Term: v.Term, Revision: v.Revision, Updated: v.Updated, Recovered: true})
}
