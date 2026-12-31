//go:build android && mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Treat a card as a reference, not a grant. Resolve it against the current
// book after every foreground transition and after returning from Android SAF.
func phoneJob(ctx context.Context, s *station, q phonePeopleRequest) (any, error) {
	invalid := errors.New("本轮协作已变化，请刷新后再试")
	s.coop.Lock()
	j := s.coop.state.Jobs[q.ID]
	if j == nil || j.Spec.ID != q.ID || j.Spec.Origin != q.Origin || j.Spec.Round != q.Round {
		s.coop.Unlock()
		return nil, invalid
	}
	job := coopCopy(*j)
	s.coop.Unlock()
	own := job.Spec.Origin == s.host.Node
	now := time.Now()
	op := q.Op
	cmd := coopCommand{}
	switch op {
	case "jobFile":
		dir, f, err := s.coopPath(q.ID, q.Text)
		if err != nil || f.Hash != q.Digest {
			return nil, invalid
		}
		b, err := readCoopFile(dir, f)
		if err != nil {
			return nil, err
		}
		return phoneFileView(b, f.Hash, q.Key)
	case "fetch":
		for _, a := range job.Attachments {
			if a.Share.Artifact != nil && a.Share.ID == q.Target && a.Share.Artifact.SHA256 == q.Digest {
				return s.fetchCoop(ctx, q.ID, q.Target)
			}
		}
		return nil, invalid
	case "site":
		if !own || job.Phase != "done" || job.Build == nil || job.Build.Web == nil || (q.Text != "start" && q.Text != "stop") {
			return nil, invalid
		}
		cmd.Text = q.Text
	case "decline":
		if own || job.Phase != "invited" || job.Spec.Until <= now.UnixMilli() {
			return nil, invalid
		}
	case "pause", "resume":
		if !own || job.terminal() || (op == "resume") != (job.Paused || job.Phase == "recovering") {
			return nil, invalid
		}
	case "exit":
		if own || job.terminal() || job.Phase == "invited" {
			return nil, invalid
		}
	case "stop":
		if !own || job.terminal() {
			return nil, invalid
		}
	case "addNote":
		if !changeIDPattern.MatchString(q.Key) || (!own && !job.canAmend(job.Index)) {
			return nil, invalid
		}
		op = "add"
		cmd.Text, cmd.ChangeID = q.Text, q.Key
	case "next", "replace":
		epoch, _ := s.chatPeer(q.Peer, true)
		if !own || epoch == "" || epoch != q.Epoch {
			return nil, invalid
		}
		cmd.Parties = []coopParty{{Peer: q.Peer}}
		if op == "replace" {
			if !job.Bound || job.Phase != "running" || job.Build == nil || !job.Spec.Project || q.Target == s.host.Node {
				return nil, invalid
			}
			ok := false
			for i, p := range job.Spec.Parties {
				if p.Peer == q.Target && i < len(job.Reports) && job.replaceable(i, now) {
					ok = true
				}
			}
			if !ok {
				return nil, invalid
			}
			cmd.Text = q.Target
		} else {
			// Joint origin work requires an executor. Never volunteer the phone.
			if !job.terminal() || job.Spec.Mode != "simple" || job.Spec.Project {
				return nil, invalid
			}
			op = "start"
			cmd.Mode, cmd.Goal, cmd.Previous, cmd.Inherit = job.Spec.Mode, q.Text, q.ID, q.Inherit
		}
	default:
		return nil, invalid
	}
	payload, err := json.Marshal(cmd)
	if err != nil {
		return nil, err
	}
	return s.action(ctx, request{Op: "coop." + op, ID: q.ID, Payload: payload})
}
