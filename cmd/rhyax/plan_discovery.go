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
)

const discoveryPrompt = `你是司南，按用户目标选择要查找的工作能力。你尚未看到设备。catalog 是本机支持的标准能力，不代表网络中存在对应资源。只查找仍需取得的资料和需要执行的工作，具体项已覆盖的工作不用重复选择通用项。只输出 JSON {"needs":["标准标识"]}，至多 8 项，无法对应时返回空数组。`

var errAwaitAccess = errors.New("未找到获准执行的设备")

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
		steps = append(steps, "请核对并独立配对 "+strings.Join(pair, "、"))
	}
	if len(approve) > 0 {
		steps = append(steps, "请检查 "+strings.Join(approve, "、")+" 的资源及空闲状态")
	}
	v.mu.Lock()
	v.recovery.Search = search
	v.mu.Unlock()
	return fmt.Errorf("%w。%s。由目标设备授权一次文本计划后，点击「核验并继续」。", errAwaitAccess, strings.Join(steps, "；"))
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
	ids := bridge.SearchLabels(result.Needs)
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

// Labels are search hints. An equipment or document request additionally
// needs an actual resource in the plan grant, independent of role text.
func supportsNeed(r c.Resources, id string) bool {
	if !bridge.HasCapabilities(r, []string{id}) {
		return false
	}
	switch id {
	case "sensor.temperature":
		return slices.ContainsFunc(r.Devices, func(d c.Peripheral) bool { return d.Kind == id && d.Online && !d.Busy && !d.ViewOnly })
	case "document.lookup", "warehouse.intake.rules", "warehouse.lot", "transport.rates":
		return r.Material != ""
	}
	return true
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
	ids := search.Needs
	v.unmatched = nil
	names := bridge.CapabilityCatalog()
	var summary []string
	for _, id := range ids {
		summary = append(summary, names[id])
	}
	v.mark("", "", "planning", "正在查找 "+strings.Join(summary, "、"))
	var roster []candidate
	covered := func(id string) bool {
		return slices.ContainsFunc(roster, func(p candidate) bool { return supportsNeed(p.Resources, id) })
	}
	// Collect the whole batch before dialing any issuer. Otherwise each
	// newly warmed leaf can displace a relay needed by the next lookup.
	for _, cold := range []bool{false, true} {
		if cold && (len(roster) > 0 || len(search.Targets) > 0) {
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
		for _, id := range lookups {
			if covered(id) {
				continue
			}
			res, err := s.link.lookup(ctx, searchSpec{Kind: "plan", Tags: []string{id}, Limit: 2, automatic: true, localOnly: cold})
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
		for _, p := range s.available(ctx, v.view.ID, pins) {
			if p.project || p.Subject != s.host.Owner || p.Slots <= 0 || s.link.Pin(p.Node) != p.Fingerprint {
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
		if len(search.Targets) > 0 {
			return nil, s.waitForAccess(v, search)
		}
		return nil, fmt.Errorf("未找到已配对、空闲且获准处理「%s」的设备，请核对资源和授权。", strings.Join(summary, "、"))
	}
	if len(v.unmatched) > 0 {
		v.mark("", "", "planning", "未命中 "+strings.Join(v.unmatched, "、")+"，由司南判断是否缺少必要资料")
	}
	// Freeze only the verified scope. Recovery and amendments must reuse it.
	v.mu.Lock()
	defer v.mu.Unlock()
	v.recovery.Search = nil
	for _, p := range roster {
		v.recovery.Pins[p.Node] = p.Fingerprint
		v.recovery.Grants[p.Node] = p.grant
	}
	v.markLocked("", "", "planning", fmt.Sprintf("已核验 %d 台设备的任务授权", len(roster)))
	return roster, nil
}
