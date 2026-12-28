//go:build mesh

package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
)

// All requests in these tests use a real pinned loopback mesh session. A
// different block on each edge lets us detect misrouted or stale replies.
type sparseRead struct {
	from  *meshLink
	to    string
	share bridge.Share
	block string
}

func sparseEdge(t *testing.T, from, to *station) sparseRead {
	t.Helper()
	reader := bridge.ProjectReader{Task: "traffic", Attempt: "read", Peer: from.host.Node}
	id := to.host.Node
	payload := from.host.Node + "->" + id
	payload += strings.Repeat(".", 1024-len(payload))
	token, err := to.host.ExposeProject(reader, map[string]string{"piece": payload}, "")
	mustPlan(t, err)
	return sparseRead{from.link.(*meshLink), id, bridge.Share{ID: token, Task: reader.Task}, payload}
}

func (r sparseRead) read(ctx context.Context) error {
	var body []byte
	err := r.from.station.host.Call(ctx, r.from, r.to, r.share, "project.chunk", bridge.ProjectChunk{Attempt: "read", Path: "piece"}, &body)
	if err != nil {
		return err
	}
	if string(body) != r.block {
		return fmt.Errorf("wrong data from %s", r.to)
	}
	return nil
}

func (r sparseRead) conn() *peerConn {
	p := r.from.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.peers[r.to]
	if v == nil || v.session == nil {
		return nil
	}
	return v
}

// The slow check deliberately uses the ordinary wall clock, reaper goroutine
// and unmodified thresholds. Opt in with RHYAX_SPARSE_WALL=1.
func TestSparseWallClock(t *testing.T) {
	if os.Getenv("RHYAX_SPARSE_WALL") != "1" {
		t.Skip("set RHYAX_SPARSE_WALL=1 for real-time idle expiry")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	gate := newFloodGate(t)
	a := planNode(t, "desk", offline{})
	b := projectStationAt(t, "build", offline{}, t.TempDir(), []string{gate.Addr().String()})
	gate.mu.Lock()
	gate.target = b.link.(*meshLink).Addr()
	gate.mu.Unlock()
	c := planNode(t, "camera", offline{})
	pairPlan(t, a, b)
	pairPlan(t, a, c)
	hot, rare := sparseEdge(t, a, b), sparseEdge(t, a, c)
	mustPlan(t, hot.read(ctx))
	mustPlan(t, rare.read(ctx))
	first, once := hot.conn(), rare.conn()
	if first == nil || once == nil {
		t.Fatal("missing initial sessions")
	}
	start := time.Now()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	reads, polls := 1, 0
waitCold:
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-once.session.Done():
			break waitCold
		case <-tick.C:
			mustPlan(t, hot.read(ctx))
			reads++
			if hot.conn() != first {
				t.Fatal("frequent session replaced")
			}
			if time.Since(start) > 57*time.Second {
				t.Fatal("passive polling retained idle connection")
			}
			if reads%4 == 0 {
				var out []bridge.Share
				mustPlan(t, a.host.Call(ctx, a.link, rare.to, bridge.Share{Task: "directory"}, "share.list", bridge.DirectoryFilter{Kind: "plan"}, &out))
				polls++
			}
			a.link.maintain(ctx)
		}
	}
	elapsed := time.Since(start)
	// CloseIfIdle signals Done before TLS shutdown finishes. Observe the
	// same pool barrier as acquire, keeping the original expiry deadline.
	rare.from.pool.mu.Lock()
	reaping := once.reaping
	rare.from.pool.mu.Unlock()
	if reaping != nil {
		select {
		case <-reaping:
			t.Log("idle session closed before pool removal")
		case <-time.After(time.Until(start.Add(57 * time.Second))):
			t.Fatal("idle session remained in pool after shutdown")
		}
	}
	if elapsed < 44*time.Second || elapsed > 57*time.Second || rare.conn() != nil || a.link.Pin(rare.to) == "" {
		t.Fatal("unexpected expiry", elapsed)
	}
	before := time.Now()
	mustPlan(t, rare.read(ctx))
	redial := time.Since(before)
	second := rare.conn()
	if second == nil || second == once || hot.conn() != first {
		t.Fatal("cold redial failed or displaced hot peer")
	}
	t.Logf("real idle=%v directory_polls=%d hot_reads=%d same_session=true cold_redial=%v", elapsed, polls, reads, redial)

	cut := time.Now()
	gate.cut(true)
	for hot.conn() != nil && time.Since(cut) < 3*time.Second {
		time.Sleep(5 * time.Millisecond)
	}
	if hot.conn() != nil {
		t.Fatal("disconnect undetected")
	}
	observed := time.Since(cut)
	p := hot.from.pool
	p.mu.Lock()
	retry := p.history[hot.to].retry
	beforeDials := p.stats.Dials
	p.mu.Unlock()
	if time.Until(retry) <= 0 {
		t.Fatal("no cooldown")
	}
	for range 5 {
		a.link.maintain(ctx)
		mustPlan(t, rare.read(ctx))
	}
	if a.link.localPeers().Stats.Dials != beforeDials || rare.conn() != second {
		t.Fatal("unrelated connection lost or retried too soon")
	}
	gate.cut(false)
	for hot.conn() == nil && time.Since(cut) < 6*time.Second {
		a.link.maintain(ctx)
		time.Sleep(25 * time.Millisecond)
	}
	if hot.conn() == nil || hot.conn() == first {
		t.Fatal("no autonomous reconnect")
	}
	mustPlan(t, hot.read(ctx))
	snap := a.link.localPeers()
	if snap.Stats.Dials != 4 || snap.Stats.Evictions != 1 {
		t.Fatal(snap.Stats)
	}
	t.Logf("detected=%v retry_after=%v recovered=%v rare_during_outage=5 dials=%d evictions=%d", observed, retry.Sub(cut), time.Since(cut), snap.Stats.Dials, snap.Stats.Evictions)
}
