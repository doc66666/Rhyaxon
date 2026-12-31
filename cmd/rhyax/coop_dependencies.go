package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Branch numbers are the dependency graph already committed at acceptance.
// An upstream receipt authorizes no other branch or later revision.
func (j *coopJob) dependencyFiles(i int) map[int][]string {
	var result map[int][]string
	if i < 0 || i >= len(j.Spec.Parties) || j.Spec.Project {
		return nil
	}
	for _, k := range j.Spec.Parties[i].Depends {
		if k < 0 || k >= len(j.Reports) {
			continue
		}
		r := j.Reports[k]
		if r.State != "done" || r.Version != len(j.Notes) || len(r.Outputs) == 0 {
			continue
		}
		if result == nil {
			result = map[int][]string{}
		}
		result[k] = slices.Clone(r.Outputs)
	}
	return result
}
func validDependencies(allowed []int, entries map[int][]string) bool {
	for k, hs := range entries {
		if !slices.Contains(allowed, k) {
			return false
		}
		for _, h := range hs {
			if !validOutputKey(h) {
				return false
			}
		}
	}
	return true
}
func validInheritance(spec coopSpec, keys []string) bool {
	if len(keys) == 0 {
		return true
	}
	if spec.Round < 2 || spec.Project {
		return false
	}
	seen := make(map[string]bool, len(keys))
	for _, h := range keys {
		if !validOutputKey(h) || seen[h] {
			return false
		}
		seen[h] = true
	}
	return true
}

func (j *coopJob) canReceiveDependency(peer, pin, hash string) bool {
	if j.terminal() || !j.Bound || j.Spec.Project || j.OriginPin != "" || !validOutputKey(hash) {
		return false
	}
	i := slices.IndexFunc(j.Spec.Parties, func(p coopParty) bool { return p.Peer == peer })
	if i < 0 || i >= len(j.Pins) || i >= len(j.Reports) || !j.currentWriter(i, peer, pin) {
		return false
	}
	if j.Spec.Round > 1 && slices.Contains(j.Inherited, hash) {
		return true
	}
	for _, hs := range j.dependencyFiles(i) {
		if slices.Contains(hs, hash) {
			return true
		}
	}
	return false
}
func (s *station) offerDependency(ctx context.Context, peer, pin string, m coopWire) (any, error) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[m.ID]
	allowed := j != nil && j.Spec.Origin == s.host.Node && j.canReceiveDependency(peer, pin, m.Known)
	b.Unlock()
	if !allowed {
		return nil, c.ErrDenied
	}
	raw, err := s.output(m.ID, m.Known)
	if err != nil {
		return nil, err
	}
	sh, err := s.host.ShareBranch(ctx, peer, raw)
	if err != nil {
		return nil, err
	}
	return s.grantBundle(j, peer, pin, sh)
}

// Temporary loss of a link must not terminate or restart an executing
// branch. Keep the transfer cursor and let task cancellation end the wait.
func awaitDependency(ctx context.Context, fetch func() error) error {
	for delay := time.Second; ; delay = min(2*delay, 30*time.Second) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := fetch()
		if !errors.Is(err, c.ErrOffline) && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// Stage the verified originals before releasing the local DAG. The ordinary
// Axon handoff code then imports them on the actual executing device.
func (s *station) coopDependencies(ctx context.Context, id string, index int) (map[string]bridge.Delivery, error) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[id]
	if j == nil || j.terminal() || j.Index != index || index < 0 || index >= len(j.Spec.Parties) {
		b.Unlock()
		return nil, c.ErrConflict
	}
	peer, pin := j.Spec.Origin, j.OriginPin
	items := j.Dependencies
	if peer == s.host.Node {
		items = j.dependencyFiles(index)
	}
	deps := j.Spec.Parties[index].Depends
	inherited := j.Inherited
	valid := validInheritance(j.Spec, inherited) && validDependencies(deps, items)
	b.Unlock()
	if !valid {
		return nil, c.ErrDenied
	}
	var staged map[string]bridge.Delivery
	type group struct {
		prefix string
		keys   []string
	}
	groups := []group{{"previous", inherited}}
	for _, k := range deps {
		groups = append(groups, group{fmt.Sprintf("branch-%d", k+1), items[k]})
	}
	for _, bundle := range groups {
		for n, h := range bundle.keys {
			var raw []byte
			var err error
			if peer == s.host.Node {
				raw, err = s.output(id, h)
			} else {
				var sh bridge.Share
				if err = awaitDependency(ctx, func() error {
					return s.coopCall(ctx, peer, pin, "bundle", coopWire{ID: id, Action: "dependency", Known: h}, &sh)
				}); err != nil {
					return nil, err
				}
				if !sh.Branch || sh.Kind != "file" || sh.Peer != s.host.Node || sh.Artifact == nil || sh.Artifact.SHA256 != h || s.coopEpoch(peer) != pin {
					return nil, c.ErrDenied
				}
				err = awaitDependency(ctx, func() error {
					if s.coopEpoch(peer) != pin {
						return c.ErrDenied
					}
					var recvErr error
					raw, recvErr = s.receiveBundle(ctx, peer, &sh)
					return recvErr
				})
				if s.coopEpoch(peer) != pin {
					return nil, c.ErrDenied
				}
				if err == nil {
					_ = s.coopCall(ctx, peer, pin, "received", coopWire{ID: id, Action: sh.ID}, nil)
				}
			}
			if err != nil {
				return nil, err
			}
			files, err := checkOutput(raw, h)
			if err != nil {
				return nil, err
			}
			run, err := s.engine.NewStepRun("files")
			if err != nil {
				return nil, err
			}
			err = run.Import("", raw, h)
			dir := run.Space.Path()
			run.Space.Close()
			if err != nil {
				return nil, err
			}
			if staged == nil {
				staged = map[string]bridge.Delivery{}
			}
			staged[fmt.Sprintf("%s-%d", bundle.prefix, n+1)] = bridge.Delivery{Kind: "files", Folder: dir, Digest: h, Files: files.Names()}
		}
	}
	return staged, nil
}
