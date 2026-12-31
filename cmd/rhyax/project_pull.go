package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func projectDigest(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

type dependencyKey struct{}
type dependencyRoute struct {
	leader, peer, pin string
	target            bridge.ProjectRoute
}

// After a coordinator restart the file grants are deliberately absent from
// disk. Re-discover only a still-live grant for the exact verified bundle.
func (s *station) recoverOrigin(ctx context.Context, node string, files rhyax.ProjectFiles) bridge.Share {
	raw, err := json.Marshal(files)
	if err != nil || len(files) == 0 {
		return bridge.Share{}
	}
	var shares []bridge.Share
	call, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if s.host.Call(call, s.link, node, bridge.Share{Task: "directory"}, "share.list", nil, &shares) != nil {
		return bridge.Share{}
	}
	digest := projectDigest(string(raw))
	for _, g := range shares {
		if g.Project && g.Kind == "file" && g.Peer == s.host.Node && g.ID != "" && g.Expires.After(time.Now()) && g.Artifact != nil && g.Artifact.SHA256 == digest && g.Artifact.Bytes == int64(len(raw)) {
			return g
		}
	}
	return bridge.Share{}
}

// Work carries only an index. The coordinator always keeps its verified
// integration copy so an offline producer cannot strand the consumer.
func (s *station) projectIndex(ctx context.Context, v *voyage, step, peer, attempt string, files rhyax.ProjectFiles) (*bridge.ProjectIndex, error) {
	reader := bridge.ProjectReader{Task: v.view.ID, Attempt: attempt, Peer: peer, Pin: v.recovery.Pins[peer]}
	type source struct {
		node  string
		share bridge.Share
		names []string
		step  string
		files rhyax.ProjectFiles
	}
	var sources []source
	v.mu.Lock()
	deps := ancestors(v.view.Steps, step)
	for _, st := range v.view.Steps {
		if deps[st.ID] && st.Node != peer && st.Node != s.host.Node && len(v.files[st.ID]) > 0 {
			sources = append(sources, source{st.Node, v.origins[st.ID], v.files[st.ID].Names(), st.ID, v.files[st.ID]})
		}
	}
	v.mu.Unlock()
	idx := &bridge.ProjectIndex{Task: reader.Task, Attempt: attempt, Parts: map[string]bridge.ProjectPart{}, ConditionalGoal: true}
	if v.recovery.Discover && len(sources) > 0 {
		reader.Key = s.link.projectRoute(peer).Key
	}
	for path, text := range files {
		idx.Parts[path] = bridge.ProjectPart{Bytes: len(text), Digest: projectDigest(text)}
	}
	for _, src := range sources {
		if src.share.ID == "" && v.view.Term > 1 && v.view.Home == s.host.Node && s.link.Pin(src.node) == "" {
			// Verified mirror from an indirect producer. Do not create a
			// new relationship just to delegate a redundant source.
			continue
		}
		if s.link.Pin(src.node) != v.recovery.Pins[src.node] {
			return nil, c.ErrDenied
		}
		// A long-running downstream task can outlive a producer's file
		// ticket. Resolve the same verified bundle as on coordinator restart.
		// An explicit denial on a live ticket still stops the transfer.
		if src.share.ID == "" || !src.share.Expires.After(time.Now()) {
			src.share = s.recoverOrigin(ctx, src.node, src.files)
			if src.share.ID == "" {
				continue
			}
			v.mu.Lock()
			if v.origins == nil {
				v.origins = map[string]bridge.Share{}
			}
			v.origins[src.step] = src.share
			v.mu.Unlock()
		}
		var ticket bridge.ProjectTicket
		t, stop := context.WithTimeout(ctx, 1500*time.Millisecond)
		err := s.host.Call(t, s.link, src.node, src.share, "project.delegate", reader, &ticket)
		stop()
		if unavailable(err) || errors.Is(err, c.ErrUnsupported) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if ticket.Token == "" || ticket.Introduce && len(reader.Key) == 0 {
			return nil, c.ErrInvalid
		}
		if ticket.Introduce {
			// An outbound-only producer can hold a common relay reservation.
			if route := s.link.projectRoute(src.node); len(route.Key) > 0 {
				if idx.Routes == nil {
					idx.Routes = map[string]bridge.ProjectRoute{}
				}
				idx.Routes[src.node] = route
			}
		}
		for _, path := range src.names {
			part := idx.Parts[path]
			part.Token, part.Pin, part.Node = ticket.Token, v.recovery.Pins[src.node], src.node
			idx.Parts[path] = part
		}
	}
	var err error
	idx.Backup, err = s.host.ExposeProject(reader, files, v.view.Goal)
	return idx, err
}

func (s *station) projectGoal(ctx context.Context, leader string, idx *bridge.ProjectIndex, cache *bridge.ProjectCache) (string, error) {
	var goal string
	var query any = idx.Attempt
	prior := cache.Brief()
	if idx.ConditionalGoal && prior != "" {
		query = bridge.GoalCheck{Attempt: idx.Attempt, Have: projectDigest(prior)}
	}
	for i := 0; ; i++ {
		call, stop := context.WithTimeout(ctx, s.directoryWait(leader))
		err := s.host.Call(call, s.link, leader, bridge.Share{ID: idx.Backup, Task: idx.Task}, "project.goal", query, &goal)
		stop()
		if unavailable(err) && idx.Standby != "" && ctx.Err() == nil {
			if buf, e := s.readMirror(ctx, leader, idx, bridge.ProjectChunk{Attempt: idx.Attempt}); e == nil {
				goal, err = string(buf), nil
			}
		}
		if err == nil {
			if goal == "" && idx.ConditionalGoal && prior != "" {
				return prior, nil
			}
			if goal == "" || len(goal) > 16000 || workspace.Redact(goal) != goal {
				return "", c.ErrInvalid
			}
			cache.RememberBrief(goal)
			return goal, nil
		}
		if !unavailable(err) || i == 3 {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(i+1) * 450 * time.Millisecond):
		}
	}
}

func unavailable(err error) bool {
	return errors.Is(err, c.ErrOffline) || errors.Is(err, context.DeadlineExceeded)
}

// A fallback may resume at a verified chunk boundary. Never retry another
// endpoint on denial, an identity mismatch or a digest error.
func (s *station) pullProject(ctx context.Context, leader string, idx *bridge.ProjectIndex, path string, cache *bridge.ProjectCache) (string, error) {
	part, ok := idx.Parts[path]
	if !ok {
		return "", c.ErrDenied
	}
	node, token := leader, idx.Backup
	var route *dependencyRoute
	if part.Node != "" && part.Token != "" {
		if pin := s.link.Pin(part.Node); pin != "" {
			if pin != part.Pin {
				return "", c.ErrDenied
			}
			node, token = part.Node, part.Token
		} else if target, ok := idx.Routes[part.Node]; ok && part.Node != leader {
			node, token = part.Node, part.Token
			route = &dependencyRoute{leader, part.Node, part.Pin, target}
		}
	}
	prior, hit := cache.Cached(path, part.Digest)
	body := make([]byte, 0, part.Bytes)
	retries := 0
	for len(body) < part.Bytes {
		q := bridge.ProjectChunk{Attempt: idx.Attempt, Path: path, Offset: len(body)}
		if hit && len(body) == 0 {
			q.Have = part.Digest
		}
		var chunk []byte
		t, stop := context.WithTimeout(ctx, s.directoryWait(node))
		if route != nil && node != leader {
			t = context.WithValue(t, dependencyKey{}, route)
		}
		err := s.host.Call(t, s.link, node, bridge.Share{ID: token, Task: idx.Task}, "project.chunk", q, &chunk)
		stop()
		if unavailable(err) && node == leader && idx.Standby != "" && ctx.Err() == nil {
			if b, e := s.readMirror(ctx, leader, idx, q); e == nil {
				chunk, err = b, nil
			}
		}
		if unavailable(err) && ctx.Err() == nil {
			if node != leader && idx.Backup != "" {
				node, token = leader, idx.Backup
				continue
			}
			if retries < 2 {
				retries++
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(time.Duration(retries) * 350 * time.Millisecond):
					continue
				}
			}
		}
		if err != nil {
			return "", err
		}
		if q.Have != "" && len(chunk) == 0 && len(prior) == part.Bytes {
			return prior, nil
		}
		if len(chunk) != min(bridge.ChunkSize, part.Bytes-len(body)) {
			return "", errSource
		}
		body = append(body, chunk...)
	}
	text := string(body)
	if projectDigest(text) != part.Digest {
		return "", errSource
	}
	cache.Remember(path, text)
	return text, nil
}
