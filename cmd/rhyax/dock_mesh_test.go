//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

const dockDemand = "请做一次模拟冷库入库演练。批次 LC-27 的 S3、S5 两个库位，请以各自模拟温度探头最新补测为准，结合《仓储验收手册》和《批次明细》，请值班质检岗出具一份可追溯的签收单。列清每个库位的读数、判定依据、放行或隔离数量，汇总放行和隔离箱数，注明资料版本。"
const dockExtra = "再给物流值班岗加一张处置单。请查《运费附表》，根据这次签收结果，算出隔离货物需要多少辆车、总运费和每辆车怎么装，金额精确到分。原来的签收单也要保留。"
const privateCanary = "PRIVATE_ARCHIVE_73Q"

type dockTrace struct {
	dynamic                                                     *dockCompetition
	start                                                       time.Time
	nodes                                                       map[string]*station
	withdrawn, down                                             atomic.Bool
	mu                                                          sync.Mutex
	flows                                                       []string
	reads, bytes, metadata, control, controls, inline, attempts int
	bad                                                         bool
}

func (d *dockTrace) event(format string, args ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	line := fmt.Sprintf("%d ", time.Since(d.start).Milliseconds()) + fmt.Sprintf(format, args...)
	d.flows = append(d.flows, line)
	fmt.Println(line)
}

type dockWire struct {
	link
	d *dockTrace
}

func (w *dockWire) audit(r c.Request, rec c.Receipt) {
	d := w.d
	raw, _ := json.Marshal(rec)
	req, _ := json.Marshal(r)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.controls++
	d.control += len(raw) + len(req)
	if r.Capability == "share.list" {
		d.metadata += len(raw)
	}
	if strings.Contains(string(raw)+string(req), privateCanary) {
		d.bad = true
	}
}
func (w *dockWire) Query(ctx context.Context, p c.Principal, o c.Operation) (c.Receipt, error) {
	rec, err := w.link.Query(ctx, p, o)
	w.audit(c.Request{From: p.Node, To: o.To, Capability: "query", OperationID: o.OperationID}, rec)
	if err == nil && rec.Status != c.Accepted {
		w.d.event("receipt %s state=%s code=%s", o.To, rec.Status, rec.Code)
	}
	return rec, err
}
func (w *dockWire) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	d := w.d
	var work bridge.TextWork
	if r.Capability == bridge.PlanCapability {
		if err := json.Unmarshal(r.Arguments, &work); err != nil {
			return c.Receipt{}, err
		}
		names, refs := []string{}, []string{}
		n := 0
		for k, x := range work.Inputs {
			names = append(names, k)
			n += len(x)
		}
		for k := range work.Reads {
			refs = append(refs, k)
		}
		slices.Sort(names)
		slices.Sort(refs)
		d.mu.Lock()
		d.inline += n
		d.attempts++
		d.mu.Unlock()
		d.event("assign %s %s v%d sample=%s exact=%d material=%s inline=%v/%d refs=%v", r.StepID, r.To, r.PlanVersion, work.Requires.Sample, len(work.Requires.Devices), work.Requires.Material, names, n, refs)
		withdraw := work.Requires.Sample != "" || len(work.Requires.Devices) > 0
		if d.dynamic != nil {
			withdraw = d.dynamic.before(d, r, work)
		}
		if withdraw && d.withdrawn.CompareAndSwap(false, true) {
			target := d.nodes[r.To]
			ref := ""
			for _, x := range target.peripherals.snapshot() {
				if x.Sample == work.Requires.Sample || slices.Contains(work.Requires.Devices, x.Ref) {
					ref = x.Ref
				}
			}
			body, _ := json.Marshal(map[string]string{"ref": ref})
			if _, err := target.action(ctx, request{Op: "probe.withdraw", ID: r.GrantRef, Payload: body}); err != nil {
				return c.Receipt{}, err
			}
			d.event("withdraw %s %s before admission", r.To, r.StepID)
		}
	}
	rec, err := w.link.Send(ctx, p, r)
	w.audit(r, rec)
	if r.Capability == "project.chunk" && err == nil && rec.Result != nil {
		var chunk []byte
		if json.Unmarshal(rec.Result.Data, &chunk) == nil {
			d.mu.Lock()
			d.reads++
			d.bytes += len(chunk)
			d.bad = d.bad || strings.Contains(string(chunk), privateCanary)
			d.mu.Unlock()
			d.event("direct %s -> %s %dB %s", r.To, r.From, len(chunk), projectDigest(string(chunk))[:10])
		}
	}
	if r.Capability == bridge.PlanCapability && rec.Status == c.Accepted && d.dynamic != nil {
		if e := d.dynamic.accepted(d, r, work); e != nil {
			d.event("fault setup failed: %v", e)
			return c.Receipt{}, e
		}
	} else if r.Capability == bridge.PlanCapability && rec.Status == c.Accepted && work.Requires.Material == "验收手册.g2" && d.down.CompareAndSwap(false, true) {
		b := d.nodes[r.To]
		d.event("permanent stop %s %s after admission", r.To, r.StepID)
		if e := b.link.Close(); e != nil {
			return c.Receipt{}, e
		}
		b.host.Revoke(r.GrantRef)
		b.engine.Close()
	}
	return rec, err
}

type dockRole struct {
	name, tag, point, book, version, text string
	cpu, slots                            int
}

func dockScenario(t *testing.T, model func(string) rhyax.Model) (planProgress, *dockTrace) {
	t.Helper()
	return runDock(t, model, nil)
}
func runDock(t *testing.T, model func(string) rhyax.Model, dynamic *dockCompetition) (planProgress, *dockTrace) {
	t.Helper()
	ctx := t.Context()
	const rules = "仓储验收手册 G2：LC-27 冷库温度低于 30.0 °C 则该库位全数放行，达到或超过 30.0 °C 则该库位整批隔离，库位独立判断，不取均值。"
	roles := []dockRole{
		{"mist", "温度补测", "S3", "", "", "", 4, 2}, {"dew", "温度补测", "S3", "", "", "", 2, 1},
		{"fern", "温度补测", "S5", "", "", "", 4, 2}, {"moss", "温度补测", "S5", "", "", "", 2, 1},
		{"oak", "仓储验收手册", "", "验收手册", "G2", rules, 12, 2}, {"reed", "仓储验收手册", "", "验收手册", "G2", rules, 2, 1},
		{"bay", "批次明细", "", "批次明细", "B7", "批次明细 B7：入库批次 LC-27 的库位 S3 为 86 箱，库位 S5 为 53 箱，均为整箱。", 6, 1},
		{"ash", "运费附表", "", "运费附表", "F4", "运费附表 F4：只转运隔离货物，每辆车最多装 24 箱，每车收取固定费用 47.50 元，另按实际装载每箱收取 1.25 元，每批另收一次调度费 8.60 元，优先装满，车辆数最少。", 4, 1},
		{"pine", "值班质检", "", "", "", "", 16, 3}, {"pier", "物流值班", "", "", "", "", 8, 2}, {"full", "值班质检", "", "", "", "", 32, 0},
	}
	a := planNode(t, "sinan", model("sinan"))
	d := &dockTrace{nodes: map[string]*station{}, dynamic: dynamic}
	if dynamic != nil {
		roles = dynamic.configure(a, roles)
	}
	var ids []string
	for _, spec := range roles {
		dir := t.TempDir()
		b := planNodeAt(t, spec.name, model(spec.name), dir)
		if dynamic != nil {
			dynamic.dirs[b.host.Node] = dir
		}
		b.host.Profile = func() c.Resources {
			x := b.localResources()
			x.CPU = spec.cpu
			if dynamic != nil {
				x.Slots = min(x.Slots, int(dynamic.slots[b.host.Node].Load()))
			} else {
				x.Slots = min(x.Slots, spec.slots)
			}
			return x
		}
		if spec.book != "" {
			dir := t.TempDir()
			raw, _ := json.Marshal(map[string]any{"collection": spec.book, "current": spec.version, "guides": map[string]string{spec.version: "guide.md"}})
			mustPlan(t, os.WriteFile(filepath.Join(dir, "guides.json"), raw, 0600))
			mustPlan(t, os.WriteFile(filepath.Join(dir, "guide.md"), []byte("# "+spec.book+"\n\n## 1.1 "+spec.book+"\n\n"+spec.text+"\n"), 0600))
			// Deliberately adjacent but absent from the approved manifest.
			mustPlan(t, os.WriteFile(filepath.Join(dir, "archive.md"), []byte(strings.Repeat(privateCanary, 2048)), 0600))
			unmount, err := b.mountGuides(ctx, filepath.Join(dir, "guides.json"))
			mustPlan(t, err)
			t.Cleanup(unmount)
		}
		pairPlan(t, a, b)
		args := request{Op: "allowPlan", PeerReads: true, Peer: a.host.Node, Tags: []string{spec.tag}, Material: b.localResources().Material}
		if spec.point != "" {
			if spec.book != "" {
				args.Tags = append(args.Tags, spec.book)
			}
			sensor, err := b.registerPoint(ctx, spec.point)
			mustPlan(t, err)
			// Pairing the entire competition graph can exceed the probe's
			// freshness window. Start the normal watcher as each host joins.
			go b.peripherals.watch(ctx)
			args.Devices = []string{sensor.Ref}
		}
		_, err := b.action(ctx, args)
		mustPlan(t, err)
		for _, other := range d.nodes {
			pairPlan(t, other, b)
		}
		ids = append(ids, b.host.Node)
		d.nodes[b.host.Node] = b
	}
	for _, b := range d.nodes {
		b.link = &dockWire{b.link, d}
	}
	a.link = &dockWire{a.link, d}
	d.start = time.Now()
	payload, _ := json.Marshal(planInput{Goal: dockDemand, Peers: ids})
	id, err := a.action(ctx, request{Op: "plan", Payload: payload})
	mustPlan(t, err)
	v := a.plans.get(id.(string))
	defer v.cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	limit := time.After(7 * time.Minute)
	changed := false
	logged := 0
	for {
		select {
		case <-limit:
			t.Fatal("timeout", v.snapshot().Events)
		case <-ticker.C:
			snap := v.snapshot()
			for ; logged < len(snap.Events); logged++ {
				d.event("state %s", snap.Events[logged])
			}
			if changed || snap.Phase != "running" || (!d.down.Load() && !d.withdrawn.Load()) {
				continue
			}
			// User selects the visible sign-off step, without naming a worker
			// or prescribing edits to the graph. Fall back to the last visible step.
			var step string
			for _, st := range snap.Steps {
				step = st.ID
				if st.Node == "lab/pine" || dynamic != nil && dynamic.spec[st.Node].tag == "值班质检" {
					break
				}
			}
			if step == "" {
				continue
			}
			edit, _ := json.Marshal(bridge.PlanEdit{ID: "logistics-note", Kind: "continue", Revision: snap.Revision, Step: step, Text: dockExtra})
			_, err := a.action(ctx, request{Op: "editPlan", ID: snap.ID, Payload: edit})
			if err != nil && !errors.Is(err, c.ErrConflict) {
				t.Fatal(err)
			}
			changed = err == nil
			if changed {
				d.event("user extension accepted while running on %s", step)
			}
		case <-v.done:
			snap := v.snapshot()
			b, _ := json.Marshal(snap)
			d.event("completed snapshot %s", b)
			d.mu.Lock()
			fmt.Printf("transport frames=%d envelopeBytes=%d directoryResponseBytes=%d sends=%d direct=%d directBytes=%d inlineDependencyBytes=%d leak=%v\n", d.controls, d.control, d.metadata, d.attempts, d.reads, d.bytes, d.inline, d.bad)
			d.mu.Unlock()
			if !changed || !d.down.Load() || !d.withdrawn.Load() || snap.Phase != "completed" || len(snap.Takeovers) < 2 || snap.Revision <= 1 || d.reads == 0 || d.bad {
				t.Error("did not meet trial criteria")
			}
			if dynamic != nil {
				dynamic.validate(t, d, snap)
			}
			return snap, d
		}
	}
}

// Missing evidence must go back for a better query. A healthy guide owner
// should never be retired as a broken device merely because a lookup missed.
func TestDockLookupMissReturnsToSinan(t *testing.T) {
	ctx := t.Context()
	var fixes, moves atomic.Int32
	a := planNode(t, "sinan", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "navigator":
			return `{"steps":[{"id":"query","node":"lab/book","check":"xyzzynotindexed","requires":{"material":"lab-07.g2"}}]}`, nil
		case "reschedule":
			moves.Add(1)
			return `{"wait":true}`, nil
		case "reconcile":
			if strings.Contains(in.Goal, "workerBlock") && strings.Contains(in.Goal, "未找到匹配") {
				fixes.Add(1)
				return `{"redo":"query","feedback":"触发条件"}`, nil
			}
			if strings.Contains(in.Goal, "G2/2.1") {
				return `{"answer":"found"}`, nil
			}
		}
		return "", c.ErrInvalid
	}))
	b := planNode(t, "book", offline{})
	pairPlan(t, a, b)
	unmount, err := b.mountGuides(ctx, filepath.Join(ct.Load(t).Dir, "guides.json"))
	mustPlan(t, err)
	t.Cleanup(unmount)
	if _, err := b.action(ctx, request{Op: "allowPlan", Peer: a.host.Node, Material: "lab-07.g1"}); !errors.Is(err, c.ErrDenied) {
		t.Fatal("wrong edition", err)
	}
	_, err = b.action(ctx, request{Op: "allowPlan", Peer: a.host.Node, Material: "lab-07.g2"})
	mustPlan(t, err)
	out := runPlan(t, a, b.host.Node)
	if out.Phase != "completed" || out.Answer != "found" || moves.Load() != 0 || fixes.Load() != 1 {
		t.Fatal("expected query correction, no owner change", out.Events)
	}
}

func TestDockResourceRecovery(t *testing.T) {
	var nr atomic.Int32
	m := func(name string) rhyax.Model {
		return modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
			if name != "sinan" {
				var work struct {
					Inputs map[string]string
				}
				if json.Unmarshal([]byte(in.Goal), &work) != nil {
					return "", c.ErrInvalid
				}
				if name == "ash" || name == "bay" || name == "reed" {
					return "", errors.New("lookup should not run another model")
				}
				if name == "pine" && len(work.Inputs) == 4 &&
					strings.Contains(work.Inputs["s3"], "29.9") && strings.Contains(work.Inputs["s5"], "31.4") &&
					strings.Contains(work.Inputs["policy"], "30.0") && strings.Contains(work.Inputs["table"], "LC-27") {
					return "86 and 53", nil
				}
				if name == "pier" && len(work.Inputs) == 2 && work.Inputs["qc"] == "86 and 53" && strings.Contains(work.Inputs["rates"], "47.50") {
					return "217.35", nil
				}
				return "", fmt.Errorf("unexpected inputs to %s", name)
			}
			switch in.Role {
			case "navigator":
				if nr.Add(1) > 1 {
					return `{"steps":[{"id":"rates","node":"lab/ash","depends":["qc"],"check":"查运费附表","requires":{"material":"运费附表.f4"}},{"id":"haul","node":"lab/pier","check":"配载","depends":["qc","rates"]}]}`, nil
				}
				return `{"steps":[{"id":"s3","node":"lab/mist","check":"3","requires":{"sample":"lab07.S3"}},{"id":"s5","node":"lab/fern","check":"5","requires":{"sample":"lab07.S5"}},{"id":"policy","node":"lab/oak","check":"仓储验收手册","requires":{"material":"验收手册.g2"}},{"id":"table","node":"lab/bay","check":"批次明细","requires":{"material":"批次明细.b7"}},{"id":"qc","node":"lab/pine","check":"签收","depends":["s3","s5","policy","table"]}]}`, nil
			case "reschedule":
				var data struct{ CurrentDevices []deviceStatus }
				if json.Unmarshal([]byte(in.Goal), &data) != nil {
					return "", c.ErrInvalid
				}
				for _, node := range data.CurrentDevices {
					if node.Eligible {
						return `{"node":"` + node.Node + `","reason":"same source"}`, nil
					}
				}
				return `{"wait":true}`, nil
			case "reconcile":
				if strings.Contains(in.Goal, "217.35") {
					return `{"answer":"ready"}`, nil
				}
			}
			return "", c.ErrInvalid
		})
	}
	p, d := dockScenario(t, m)
	if p.Answer != "ready" || d.reads != 6 || d.inline != 0 || nr.Load() != 2 {
		t.Fatal(p.Answer, d.reads, nr.Load())
	}
}
