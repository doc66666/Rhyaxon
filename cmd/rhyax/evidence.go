package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Convert only explicitly authorized direct dependencies to read tickets.
// Other nodes retain their original protocol. The coordinator keeps the
// committed summaries for review, but never relays the source documents.
func (s *station) prepareEvidence(ctx context.Context, v *voyage, p candidate, attempt string, w *bridge.TextWork) error {
	type item struct {
		step, node string
		rev        uint64
		pin, grant string
	}
	// The local holder already owns the committed summaries. No loopback
	// ticket or third party transfer is needed for the coordinator itself.
	if p.Node == s.host.Node && w.Swarm != nil {
		return nil
	}
	var sources []item
	v.mu.Lock()
	for _, st := range v.view.Steps {
		if raw := w.Inputs[st.ID]; raw != "" && st.Node == p.Node && p.localReceipts && w.Swarm == nil && !w.Requires.Evidence() && v.view.Applied[st.ID] > 0 {
			if w.Local == nil {
				w.Local = map[string]bridge.LocalEvidence{}
			}
			w.Local[st.ID] = bridge.LocalEvidence{Revision: v.view.Applied[st.ID], Digest: projectDigest(raw)}
			delete(w.Inputs, st.ID)
		}
		if w.Inputs[st.ID] != "" && st.Node != p.Node && v.recovery.Direct[st.Node] {
			sources = append(sources, item{st.ID, st.Node, v.view.Applied[st.ID], v.recovery.Pins[st.Node], v.recovery.Grants[st.Node]})
		}
	}
	v.mu.Unlock()
	for _, src := range sources {
		fail := func(err error) error {
			reason := "上游结果未获授权"
			if unavailable(err) {
				reason = "上游设备暂时不可达"
			} else if err == c.ErrNotFound {
				reason = "上游结果已不可用"
			}
			return waitReason("「" + src.step + "」交接给「" + p.DisplayName + "」受阻，" + reason + "。恢复后可继续原计划。")
		}
		pin := src.pin
		if pin == "" || s.planPin(src.node) != pin {
			return fail(c.ErrDenied)
		}
		raw := w.Inputs[src.step]
		d := bridge.EvidenceDelegation{Reader: bridge.ProjectReader{Task: v.view.ID, Attempt: attempt, Peer: p.Node, Pin: p.Fingerprint}, Step: src.step, Revision: src.rev, Digest: projectDigest(raw)}
		// Carry only the two public endpoints of this dependency. A reader
		// with a pinned session uses it, otherwise it can dial a read-only
		// stream scoped to the committed step and this attempt.
		var endpoint *bridge.ProjectRoute
		if src.node != s.host.Node && p.Subject == s.host.Owner && p.Node != s.host.Node && s.link.Pin(p.Node) == p.Fingerprint {
			reader, producer := s.link.projectRoute(p.Node), s.link.projectRoute(src.node)
			if len(reader.Key) > 0 && len(producer.Key) > 0 {
				d.Reader.Key = reader.Key
				endpoint = &producer
			}
		}
		g := src.grant
		var token string
		call, cancel := context.WithTimeout(ctx, max(3*time.Second, s.directoryWait(src.node)))
		var err error
		if src.node == s.host.Node {
			token, err = s.host.LocalEvidence(d)
		} else {
			err = s.host.Call(call, s.link, src.node, bridge.Share{ID: g, Task: g}, "plan.delegate", d, &token)
		}
		cancel()
		if err != nil {
			return fail(err)
		}
		if token == "" {
			return fail(c.ErrDenied)
		}
		if w.Reads == nil {
			w.Reads = map[string]bridge.EvidenceRead{}
		}
		w.Reads[src.step] = bridge.EvidenceRead{Route: endpoint, Task: v.view.ID, Attempt: attempt, Node: src.node, Pin: pin, Token: token, Digest: d.Digest, Bytes: len(raw)}
		delete(w.Inputs, src.step)
	}
	return nil
}
func (s *station) loadEvidence(ctx context.Context, issuer string, w *bridge.TextWork) error {
	if w.Inputs == nil {
		w.Inputs = map[string]string{}
	}
	for id, read := range w.Reads {
		if s.link == nil || read.Pin == "" {
			return c.ErrDenied
		}
		part := bridge.ProjectPart{Bytes: read.Bytes, Digest: read.Digest, Node: read.Node, Token: read.Token, Pin: read.Pin}
		idx := bridge.ProjectIndex{Task: read.Task, Attempt: read.Attempt, Parts: map[string]bridge.ProjectPart{"result.txt": part}}
		if pin := s.link.Pin(read.Node); pin == "" {
			owner, ok := s.link.Identity(issuer)
			if !ok || owner.Subject != s.host.Owner || owner.Audience != "own-device" || read.Route == nil || issuer == read.Node {
				return c.ErrDenied
			}
			idx.Routes = map[string]bridge.ProjectRoute{read.Node: *read.Route}
		} else if pin != read.Pin {
			return c.ErrDenied
		}
		text, err := s.pullProject(ctx, issuer, &idx, "result.txt", nil)
		if err != nil {
			return err
		}
		w.Inputs[id] = text
	}
	w.Reads = nil
	return ctx.Err()
}

// A material step is a lookup, not an extra autonomous analysis. Return
// only the matching passages and citations, keeping full documents local.
func (s *station) readMaterial(ctx context.Context, w bridge.TextWork) (string, error) {
	if w.Requires.Material == "" || s.localResources().Material != w.Requires.Material {
		return "", c.ErrDenied
	}
	text := strings.TrimSpace(w.Instruction + " " + w.Feedback + " " + strings.Join(w.Changes, " "))
	sources, err := s.guideMatches(ctx, text, true)
	if err != nil {
		return "", err
	}
	type hit struct {
		Source  string `json:"source"`
		Excerpt string `json:"excerpt"`
	}
	var hits []hit
	for _, src := range sources {
		hits = append(hits, hit{src.Source, src.Excerpt})
	}
	if len(hits) == 0 {
		return "BLOCKED: 获准资料中未找到匹配的引用，请核对检索主题和版本。", nil
	}
	raw, err := json.Marshal(struct {
		Material string `json:"material"`
		Matches  any    `json:"matches"`
	}{w.Requires.Material, hits})
	if err != nil || len(raw) > 32<<10 || workspace.Redact(string(raw)) != string(raw) {
		return "", c.ErrInvalid
	}
	return string(raw), ctx.Err()
}
