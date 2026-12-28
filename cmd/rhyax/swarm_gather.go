package main

import (
	"context"
	"fmt"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Only interchangeable, read-only measurements can be abandoned. Text,
// document matches, decisions and different points still join in full.
func equivalentSamples(batch []swarmRequest) bool {
	if len(batch) < 2 {
		return false
	}
	// Two machines may both call their own sensor "gpu-core". One
	// machine's reading can never satisfy the other machine's request.
	if _, physical := bridge.SensorFor(batch[0].Requires.Sample); physical {
		return false
	}
	seen := map[string]bool{}
	for _, a := range batch {
		if a.Kind != "consult" || a.Requires.Sample == "" || a.Requires.Sample != batch[0].Requires.Sample || a.Requires.Material != "" || seen[a.Node] {
			return false
		}
		seen[a.Node] = true
	}
	return true
}

func (v *voyage) skippedSampleLocked(st c.PlanStep) bool {
	if v.recovery.Swarm == nil || !v.view.Swarm || v.view.State[st.ID] != "cancelled" || len(st.Depends) != 1 || st.Requires == nil || st.Requires.Sample == "" {
		return false
	}
	id := v.recovery.Swarm.Winners[st.Depends[0]]
	if id == "" || v.view.State[id] != "completed" || sampleProof(st.Requires.Sample, v.view.Partial[id]) == "" {
		return false
	}
	for _, other := range v.view.Steps {
		if other.ID == id && other.Requires != nil && other.Requires.Sample == st.Requires.Sample && len(other.Depends) == 1 && other.Depends[0] == st.Depends[0] {
			return true
		}
	}
	return false
}

// Commit the join before resuming its owner. An already sent sensor read
// may finish remotely. Its late receipt cannot change the selected input.
func (v *voyage) selectSample(parent, winner string, cancel context.CancelFunc) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	cancel()
	ledger := v.recovery.Swarm
	if ledger.Winners == nil {
		ledger.Winners = map[string]string{}
	}
	ledger.Winners[parent] = winner
	for _, st := range v.view.Steps {
		if st.ID == winner || len(st.Depends) != 1 || st.Depends[0] != parent || st.Requires == nil || st.Requires.Sample == "" || v.view.Partial[st.ID] != "" {
			continue
		}
		delete(v.recovery.Pending, st.ID)
		delete(v.view.Applied, st.ID)
		delete(v.active, st.ID)
		v.markLocked(st.ID, st.Node, "cancelled", "已有等价有效读数，停止等待")
	}
	return v.saveLocked()
}

func (s *station) gatherSwarm(ctx context.Context, v *voyage, parent string, batch []swarmRequest, anyValid bool) ([]swarmResult, []swarmRequest, error) {
	race := anyValid && equivalentSamples(batch)
	type reply struct {
		index  int
		result swarmResult
	}
	done := make(chan reply, len(batch))
	var selected string
	if race {
		v.mu.Lock()
		selected = v.recovery.Swarm.Winners[parent]
		v.mu.Unlock()
	}
	group, cancel := context.WithCancel(ctx)
	defer cancel()
	waiting := 0
	for i, ask := range batch {
		sub := swarmJob{id: fmt.Sprintf("%s.%d", parent, i+1), node: ask.Node, task: ask.Question, kind: "worker", needs: ask.Requires, deps: []string{parent}, branch: true}
		if selected != "" && sub.id != selected {
			continue
		}
		if ask.Kind == "consult" {
			sub.kind = "consult"
		}
		sub.history = []bridge.Hop{{Node: sub.node, Operation: sub.id}}
		waiting++
		go func() { done <- reply{i, s.swarmBranch(group, v, sub, ask)} }()
	}
	if selected != "" && waiting != 1 {
		return nil, nil, errRevision
	}
	results := make([]swarmResult, len(batch))
	for range waiting {
		r := <-done
		if race && r.result.err == nil && r.result.proof != "" {
			if selected == "" {
				if err := v.selectSample(parent, r.result.id, cancel); err != nil {
					return nil, nil, err
				}
			}
			return []swarmResult{r.result}, batch[r.index : r.index+1], nil
		}
		if selected != "" {
			return nil, nil, r.result.err
		}
		results[r.index] = r.result
	}
	return results, batch, nil
}
