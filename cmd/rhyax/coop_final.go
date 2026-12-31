package main

import (
	"context"
	"errors"
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Persist final receipts in the same checkpoint as the terminal transition.
// They belong only to the origin. Never reconstruct an invitation on retry.
func (b *coopBook) queueFinal(j *coopJob) bool {
	n := len(j.Spec.Parties)
	if !j.terminal() || j.OriginPin != "" || len(j.Pins) != n || len(j.Reports) != n || j.Phase == "left" || j.Gathering {
		return false
	}
	var pending []int
	for i, p := range j.Spec.Parties {
		if i != j.Index && p.Peer != j.Spec.Origin && j.Pins[i] != "" && j.Reports[i].State != "left" && p.Role != "" {
			pending = append(pending, i)
		}
	}
	if len(pending) == 0 {
		return false
	}
	if b.state.Unconfirmed == nil {
		b.state.Unconfirmed = make(map[string][]int)
	}
	b.state.Unconfirmed[j.Spec.ID] = pending
	return true
}

func (s *station) deliverFinal(id string) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[id]
	if j == nil || j.Spec.Origin != s.host.Node || !j.terminal() || j.OriginPin != "" {
		b.Unlock()
		return
	}
	last := coopCopy(j)
	pending := slices.Clone(b.state.Unconfirmed[id])
	b.Unlock()
	message := coopWire{ID: id, Action: "stop"}
	// Known is otherwise unused on stop. Older peers reject unknown fields
	// and still need a valid stop to retire their branch.
	if last.Phase == "hung" {
		message.Known = last.Phase
	}
	if last.Phase == "done" {
		message.Action = "finish"
		message.Notes = last.Notes
	}
	for delay := time.Second; len(pending) > 0; delay = min(delay*2, time.Minute) {
		for _, i := range slices.Clone(pending) {
			if b.ctx.Err() != nil {
				return
			}
			if i < 0 || i >= len(last.Spec.Parties) || i >= len(last.Pins) || i >= len(last.Reports) || i == last.Index {
				return
			}
			peer, pin := last.Spec.Parties[i].Peer, last.Pins[i]
			// Never transfer the old collaboration to a newly paired identity.
			if epoch := s.coopEpoch(peer); epoch == pin && pin != "" {
				call, cancel := context.WithTimeout(b.ctx, 4*time.Second)
				var ack coopReport
				out := message
				if last.Reports[i].SharedView && out.Action == "finish" {
					out.NoteBy = last.authorsFor(last.Spec)
					out.PeerStates = last.publicStates()
				}
				err := s.coopCall(call, peer, pin, "control", out, &ack)
				cancel()
				if err != nil && !(errors.Is(err, c.ErrDenied) && last.Reports[i].State == "") {
					continue
				}
			} else if epoch == "" {
				continue
			}
			pending = slices.DeleteFunc(pending, func(k int) bool { return k == i })
			b.Lock()
			if len(pending) == 0 {
				delete(b.state.Unconfirmed, id)
			} else {
				b.state.Unconfirmed[id] = slices.Clone(pending)
			}
			// A lost checkpoint merely repeats an idempotent control on restart.
			_ = b.save()
			b.Unlock()
		}
		if len(pending) == 0 {
			return
		}
		select {
		case <-b.ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
