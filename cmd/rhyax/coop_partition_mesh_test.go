//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Drop just the reply after the actual recipient has accepted the first
// turn over TLS. Isolate that pair at the transport boundary; other peers
// and both stations remain alive throughout.
type partitionLink struct {
	*meshLink
	peer     string
	isolated *atomic.Bool
	sent     atomic.Int32
}

func (l *partitionLink) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if r.To != l.peer {
		return l.meshLink.Send(ctx, p, r)
	}
	if l.isolated.Load() {
		return c.Receipt{}, c.ErrOffline
	}
	rec, err := l.meshLink.Send(ctx, p, r)
	var wire coopWire
	if err == nil && r.Capability == "collab.control" && json.Unmarshal(r.Arguments, &wire) == nil && wire.Action == "code" && l.sent.Add(1) == 1 {
		l.isolated.Store(true)
		return c.Receipt{}, c.ErrOffline
	}
	return rec, err
}

func TestCoopPartitionAfterAcceptance(t *testing.T) {
	root := t.TempDir()
	desk := func(name string, hold ...<-chan struct{}) *station {
		return buildDesk(t, name, filepath.Join(root, name), fixtureBuild(t, name, hold...))
	}
	hold := make(chan struct{})
	defer close(hold)
	a, b, d := desk("home"), desk("one", hold), desk("stable")
	pairPlan(t, a, b)
	pairPlan(t, a, d)
	isolated := new(atomic.Bool)
	tap := &partitionLink{meshLink: a.link.(*meshLink), peer: b.host.Node, isolated: isolated}
	a.link = tap
	b.link = &partitionLink{meshLink: b.link.(*meshLink), peer: a.host.Node, isolated: isolated}
	id := coopDo(t, a, "start", "", coopCommand{Mode: "joint", Project: true, Goal: "Node.js 两个模块求和", Parties: []coopParty{{Peer: b.host.Node}, {Peer: d.host.Node}}}).(string)
	for _, n := range []*station{b, d} {
		coopPhase(t, n, id, "invited")
		coopDo(t, n, "accept", id, coopCommand{})
	}
	ahead := buildWait(t, a, id, func(j *coopJob) bool { return j.Build.Missing[1] != 0 && j.Reports[2].State == "done" })
	if !isolated.Load() || ahead.Reports[0].State != "bound" || ahead.Build.Pending[1] == nil {
		t.Fatal("lost receipt must fence join")
	}
	wait := time.Now().Add(projectSilence + 10*time.Second)
	for {
		b.coop.Lock()
		run := b.coop.runs[id]
		parked := run != nil && run.parked
		b.coop.Unlock()
		if parked {
			break
		}
		if time.Now().After(wait) {
			t.Fatal("worker did not park")
		}
		time.Sleep(100 * time.Millisecond)
	}
	isolated.Store(false)
	end := buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "done" })
	recovered := coopPhase(t, b, id, "done")
	if tap.sent.Load() != 1 || len(recovered.Build.Starts) != 1 || recovered.Build.Resumes != 1 || len(end.Build.Pending) != 0 || len(end.Build.Missing) != 0 {
		t.Fatal("lost ack replayed", tap.sent.Load(), recovered.Build)
	}
	verifyBundle(t, a, end)
	t.Log("lost reply recovered; one dispatch, one checkpoint resume")
}
