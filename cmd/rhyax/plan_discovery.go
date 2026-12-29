package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

const discoveryPrompt = `你是司南，按用户目标选择要查找的工作能力。你尚未看到设备。catalog 是本机支持的标准能力，不代表网络中存在对应资源。只查找仍需取得的资料和需要执行的工作，具体项已覆盖的工作不用重复选择通用项。只输出 JSON {"needs":["标准标识"]}，至多 8 项，无法对应时返回空数组。`

var errAwaitAccess = errors.New("暂时没有可用的执行设备")

// Before the first assignment, keep only the requested capabilities and
// suggested names. No address, key, grant or remote directory is imported.
type pendingSearch struct {
	Needs   []string
	Targets map[string][]string
}

func (q *pendingSearch) valid(local string) bool {
	if q == nil || len(q.Needs) == 0 || len(q.Needs) > 8 || len(q.Targets) == 0 || len(q.Targets) > 16 {
		return false
	}
	catalog := bridge.CapabilityCatalog()
	for _, id := range q.Needs {
		if catalog[id] == "" {
			return false
		}
	}
	owner, _, _ := strings.Cut(local, "/")
	for peer, ids := range q.Targets {
		subject, name, ok := strings.Cut(peer, "/")
		if !ok || subject != owner || peer == local || name == "" || len(name) > 128 ||
			strings.ContainsAny(name, "/\r\n\t") || len(ids) == 0 || len(ids) > len(q.Needs) {
			return false
		}
		for _, id := range ids {
			if !slices.Contains(q.Needs, id) {
				return false
			}
		}
	}
	return true
}

func (s *station) waitForAccess(v *voyage, search *pendingSearch) error {
	if !search.valid(s.host.Node) {
		return c.ErrDenied
	}
	var pair, approve []string
	for node := range search.Targets {
		if s.link.Pin(node) == "" {
			pair = append(pair, node)
		} else {
			approve = append(approve, node)
		}
	}
	slices.Sort(pair)
	slices.Sort(approve)
	var steps []string
	if len(pair) > 0 {
		steps = append(steps, "请检查设备是否在线并已加入同一子网")
	}
	if len(approve) > 0 {
		steps = append(steps, "请检查设备的模型、资源及空闲状态")
	}
	v.mu.Lock()
	v.recovery.Search = search
	v.mu.Unlock()
	return fmt.Errorf("%w。%s。就绪后点击「继续」。", errAwaitAccess, strings.Join(steps, "；"))
}

// The lookup lane gets a static vocabulary, no paired identities, profiles
// or previous task context. Never forward model-generated free text.
func (s *station) planNeeds(ctx context.Context, goal string) ([]string, error) {
	catalog := bridge.CapabilityCatalog()
	input, _ := json.Marshal(map[string]any{"goal": goal, "catalog": catalog})
	lane := s.engine.NewPlanLane()
	defer lane.Close()
	ch, err := lane.Start(ctx, "discovery", discoveryPrompt, string(input))
	if err != nil {
		return nil, err
	}
	var result struct {
		Needs []string `json:"needs"`
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case response := <-ch:
		if response.Err != nil {
			return nil, response.Err
		}
		if decodeLocal([]byte(response.Text), &result) != nil || len(result.Needs) > 8 {
			return nil, c.ErrInvalid
		}
	}
	return planSearchIDs(result.Needs)
}

func planSearchIDs(needs []string) ([]string, error) {
	if len(needs) > 8 {
		return nil, c.ErrInvalid
	}
	catalog := bridge.CapabilityCatalog()
	ids := bridge.SearchLabels(needs)
	if len(ids) == 0 {
		return nil, errors.New("暂时无法识别所需能力，请补充工作内容或手动选择设备。")
	}
	for _, id := range ids {
		if catalog[id] == "" {
			return nil, errors.New("未识别的能力，未向网络发出查询。请手动选择设备。")
		}
	}
	return ids, nil
}

func documentCapability(id string) bool {
	switch id {
	case "document.lookup", "warehouse.intake.rules", "warehouse.lot", "transport.rates", "directory.contacts", "data.spreadsheet", "data.sql":
		return true
	}
	return false
}

// A detail request can only inspect one already visible grant. Recheck it
// with the issuer so a revoked or replaced share cannot supply new hints.
func (s *station) planDetails(ctx context.Context, id string, pinned candidate) (string, error) {
	if pinned.Node == "" || pinned.grant == "" || pinned.Fingerprint == "" {
		return "", c.ErrDenied
	}
	for _, p := range s.availableFor(ctx, id, map[string]string{pinned.Node: pinned.Fingerprint}, pinned.project) {
		if p.grant == pinned.grant && p.Fingerprint == pinned.Fingerprint && p.project == pinned.project {
			out, err := json.Marshal(map[string]any{"node": p.Node, "tools": p.MCP, "skills": p.Skills})
			return string(out), err
		}
	}
	return "", c.ErrDenied
}

// A pinned roster only supports details. Discovery still accepts capability
// IDs alone, never a task description or a free-form query.
func (s *station) planLookup(v *voyage, discover bool, granted map[string]candidate, accept func([]candidate, error) ([]c.Resources, error)) *rhyax.ExternalTool {
	desc := "需辨别用途时，填 node 查一台候选设备的工具和技能摘要。"
	params := json.RawMessage(`{"type":"object","properties":{"node":{"type":"string"}},"required":["node"],"additionalProperties":false}`)
	if discover {
		catalog, _ := json.Marshal(bridge.CapabilityCatalog())
		desc += "缺设备时改填 needs，按能力查找。" + string(catalog)
		params = json.RawMessage(`{"type":"object","properties":{"node":{"type":"string"},"needs":{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":8}},"additionalProperties":false}`)
	}
	seen := map[string]bool{}
	return &rhyax.ExternalTool{Name: "find_nodes", Description: desc, Parameters: params,
		Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
			var q struct {
				Node  string   `json:"node"`
				Needs []string `json:"needs"`
			}
			if decodeLocal(raw, &q) != nil || (q.Node != "") == (len(q.Needs) > 0) {
				return "", c.ErrInvalid
			}
			if q.Node != "" {
				return s.planDetails(ctx, v.view.ID, granted[q.Node])
			}
			if !discover {
				return "", c.ErrDenied
			}
			ids, err := planSearchIDs(q.Needs)
			if err != nil {
				return "", err
			}
			ids = slices.DeleteFunc(ids, func(id string) bool { return seen[id] })
			if len(ids) == 0 {
				return "已查询，沿用已有结果。", nil
			}
			if len(seen)+len(ids) > 8 {
				return "", c.ErrInvalid
			}
			for _, id := range ids {
				seen[id] = true
			}
			found, err := s.lookupPlan(ctx, v, &pendingSearch{Needs: ids, Targets: map[string][]string{}}, false)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			rows, err := accept(found, err)
			if err != nil {
				return "", err
			}
			out, err := json.Marshal(map[string]any{"devices": planningDevices(rows), "unmatched": v.unmatched})
			return string(out), err
		},
	}
}

// Labels are search hints. An equipment or document request additionally
// needs an actual resource in the plan grant, independent of role text.
func supportsNeed(r c.Resources, id string) bool {
	if !bridge.HasCapabilities(r, []string{id}) {
		return false
	}
	switch id {
	case "sensor.temperature", bridge.GPUTemperature:
		return bridge.HasDevice(r.Devices, id)
	}
	return !documentCapability(id) || r.Material != "" || slices.ContainsFunc(r.MCP, func(h c.ToolHint) bool { return h.Capability == id })
}

func (s *station) discoverPlan(ctx context.Context, v *voyage) ([]candidate, error) {
	search := v.recovery.Search
	resuming := search != nil
	if !resuming {
		ids, err := s.planNeeds(ctx, v.view.Goal)
		if err != nil {
			return nil, err
		}
		search = &pendingSearch{Needs: ids, Targets: map[string][]string{}}
	}
	return s.lookupPlan(ctx, v, search, resuming)
}

func (s *station) lookupPlan(ctx context.Context, v *voyage, search *pendingSearch, resuming bool) ([]candidate, error) {
	ids := search.Needs
	v.unmatched = nil
	names := bridge.CapabilityCatalog()
	var summary []string
	for _, id := range ids {
		summary = append(summary, names[id])
	}
	v.mark("", "", "planning", "正在查找 "+strings.Join(summary, "、"))
	var roster []candidate
	if s.engine != nil && slices.ContainsFunc(ids, func(id string) bool { return supportsNeed(s.localResources(), id) }) {
		if local, ok := s.localWorker(ctx, v.view.ID); ok {
			roster = append(roster, local)
		}
	}
	covered := func(id string) bool {
		return slices.ContainsFunc(roster, func(p candidate) bool { return supportsNeed(p.Resources, id) })
	}
	// Collect the whole batch before dialing any issuer. Otherwise each
	// newly warmed leaf can displace a relay needed by the next lookup.
	checked := map[string]bool{}
	for _, cold := range []bool{false, true} {
		if cold && resuming {
			break
		}
		pins := map[string]string{}
		queries := map[string][]string{}
		lookups := ids
		if resuming {
			// An explicit continuation checks only independently paired
			// targets. Never re-broadcast the query or infer intent twice.
			lookups = nil
			for node, needs := range search.Targets {
				peer, ok := s.link.Identity(node)
				if ok && peer.Subject == s.host.Owner && peer.Node == node {
					pins[node] = s.link.Pin(node)
					queries[node] = needs
				}
			}
		}
		// All missing capabilities share a single bounded pass over unknown
		// paired devices. A hit for one capability cannot hide the others.
		if cold {
			var missing []string
			for _, id := range ids {
				if !covered(id) {
					missing = append(missing, id)
				}
			}
			if len(missing) == 0 || len(roster) >= 16 {
				break
			}
			for _, p := range s.link.localPeers().Peers {
				if checked[p.Node] || p.Subject != s.host.Owner || !p.Online && p.Tier == "cooldown" || p.Online && len(p.Shares) > 0 {
					continue
				}
				if pin := s.link.Pin(p.Node); pin != "" {
					pins[p.Node], queries[p.Node] = pin, missing
				}
				if len(pins) >= min(maxHints, 16-len(roster)) {
					break
				}
			}
			lookups = nil
		}
		for _, id := range lookups {
			if covered(id) {
				continue
			}
			res, err := s.link.lookup(ctx, searchSpec{Kind: "plan", Tags: []string{id}, Limit: 2, automatic: true})
			if err != nil {
				return nil, err
			}
			for _, h := range res.Hints {
				if h.Expires <= time.Now().UnixMilli() || slices.ContainsFunc(roster, func(p candidate) bool { return p.Node == h.Node }) {
					continue
				}
				if h.Status == "needs_pairing" || h.Status == "needs_grant" {
					search.Targets[h.Node] = append(search.Targets[h.Node], id)
					if h.Status == "needs_pairing" {
						continue
					}
				}
				peer, ok := s.link.Identity(h.Node)
				if !ok || peer.Subject != s.host.Owner || peer.Node != h.Node {
					continue
				}
				if pin := s.link.Pin(h.Node); pin != "" {
					pins[h.Node] = pin
					queries[h.Node] = append(queries[h.Node], id)
				}
			}
		}
		for node := range pins {
			checked[node] = true
		}
		for _, p := range s.available(ctx, v.view.ID, pins) {
			if p.project || p.Subject != s.host.Owner || p.Slots <= 0 && !p.Queueable || s.link.Pin(p.Node) != p.Fingerprint {
				continue
			}
			if slices.ContainsFunc(queries[p.Node], func(id string) bool { return supportsNeed(p.Resources, id) }) {
				roster = append(roster, p)
			}
		}
	}
	for _, id := range ids {
		if !covered(id) {
			v.unmatched = append(v.unmatched, names[id])
		}
	}
	if len(roster) == 0 {
		// A pairing checkpoint is valid only before any candidate is
		// admitted. A miss in a later lookup must not replace that scope.
		if len(search.Targets) > 0 && len(v.recovery.Pins) == 0 {
			return nil, s.waitForAccess(v, search)
		}
		if len(v.recovery.Pins) > 0 {
			return []candidate{}, nil
		}
		return nil, fmt.Errorf("没有空闲设备可以处理「%s」，请检查设备状态与资源。", strings.Join(summary, "、"))
	}
	if len(v.unmatched) > 0 {
		v.mark("", "", "planning", "未命中 "+strings.Join(v.unmatched, "、")+"，由司南判断是否缺少必要资料")
	}
	return roster, nil
}

// Only consider a bounded set of recently online, same-owner neighbours
// with a fresh plan grant. Revalidate those grants before exposing profiles.
func (s *station) knownPlan(ctx context.Context, v *voyage) []candidate {
	pins := map[string]string{s.host.Node: s.fingerprint}
	for id := range v.targets {
		pins[id] = s.planPin(id)
	}
	for _, p := range s.link.localPeers().Peers {
		if !p.Online || p.Subject != s.host.Owner {
			continue
		}
		for _, g := range p.Shares {
			if g.Kind == "plan" && !g.Project && g.Peer == s.host.Node && g.Profile != nil && g.Expires.After(time.Now()) && (g.BoundTask == "" || g.BoundTask == v.view.ID) {
				pins[p.Node] = s.link.Pin(p.Node)
				break
			}
		}
		if len(pins) >= max(maxHints, v.minNodes) {
			break
		}
	}
	v.unavailable = map[string]string{}
	return slices.DeleteFunc(s.inspectCandidates(ctx, v.view.ID, pins, "plan", v.unavailable), func(p candidate) bool {
		return p.project || p.Subject != s.host.Owner || p.Slots <= 0 && !p.Queueable || p.Fingerprint != s.planPin(p.Node)
	})
}

func (v *voyage) rememberCandidates(roster []candidate) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(roster) == 0 {
		return
	}
	v.recovery.Search = nil
	for _, p := range roster {
		v.recovery.Pins[p.Node] = p.Fingerprint
		v.recovery.Grants[p.Node] = p.grant
		v.recovery.Direct[p.Node] = p.PeerReads
	}
	v.markLocked("", "", "planning", fmt.Sprintf("已找到 %d 台可用设备", len(roster)))
}
