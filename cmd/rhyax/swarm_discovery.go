package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
)

func (v *voyage) swarmGrant(node string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.recovery.Grants[node]
}

// The holder asks only for standard capabilities. The origin sends directory
// queries on its own authenticated links, never a goal or an execution grant.
// A resumed decision must refer to exactly the original accepted candidates.
func (s *station) findSwarmPeers(ctx context.Context, v *voyage, j swarmJob, needs []string, exactOnly bool) ([]string, error) {
	v.mu.Lock()
	ledger := v.recovery.Swarm
	if prior, ok := ledger.Found[j.id]; ok {
		v.mu.Unlock()
		return prior, nil
	}
	v.mu.Unlock()
	pins := map[string]string{}
	add := func(id string) {
		if id == j.node || len(pins) >= maxHints {
			return
		}
		user, ok := s.link.Identity(id)
		if !ok || user.Subject != s.host.Owner || user.Node != id {
			return
		}
		if pin := s.link.Pin(id); pin != "" {
			pins[id] = pin
		}
	}
	if j.node != s.host.Node && !s.ownWorkPaused() {
		pins[s.host.Node] = s.fingerprint
	}
	for _, key := range bridge.SearchLabels(needs) {
		res, err := s.link.lookup(ctx, searchSpec{Kind: "swarm", Tags: []string{key}, Limit: 2, automatic: true})
		if err != nil {
			return nil, err
		}
		for _, h := range res.Hints {
			if h.Status != "needs_pairing" && time.Now().UnixMilli() < h.Expires {
				add(h.Node)
			}
		}
	}
	var options []string
	covered := map[string]bool{}
	verify := func(targets map[string]string) {
		for _, p := range s.availableKind(ctx, v.view.ID, targets, "swarm") {
			if !p.PeerReads || p.project || p.Subject != s.host.Owner || p.Slots <= 0 && !p.Queueable || s.planPin(p.Node) != p.Fingerprint {
				continue
			}
			var matches []string
			for _, key := range needs {
				if supportsNeed(p.Resources, key) {
					matches = append(matches, key)
				}
			}
			if len(matches) == 0 {
				continue
			}
			v.mu.Lock()
			old := v.recovery.Grants[p.Node]
			ok := old == "" || (old == p.grant && v.recovery.Pins[p.Node] == p.Fingerprint)
			if ok {
				v.recovery.Pins[p.Node] = p.Fingerprint
				v.recovery.Grants[p.Node] = p.grant
				v.recovery.Direct[p.Node] = true
			}
			v.mu.Unlock()
			if ok {
				v.assignedProfile(p)
				options = append(options, p.Node)
				for _, key := range matches {
					covered[key] = true
				}
			}
		}
	}
	verify(pins)
	// A specific document role can miss an authorized collection under
	// another name. Offer generic collection headers once, never an inferred
	// document, and leave the choice and the actual read to the holder.
	if !exactOnly && !slices.Contains(needs, "document.lookup") && len(pins) < maxHints && slices.ContainsFunc(needs, func(id string) bool {
		return !covered[id] && documentCapability(id)
	}) {
		res, err := s.link.lookup(ctx, searchSpec{Kind: "swarm", Tags: []string{"document.lookup"}, Limit: 2, automatic: true})
		if err != nil {
			return nil, err
		}
		extra := map[string]string{}
		for _, h := range res.Hints {
			if h.Status == "needs_pairing" || time.Now().UnixMilli() >= h.Expires || slices.Contains(options, h.Node) {
				continue
			}
			add(h.Node)
			if pin := pins[h.Node]; pin != "" {
				extra[h.Node] = pin
			}
		}
		needs = append(slices.Clone(needs), "document.lookup")
		if len(extra) > 0 {
			verify(extra)
		}
	}
	if len(pins) < maxHints && slices.ContainsFunc(needs, func(key string) bool { return !covered[key] }) {
		cold := map[string]string{}
		for _, p := range s.link.localPeers().Peers {
			if p.Tier == "cooldown" || p.Online && len(p.Shares) > 0 || pins[p.Node] != "" {
				continue
			}
			add(p.Node)
			if pin := pins[p.Node]; pin != "" {
				cold[p.Node] = pin
			}
			if len(pins) >= maxHints {
				break
			}
		}
		if len(cold) > 0 {
			verify(cold)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if ledger.Found == nil {
		ledger.Found = map[string][]string{}
	}
	ledger.Found[j.id] = options
	v.markLocked(j.id, j.node, "completed", fmt.Sprintf("按需发现 %d 台可协作设备", len(options)))
	return options, v.saveLocked()
}

var errSwarmMiss = errors.New("未取得结果")

type swarmRead struct {
	done   chan struct{}
	result swarmResult
}

// Share an identical immutable document read between branches of one task.
// Live measurements, writes and natural-language decisions never coalesce.
// Each consumer still obtains its own short-lived read authorization.
func (s *station) swarmBranch(ctx context.Context, v *voyage, sub swarmJob, ask swarmRequest) swarmResult {
	v.mu.Lock()
	ledger := v.recovery.Swarm
	if msg := ledger.Missed[sub.id]; msg != "" {
		v.mu.Unlock()
		return swarmResult{id: sub.id, err: fmt.Errorf("%w：%s", errSwarmMiss, msg)}
	}
	var key string
	var flight *swarmRead
	if ask.Kind == "consult" && ask.Requires.Material != "" {
		buf, _ := json.Marshal([]any{v.view.Revision, ask.Node, v.recovery.Grants[ask.Node], ask.Requires, lookupKey(ask).query})
		key = projectDigest(string(buf))
		if source := ledger.Reads[key]; source != "" {
			if raw := v.view.Partial[source]; raw != "" {
				v.mu.Unlock()
				return swarmResult{id: source, text: raw}
			}
			// A different sibling can reach this join first after a restart.
			// Resolve the original operation instead of dispatching a new read.
			for _, st := range v.view.Steps {
				if st.ID == source {
					sub.id, sub.deps = source, st.Depends
					break
				}
			}
		} else {
			if ledger.Reads == nil {
				ledger.Reads = map[string]string{}
			}
			ledger.Reads[key] = sub.id
		}
		if running := v.swarmReads[key]; running != nil {
			v.mu.Unlock()
			select {
			case <-running.done:
				return running.result
			case <-ctx.Done():
				return swarmResult{id: sub.id, err: ctx.Err()}
			}
		}
		if v.swarmReads == nil {
			v.swarmReads = map[string]*swarmRead{}
		}
		flight = &swarmRead{done: make(chan struct{})}
		v.swarmReads[key] = flight
	}
	v.mu.Unlock()
	result := s.swarmWork(ctx, v, sub)
	v.mu.Lock()
	defer v.mu.Unlock()
	// A rejection before work was started cannot hide an uncertain receipt.
	// Keep accepted operations on the original reconciliation path.
	if result.err != nil && errors.Is(result.err, errAwaitPeer) && v.view.Required[sub.id] == 0 && ctx.Err() == nil {
		if ledger.Missed == nil {
			ledger.Missed = map[string]string{}
		}
		msg := ask.Node + " 未接单，设备忙碌、离线或授权失效"
		ledger.Missed[sub.id] = msg
		v.markLocked("", "", "running", msg)
		result.err = fmt.Errorf("%w：%s", errSwarmMiss, msg)
	}
	if flight != nil {
		if result.err != nil && v.view.Required[sub.id] == 0 {
			delete(ledger.Reads, key)
		}
		flight.result = result
		delete(v.swarmReads, key)
		close(flight.done)
	}
	return result
}

// Offers are learned through the existing sparse directory. This is an
// identity check, not a capability search or a new long-lived network edge.
func (s *station) swarmTargets(ctx context.Context, v *voyage, j *swarmJob, requested []string) error {
	if j.kind != "worker" || !v.recovery.Swarm.Auto || v.view.Parent != "" || !managedOwner(s.host.Owner) {
		return nil
	}
	pins := map[string]string{}
	if requested == nil {
		for _, p := range s.link.localPeers().Peers {
			if p.Node != j.node && p.Tier != "cooldown" && s.offersExecution(p, "swarm") {
				requested = append(requested, p.Node)
			}
		}
		if j.node != s.host.Node && !s.ownWorkPaused() {
			requested = append(requested, s.host.Node)
		}
	}
	for _, id := range requested {
		if id == "" || id == j.node || slices.Contains(j.options, id) {
			continue
		}
		if id != s.host.Node {
			user, ok := s.link.Identity(id)
			if !ok || user.Subject != s.host.Owner || user.Node != id {
				continue
			}
		}
		if pin := s.planPin(id); pin != "" {
			pins[id] = pin
		}
	}
	if len(pins) == 0 {
		return nil
	}
	for _, p := range s.availableKind(ctx, v.view.ID, pins, "swarm") {
		if !p.PeerReads || p.project || p.Subject != s.host.Owner || p.Slots <= 0 && !p.Queueable || p.grant == "" || p.Fingerprint == "" || p.Fingerprint != s.planPin(p.Node) || mobilePlatform(p.OS) {
			continue
		}
		v.mu.Lock()
		prior := v.recovery.Pins[p.Node]
		if (prior == "" || prior == p.Fingerprint) && v.recovery.Grants[p.Node] == "" {
			v.recovery.Pins[p.Node] = p.Fingerprint
			v.recovery.Grants[p.Node] = p.grant
			v.recovery.Direct[p.Node] = true
		}
		v.mu.Unlock()
		if (prior == "" || prior == p.Fingerprint) && v.currentOffer(p) {
			v.assignedProfile(p)
			j.options = append(j.options, p.Node)
		}
	}
	slices.Sort(j.options)
	return ctx.Err()
}
