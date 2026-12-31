package main

import (
	"cmp"
	"context"
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func (s *station) planPin(node string) string {
	if node == s.host.Node {
		return s.fingerprint
	}
	return s.link.Pin(node)
}
func (s *station) sendPlan(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if r.To == s.host.Node {
		return s.host.RunLocal(ctx, p, r)
	}
	return s.link.Send(ctx, p, r)
}
func (s *station) queryPlan(ctx context.Context, p c.Principal, o c.Operation) (c.Receipt, error) {
	if o.To == s.host.Node {
		return s.host.Lookup(ctx, p, o)
	}
	call, stop := context.WithTimeout(ctx, s.directoryWait(o.To))
	defer stop()
	return s.link.Query(call, p, o)
}
func (s *station) localWorker(ctx context.Context, task string) (candidate, bool) {
	return s.localCandidate(ctx, task, "plan")
}
func (s *station) localCandidate(ctx context.Context, task, kind string) (candidate, bool) {
	if s.communicationOnly() {
		return candidate{}, false
	}
	if s.engine == nil || s.ownWorkPaused() {
		return candidate{}, false
	}
	if kind == "project" {
		if s.engine.PlanRoot() == "" || s.host.Profile == nil || s.fingerprint == "" {
			return candidate{}, false
		}
		r := s.host.Profile()
		if r.Fingerprint != s.fingerprint || r.Node != s.host.Node || r.Subject != s.host.Owner {
			return candidate{}, false
		}
		r.Online = true
		r.Route = "local"
		r.Expires = time.Now().Add(s.admissionWindow(s.host.Node))
		return candidate{Resources: r, grant: localProjectGrant(s.fingerprint), project: true}, true
	}
	open := s.host.LocalPlan
	if kind == "swarm" {
		open = s.host.LocalSwarm
	}
	g, err := open(ctx, task)
	if err != nil || g.Profile == nil {
		return candidate{}, false
	}
	return candidate{Resources: *g.Profile, grant: g.ID}, true
}
func (s *station) directoryWait(node string) time.Duration {
	floor := 2500 * time.Millisecond
	if l, ok := s.link.(interface {
		controlBudget(string, string, time.Duration) time.Duration
	}); ok {
		return l.controlBudget(node, "share.list", floor)
	}
	return floor
}

// Prefer capacity, then reuse and lower delivery cost. This ranks equivalent
// choices only. It cannot authorize a node or override a named assignment.
func comparePlanBenefit(a, b candidate, st c.PlanStep) int {
	score := func(p candidate) float64 {
		value := p.linkBenefit
		switch p.Route {
		case "local":
			value += 2
		case "direct":
			value++
		case "relay":
			value--
		}
		if p.reuse != nil {
			for _, dep := range st.Depends {
				if slices.Contains(p.reuse.Steps, dep) {
					value++
				}
			}
		}
		return value
	}
	return cmp.Or(cmp.Compare(b.Slots, a.Slots), cmp.Compare(b.CPU, a.CPU), cmp.Compare(score(b), score(a)))
}

// Initial delivery includes connection establishment. Individual control
// calls are bounded separately from the durable job and its receipt.
func (s *station) admissionWindow(node string) time.Duration {
	return max(30*time.Second, 2*s.directoryWait(node))
}
