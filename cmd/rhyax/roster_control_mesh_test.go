//go:build mesh && netaudit

package main

import (
	"slices"
	"testing"
	"time"
)

// This exact fixture runs on both revisions. Assert pairing and report
// observed candidates rather than treating the baseline as a failing build.
func TestIssue33RosterComparison(t *testing.T) {
	a, b, d := planNode(t, "a", offline{}), planNode(t, "b", offline{}), planNode(t, "c", offline{})
	grantPlan(t, a, b, "writer")
	grantPlan(t, a, d, "editor")
	for _, p := range []*station{b, d} {
		mustPlan(t, a.link.refresh(t.Context(), p.host.Node))
	}
	l := a.link.(*meshLink)
	l.pool.mu.Lock()
	l.pool.history[b.host.Node].retry = time.Now().Add(15 * time.Second)
	l.pool.mu.Unlock()
	seen := false
	for _, p := range l.localPeers().Peers {
		if p.Node == b.host.Node && p.Online && p.Tier == "cooldown" {
			seen = true
		}
	}
	if !seen {
		t.Fatal("fixture lost cooling peer")
	}
	v := &voyage{view: planProgress{ID: "roster", Goal: "本机完成，云电脑验收，云服务器部署"}}
	var ids []string
	for _, p := range a.knownPlan(t.Context(), v) {
		ids = append(ids, p.Node)
	}
	slices.Sort(ids)
	t.Logf("coordinator=lab/a authenticated-but-cooling=lab/b candidates=%v", ids)
	if !slices.Contains(ids, d.host.Node) {
		t.Fatal("missing ordinary peer")
	}
}
