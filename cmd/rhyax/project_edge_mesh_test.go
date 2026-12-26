//go:build mesh

package main

import (
	"errors"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// The completed plan provides real committed artifacts. Re-issue read tickets
// against them without rerunning any worker or altering the measured traffic.
func checkDependencyPool(t *testing.T, leader *station, v *voyage, producer, consumer *station) {
	t.Helper()
	ctx := t.Context()
	from, to := producer.host.Node, consumer.host.Node
	raw := consumer.link.(*meteredLink).link.(*meshLink)
	if raw.Pin(from) != "" || producer.link.Pin(to) != "" {
		t.Fatal("dependency caused a permanent pairing")
	}
	state := raw.localPeers()
	if len(state.Peers) != 1 || state.Peers[0].Node != leader.host.Node {
		t.Fatal("temporary endpoint leaked into directory")
	}
	pool := raw.pool
	pool.mu.Lock()
	conn := pool.peers[from]
	pool.mu.Unlock()
	if conn == nil || conn.session == nil || conn.route == nil {
		t.Fatal("refresh lost the dependency session")
	}
	if conn.session.Relayed() != (consumer.lighthouseFile != "") || !conn.session.State().ReadOnly {
		t.Fatal("unexpected dependency route or privileges")
	}
	readerKey := leader.link.projectRoute(to).Key
	if producer.host.ResolveProjectReader(readerKey, "") != "" {
		t.Fatal("completed step still has a live read ticket")
	}
	// Bypass the client-side filter to exercise the receiver's actual mux gate.
	req := c.Request{ProtocolVersion: c.Version, Provider: "host", Capability: "share.list", CapabilityVersion: 1, From: to, To: from, TaskID: "directory", PlanVersion: 1, StepID: "view", OperationID: "list", MessageID: "list", AttemptID: "list", ExpiresAt: time.Now().Add(time.Minute)}
	if _, err := conn.session.Send(ctx, consumer.host.OwnerFor(req.TaskID), req); !errors.Is(err, c.ErrDenied) {
		t.Fatal("unexpected directory result", err)
	}
	files := v.files["make"]
	idx, err := leader.projectIndex(ctx, v, "check", to, "next", files)
	mustPlan(t, err)
	if raw.localPeers().Stats.Dials != state.Stats.Dials {
		t.Fatal("building index dialed consumer edge")
	}
	cache := &bridge.ProjectCache{}
	// Avoid counting these post-plan probes as traffic in the original plan.
	probe := &station{link: raw, host: consumer.host}
	read := func(path string) error {
		body, err := probe.pullProject(ctx, leader.host.Node, idx, path, cache)
		if err == nil && body != files[path] {
			t.Fatal("wrong contents", path)
		}
		return err
	}
	mustPlan(t, read("value.cjs"))
	mustPlan(t, read("other.md"))
	stats := raw.localPeers().Stats
	if stats.Dials != state.Stats.Dials || stats.Reused < state.Stats.Reused+2 {
		t.Fatal("connection not reused", stats)
	}
	wrong := *idx
	wrong.Task = "unrelated"
	if _, err := probe.pullProject(ctx, leader.host.Node, &wrong, "value.cjs", cache); !errors.Is(err, c.ErrDenied) {
		t.Fatal("ticket reused for unrelated task", err)
	}
	wrong = *idx
	wrong.Attempt = "old-turn"
	if _, err := probe.pullProject(ctx, leader.host.Node, &wrong, "value.cjs", cache); !errors.Is(err, c.ErrInvalid) {
		t.Fatal("ticket reused for another assignment", err)
	}
	wrong = *idx
	wrong.Parts = map[string]bridge.ProjectPart{"unlisted.md": idx.Parts["other.md"]}
	if _, err := probe.pullProject(ctx, leader.host.Node, &wrong, "unlisted.md", cache); !errors.Is(err, c.ErrDenied) {
		t.Fatal("ticket used outside the delegated files", err)
	}
	// The coordinator's fallback remains valid. Explicit denial must not use it.
	producer.host.Revoke(idx.Parts["value.cjs"].Token)
	if err := read("value.cjs"); !errors.Is(err, c.ErrDenied) {
		t.Fatal("revoked read admitted", err)
	}
	pool.reap(time.Now().Add(20 * time.Minute))
	pool.mu.Lock()
	retained := pool.peers[from] != nil
	pool.mu.Unlock()
	if retained {
		t.Fatal("idle dependency survived eviction")
	}
	if consumer.lighthouseFile != "" {
		if err := read("value.cjs"); !errors.Is(err, c.ErrDenied) {
			t.Fatal("relay accepted revoked ticket on a fresh connection", err)
		}
	}
}

func TestProjectEdgeIdentityBoundary(t *testing.T) {
	leader := planNode(t, "lead", offline{})
	source := planNode(t, "source", offline{})
	reader := planNode(t, "reader", offline{})
	pairPlan(t, leader, source)
	pairPlan(t, leader, reader)
	key := leader.link.projectRoute(reader.host.Node).Key
	allow := source.host.ProjectEdge
	pin := leader.link.Pin(reader.host.Node)
	if !allow(leader.host.Node, reader.host.Node, pin, key) ||
		allow(leader.host.Node, "another/reader", pin, key) ||
		allow(leader.host.Node, reader.host.Node, "changed", key) ||
		allow("lab/outsider", reader.host.Node, pin, key) {
		t.Fatal("invalid project introduction boundary")
	}
	pairPlan(t, source, reader)
	mustPlan(t, source.link.(*meshLink).RevokePeer(reader.host.Node))
	if allow(leader.host.Node, reader.host.Node, pin, key) || allow(leader.host.Node, "lab/alias", pin, key) {
		t.Fatal("temporary edge bypassed the local revocation")
	}
}
