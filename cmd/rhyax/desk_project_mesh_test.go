//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Cut a real mesh connection just after the second worker commit, before
// its receipt can be recorded. The replacement's first query is held until
// the former coordinator has restarted from its actual disk checkpoint.
type projectWire struct {
	link
	mu              sync.Mutex
	sent            []c.Request
	commits         []c.Operation
	query           []c.Operation
	target          c.Operation
	coordinator     *station
	rounds          []int
	cut, hold       chan struct{}
	release         chan struct{}
	once            sync.Once
	loseTransferAck atomic.Bool
}

func (w *projectWire) SealPlan(d [32]byte) ([]byte, []byte) { return w.link.(planSealer).SealPlan(d) }
func (w *projectWire) ownerEpochs() map[string]string       { return w.link.(deskLink).ownerEpochs() }
func (w *projectWire) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if r.Capability == bridge.ProjectCapability {
		round := w.coordinator.plans.get(r.TaskID).snapshot().Round
		w.mu.Lock()
		w.rounds = append(w.rounds, round)
		w.sent = append(w.sent, r)
		w.mu.Unlock()
	}
	rec, err := w.link.Send(ctx, p, r)
	if err == nil && r.Capability == bridge.ProjectHandoffCapability {
		var move bridge.ProjectHandoff
		if json.Unmarshal(r.Arguments, &move) == nil && !move.CheckOnly && w.loseTransferAck.Swap(false) {
			return c.Receipt{}, c.ErrOffline
		}
	}
	return rec, err
}
func (w *projectWire) Query(ctx context.Context, p c.Principal, o c.Operation) (c.Receipt, error) {
	rec, err := w.link.Query(ctx, p, o)
	if !strings.HasPrefix(o.OperationID, bridge.PlanPrefix) {
		return rec, err
	}
	w.mu.Lock()
	w.query = append(w.query, o)
	cut := false
	if err == nil && rec.Status == c.Committed && !slices.Contains(w.commits, o) {
		w.commits = append(w.commits, o)
		cut = w.cut != nil && len(w.commits) == 2
	}
	w.mu.Unlock()
	if cut {
		close(w.cut)
		<-ctx.Done()
		return c.Receipt{}, ctx.Err()
	}
	if w.hold != nil && w.target == o && err == nil && rec.Status == c.Committed {
		w.once.Do(func() {
			close(w.hold)
			select {
			case <-w.release:
			case <-ctx.Done():
			}
		})
	}
	return rec, err
}
func projectDesktop(t *testing.T, id, network, addr, dir string, m rhyax.Model, wire ...*projectWire) *station {
	t.Helper()
	w, err := workspace.Open(dir)
	mustPlan(t, err)
	t.Cleanup(func() { w.Close() })
	e, err := rhyax.NewWithWorkspace("", m, w)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	s := localStation(e, id)
	if len(wire) == 0 {
		mustPlan(t, s.connect(network, addr))
	} else {
		mustPlan(t, s.listenWithTransport(network, addr, nil, func(l link) link {
			wire[0].link, wire[0].coordinator = l, s
			return wire[0]
		}))
	}
	t.Cleanup(func() { s.link.Close() })
	return s
}
func fixtureProjectModel(t *testing.T, label string, peers []string) rhyax.Model {
	if label == "old" || label == "new" || label == "client" {
		return fixtureWithManifestReview(modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
			if in.Role == "navigator" {
				return fmt.Sprintf(`{"steps":[{"id":"seats","node":%q,"check":"座位"},{"id":"bill","node":%q,"check":"账单","depends":["seats"]},{"id":"suite","node":%q,"check":"测试","depends":["bill"]}]}`, peers[0], peers[1], peers[2]), nil
			}
			return `{"answer":"ready"}`, nil
		}))
	}
	files := map[string]string{"seats": "export default 41", "bill": "import n from './seats.mjs';export default n+1", "suite.test": "import test from 'node:test';import assert from 'node:assert';import n from './bill.mjs';test('linked',()=>assert.equal(n,42))"}
	var n atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(n.Add(1))
		if i == 1 {
			replyProjectTool(w, i, "write_file", map[string]string{"path": label + ".mjs", "text": files[label]})
		} else {
			replyProjectTool(w, i, "", nil)
		}
	}))
	t.Cleanup(h.Close)
	m, err := rhyax.NewChatModel(h.URL, "local-test", "fixture")
	mustPlan(t, err)
	return m
}
func TestDeskProject(t *testing.T)            { deskProjectScenario(t, nil, false) }
func TestDeskProjectLocalBackup(t *testing.T) { deskProjectScenario(t, nil, true) }
func deskProjectScenario(t *testing.T, model func(string) rhyax.Model, localBackup bool) {
	t.Helper()
	live := model != nil
	owner := freshID("u-") + "/"
	node := func() string { return owner + freshID("d-") }
	peers := []string{node(), node(), node()}
	if !live {
		model = func(s string) rhyax.Model { return fixtureProjectModel(t, s, peers) }
	}
	network, root, out := t.TempDir(), t.TempDir(), t.TempDir()
	if live {
		var err error
		out, err = os.MkdirTemp("", "rhyax-sinan-project-")
		mustPlan(t, err)
		t.Logf("project output %s", out)
	}
	local := "127.0.0.1:0"
	old := &projectWire{cut: make(chan struct{})}
	next := &projectWire{hold: make(chan struct{}), release: make(chan struct{})}
	a := projectDesktop(t, node(), network, local, root, model("old"), old)
	b := projectDesktop(t, node(), t.TempDir(), local, out, model("new"), next)
	client := b
	addr := old.link.(*meshLink).Addr()
	if !localBackup {
		client = projectDesktop(t, node(), t.TempDir(), local, t.TempDir(), model("client"))
		deskPair(t, a, client)
		deskPair(t, b, client)
	}
	deskPair(t, a, b)
	workers := []*station{}
	labels := []string{"seats", "bill", "suite.test"}
	tags := []string{"区间库存和订退票", "计费与对账", "集成与自动化测试"}
	for i, id := range peers {
		w := projectDesktop(t, id, t.TempDir(), local, t.TempDir(), model(labels[i]))
		for _, other := range workers {
			pairForProfile(t, other, w)
		}
		workers = append(workers, w)
		for _, boss := range []*station{a, b} {
			pairForProfile(t, boss, w)
			if !live && boss == b && i == 0 {
				continue
			}
			_, err := w.host.AllowProject(t.Context(), boss.host.Node, []string{tags[i]})
			mustPlan(t, err)
		}
	}
	drainDesk(t, a)
	if client.deskIndex().Choice.Node != a.host.Node {
		t.Fatal("wrong initial coordinator")
	}
	marker := filepath.Join(out, "existing.txt")
	mustPlan(t, os.WriteFile(marker, []byte("untouched"), 0600))
	goal := "开发一个可运行的 Node.js 城际列车售票结算小项目，需要区间库存、票款对账、日结报表三个相互依赖的模块和可运行的集成测试。线路依次为 A、B、C、D，每段容量相同，每人每段 12 元。按顺序处理购票和整单退票，只有途经各段都有足够余位才能成交，退票要恢复对应区间的库存。重复订单、重复退款和超售不能改变库存或账款。日结要列明每段余票、售票收入、退款和净收入。请交付源码和一组能验证跨段售票、退票后二次售票、失败交易的测试。"
	start := time.Now()
	var id string
	in := planInput{Project: true, Goal: goal, Peers: peers}
	from := client
	if localBackup {
		from = a
		in.Backup = b.host.Node
	}
	deskDo(t, from, request{Op: "plan", ID: stampDesk(goal), Payload: deskJSON(in)}, &id)
	v := a.plans.get(id)
	if v == nil {
		t.Fatal("no project")
	}
	defer v.cancel()
	select {
	case <-v.done:
		t.Fatalf("ended before outage: %+v", v.snapshot())
	case <-old.cut:
	case <-time.After(5 * time.Minute):
		t.Fatalf("outage timeout %+v", v.snapshot())
	}
	deskWait(t, "prior checkpoint", func() bool { return len(v.snapshot().Partial) > 0 })
	before := v.snapshot()
	saved, err := os.ReadFile(v.path)
	mustPlan(t, err)
	var snap planRecord
	mustPlan(t, json.Unmarshal(saved, &snap))
	if len(snap.Resume.Pending) == 0 || len(snap.Files) == 0 {
		t.Fatal("missing recovery ticket or file")
	}
	t.Logf("cut elapsed=%v steps=%d completed=%d pending=%d graph=%+v", time.Since(start).Round(time.Millisecond), len(before.Steps), len(before.Partial), len(snap.Resume.Pending), before.Steps)
	mustPlan(t, a.link.Close())
	if _, err := a.callDesk(t.Context(), client.host.Node, deskRequest{Action: "project.owner", ID: id}); !errors.Is(err, c.ErrOffline) {
		t.Fatal("closed link sent control RPC", err)
	}
	v.cancel()
	<-v.done
	next.target = old.commits[1]
	// Restart from the actual checkpoint. The test must not reconstruct a
	// missing ticket or repair either participant's journal.
	after, err := os.ReadFile(v.path)
	mustPlan(t, err)
	if string(after) != string(saved) {
		t.Fatal("disconnection altered the last durable ticket")
	}
	deskDo(t, client, request{Op: "desk.choose", Peer: b.host.Node, AfterSeq: client.deskIndex().Choice.Version}, nil)
	if !live {
		if _, err := client.takeoverDesk(t.Context(), id); err == nil {
			t.Fatal("accepted unapproved worker")
		}
		client.desk.mu.Lock()
		j := client.desk.state.Projects[id]
		client.desk.mu.Unlock()
		if j.Moving || j.Term != 1 {
			t.Fatal("failed preflight changed ownership")
		}
		_, err := workers[0].host.AllowProject(t.Context(), b.host.Node, []string{tags[0]})
		mustPlan(t, err)
	}
	var moved string
	if localBackup {
		next.loseTransferAck.Store(true)
		if _, err := client.takeoverDesk(t.Context(), id); err == nil {
			t.Fatal("lost migration acknowledgement unexpectedly succeeded")
		}
		if b.plans.get(id) != nil {
			t.Fatal("partial transfer already running")
		}
	}
	deskDo(t, client, request{Op: "desk.takeover", ID: id}, &moved)
	resumed := b.plans.get(id)
	if moved != id || resumed == nil {
		t.Fatal("task identity changed")
	}
	defer resumed.cancel()
	select {
	case <-next.hold:
	case <-resumed.done:
		t.Fatalf("no receipt recovery: %+v", resumed.snapshot())
	case <-time.After(25 * time.Second):
		t.Fatalf("recovery stuck %+v", resumed.snapshot())
	}
	deskDo(t, client, request{Op: "desk.takeover", ID: id}, &moved)
	returned := projectDesktop(t, a.host.Node, network, addr, root, model("old"))
	if returned.plans.get(id) == nil {
		t.Fatal("missing crash checkpoint")
	}
	if err := returned.resumePlan(id); !errors.Is(err, errProjectFence) {
		t.Fatal("old owner not fenced", err)
	}
	stale := returned.plans.get(id)
	stale.mu.Lock()
	err = stale.syncProjectLocked(false)
	stale.mu.Unlock()
	if !errors.Is(err, errProjectFence) {
		t.Fatal("obsolete checkpoint accepted", err)
	}
	old.mu.Lock()
	missing := old.commits[1]
	old.mu.Unlock()
	next.mu.Lock()
	queried := slices.Contains(next.query, missing)
	next.mu.Unlock()
	if !queried {
		t.Fatal("original receipt not queried")
	}
	t.Logf("resumed elapsed=%v originalReceipt=%t oldResume=denied takeoverReplay=same-task", time.Since(start).Round(time.Millisecond), queried)
	close(next.release)
	select {
	case <-resumed.done:
	case <-time.After(7 * time.Minute):
		t.Fatalf("timeout after transfer %+v", resumed.snapshot())
	}
	p := resumed.snapshot()
	t.Logf("elapsed=%v phase=%s rounds=%d checks=%v result=%s", time.Since(start).Round(time.Millisecond), p.Phase, p.Round, p.Checks, p.Answer)
	if p.Phase != "completed" || p.Folder == "" || p.Former != a.host.Node || p.Term != 2 || p.Coordinator != b.host.Node || len(p.Partial) != len(p.Steps) {
		t.Fatalf("handoff failed: %+v", p)
	}
	drainDesk(t, b)
	if _, err := client.takeoverDesk(t.Context(), id); err != nil {
		t.Fatal("completed replay", err)
	}
	client.desk.mu.Lock()
	final := client.desk.state.Projects[id]
	client.desk.mu.Unlock()
	if final.Moving || final.Published != p.Revision || final.Owner.Node != b.host.Node || len(final.Record.Files) > 0 || final.Record.Root != "" {
		t.Fatal("bad publication state")
	}
	final.Record.Resume.Serial++
	final.Record.View.Phase = "review"
	if err := client.stageProject(b.host.Node, id, deskJSON(final), true); !errors.Is(err, c.ErrConflict) {
		t.Fatal("second publication allowed", err)
	}
	for _, d := range []*station{returned, b, client} {
		// The peer must finish downloading the integrated tree before it
		// can report completion. Exercise the same receiver tick as production.
		if d != b {
			drainDesk(t, d)
		}
		visible := d.allPlans()
		if len(visible) != 1 || visible[0].Term != 2 || visible[0].Coordinator != b.host.Node || visible[0].Phase != "completed" {
			t.Errorf("ownership not converged: %+v", visible)
		} else if d != b {
			tree := visible[0].Deliveries[""]
			if tree.Digest == "" || tree.Folder == "" || tree.Folder == p.Deliveries[""].Folder || tree.Digest != p.Deliveries[""].Digest {
				t.Fatal("no verified local tree")
			}
			for _, path := range tree.Files {
				data, er := os.ReadFile(filepath.Join(tree.Folder, path))
				mustPlan(t, er)
				expected, er := os.ReadFile(filepath.Join(out, p.Folder, path))
				mustPlan(t, er)
				if string(data) != string(expected) {
					t.Fatal("wrong tree", path)
				}
			}
		}
	}
	old.mu.Lock()
	next.mu.Lock()
	defer old.mu.Unlock()
	defer next.mu.Unlock()
	duplicate := 0
	for _, r := range old.sent {
		for i, x := range next.sent {
			if x.OperationID == r.OperationID || x.StepID == r.StepID && x.PlanVersion == r.PlanVersion && next.rounds[i] == before.Round {
				duplicate++
			}
		}
	}
	count := 0
	for step, files := range resumed.files {
		for path, body := range files {
			raw, err := os.ReadFile(filepath.Join(out, p.Folder, path))
			mustPlan(t, err)
			if string(raw) != body {
				t.Fatal("delivery changed", path)
			}
			if prev, ok := snap.Files[step][path]; ok && prev != body && p.Round == before.Round {
				t.Errorf("original contribution changed: %s", path)
			}
			count++
		}
	}
	if count == 0 || duplicate != 0 {
		t.Errorf("files=%d duplicate=%d", count, duplicate)
	}
	for i, x := range next.sent {
		t.Logf("new dispatch step=%s round=%d", x.StepID, next.rounds[i])
		for k, y := range next.sent[:i] {
			if x.OperationID == y.OperationID || x.StepID == y.StepID && x.PlanVersion == y.PlanVersion && next.rounds[k] == next.rounds[i] {
				t.Errorf("repeated send: %s", x.StepID)
			}
		}
	}
	prior, err := os.ReadFile(marker)
	mustPlan(t, err)
	oldDirs, _ := filepath.Glob(filepath.Join(root, "sinan-*"))
	newDirs, _ := filepath.Glob(filepath.Join(out, "sinan-*"))
	if len(oldDirs) != 0 || len(newDirs) != 1 || string(prior) != "untouched" {
		t.Fatal("unexpected publication")
	}
	t.Logf("dispatch old=%d new=%d duplicate=%d files=%d deliveries old=%d new=%d", len(old.sent), len(next.sent), duplicate, count, len(oldDirs), len(newDirs))
}
