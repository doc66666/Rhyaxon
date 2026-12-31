package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"maps"
)

// Local projects use the same project lane, dependency snapshot and integration
// checks. No remote share, network lease or self-dial is involved.
func localProjectGrant(pin string) string { return "local-project/" + pin }
func (s *station) runLocalProject(ctx context.Context, v *voyage, st c.PlanStep, p candidate, work bridge.TextWork) (string, error) {
	if p.grant != localProjectGrant(s.fingerprint) || !p.project || p.Node != s.host.Node || s.ownWorkPaused() {
		return "", c.ErrDenied
	}
	upstream, err := v.collect(st.ID)
	if err != nil {
		return "", err
	}
	v.mu.Lock()
	own := maps.Clone(v.files[st.ID])
	goal := v.view.Goal
	v.mu.Unlock()
	if own == nil {
		own = rhyax.ProjectFiles{}
	}
	directory := rhyax.ProjectFiles{}
	for path := range upstream {
		directory[path] = ""
	}
	turn := &rhyax.ProjectTurn{Tool: projectLanguage(goal), Own: own,
		Load: func(context.Context) (rhyax.ProjectFiles, error) { return directory, nil },
		Fetch: func(ctx context.Context, key string) (string, error) {
			body, ok := upstream[key]
			if !ok {
				return "", c.ErrDenied
			}
			return body, ctx.Err()
		},
		ReadTask: func(context.Context) (string, error) { return goal, nil }}
	work.Files = directory.Names()
	raw, _ := json.Marshal(work)
	lane := s.engine.NewPlanLane()
	defer lane.Close()
	ch, err := lane.StartProject(ctx, projectPrompt(developerPolicy, turn.Tool), string(raw), turn)
	if err != nil {
		return "", err
	}
	route := &guideRoute{request: c.Request{To: p.Node, AttemptID: rand.Text(), StepID: st.ID}, localGuide: lane.Guide}
	v.mu.Lock()
	v.active[st.ID] = route
	v.markLocked(st.ID, p.Node, "running", "本机接手")
	v.mu.Unlock()
	var result rhyax.PlanReply
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case result = <-ch:
		err = result.Err
	}
	route.mu.Lock()
	defer route.mu.Unlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.active, st.ID)
	if err != nil {
		return "", err
	}
	if len(turn.Own) == 0 {
		return "", errors.New("工程步骤未交付文件")
	}
	if err = turn.Own.Validate(); err != nil {
		return "", err
	}
	v.files[st.ID] = maps.Clone(turn.Own)
	v.view.Applied[st.ID] = v.view.Required[st.ID]
	return clipReport(result.Text), nil
}
