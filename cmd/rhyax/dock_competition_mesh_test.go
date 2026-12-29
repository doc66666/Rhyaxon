//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Faults follow the selected resources, never particular host names. No
// decision or alternative address is injected into a model response.
type dockCompetition struct {
	leader                      *station
	spec                        map[string]dockRole
	slots                       map[string]*atomic.Int32
	dirs                        map[string]string
	shift                       sync.Once
	mu                          sync.Mutex
	offline, addr, pin, oldStep string
	reconnected                 bool
	deliveries                  map[string]bridge.TextWork
}

func (x *dockCompetition) configure(a *station, base []dockRole) []dockRole {
	x.leader = a
	x.spec = map[string]dockRole{}
	x.slots = map[string]*atomic.Int32{}
	x.dirs = map[string]string{}
	x.deliveries = map[string]bridge.TextWork{}
	var out []dockRole
	clone := func(role dockRole, name string, cpu, slots int) {
		role.name, role.cpu, role.slots = name, cpu, slots
		node := "lab/" + name
		x.spec[node] = role
		x.slots[node] = new(atomic.Int32)
		x.slots[node].Store(int32(slots))
		out = append(out, role)
	}
	byName := map[string]dockRole{}
	for _, r := range base {
		byName[r.name] = r
	}
	// Two S3 hosts also own the two authorized freight tables. Both
	// measurements and both guide editions use different, scoped grants.
	s3 := byName["mist"]
	f := byName["ash"]
	s3.book, s3.version, s3.text = f.book, f.version, f.text
	clone(s3, "mist", 8, 2)
	clone(s3, "dew", 4, 1)
	clone(byName["fern"], "fern", 12, 2)
	clone(byName["fern"], "moss", 8, 1)
	clone(byName["fern"], "rain", 4, 2)
	clone(byName["oak"], "oak", 16, 2)
	clone(byName["oak"], "reed", 8, 1)
	clone(byName["oak"], "elm", 4, 2)
	clone(byName["bay"], "bay", 6, 2)
	clone(byName["bay"], "inlet", 4, 1)
	clone(byName["pine"], "pine", 16, 2)
	clone(byName["pine"], "fir", 12, 1)
	clone(byName["pine"], "cedar", 4, 1)
	clone(byName["pier"], "pier", 24, 2)
	clone(byName["pier"], "quay", 12, 1)
	clone(byName["pier"], "cove", 4, 1)
	return out
}

func (x *dockCompetition) before(d *dockTrace, r c.Request, w bridge.TextWork) bool {
	x.shift.Do(func() {
		p := x.leader.plans.get(r.TaskID).snapshot()
		set := func(node string, n int32) {
			if old := x.slots[node].Swap(n); old != n {
				d.event("load %s cpu=%d slots=%d->%d", node, x.spec[node].cpu, old, n)
			}
		}
		for _, st := range p.Steps {
			role := x.spec[st.Node].tag
			d.event("planned %s %s cpu=%d slots=%d", st.ID, st.Node, x.spec[st.Node].cpu, x.spec[st.Node].slots)
			if role != "值班质检" && role != "仓储验收手册" && (st.Requires == nil || st.Requires.Sample != "lab07.S5") {
				continue
			}
			var backups []string
			for name, spec := range x.spec {
				if name != st.Node && role == spec.tag && x.spec[st.Node].point == spec.point {
					backups = append(backups, name)
				}
			}
			slices.SortFunc(backups, func(a, b string) int { return x.spec[b].cpu - x.spec[a].cpu })
			if len(backups) < 2 {
				continue
			}
			if role == "值班质检" {
				set(st.Node, int32(x.spec[st.Node].slots-1))
			}
			set(backups[0], 2)
			set(backups[1], 1)
		}
		// The fastest logistics node becomes full before the extension. The
		// other two remain eligible when Sinan receives its fresh directory.
		set("lab/pier", 0)
		set("lab/quay", 2)
	})
	d.event("admission %s %s cpu=%d slots=%d", r.StepID, r.To, x.spec[r.To].cpu, x.slots[r.To].Load())
	return w.Requires.Sample == "lab07.S5" || len(w.Requires.Devices) > 0 && x.spec[r.To].point == "S5"
}

func (x *dockCompetition) accepted(d *dockTrace, r c.Request, w bridge.TextWork) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.deliveries[r.StepID] = w
	if w.Requires.Material != "验收手册.g2" {
		return nil
	}
	if d.down.CompareAndSwap(false, true) {
		b := d.nodes[r.To]
		x.offline, x.oldStep, x.pin = r.To, r.StepID, b.fingerprint
		x.addr = b.link.(*dockWire).link.(*meshLink).Addr()
		d.event("disconnect %s %s after admission", r.To, r.StepID)
		// Keep the runtime and its old receipt alive. Drop all TLS connections.
		return b.link.Close()
	}
	if x.reconnected || r.StepID != x.oldStep || r.To == x.offline {
		return nil
	}
	b := d.nodes[x.offline]
	if err := b.connect(x.dirs[x.offline], x.addr); err != nil {
		return err
	}
	b.link = &dockWire{b.link, d}
	if b.fingerprint != x.pin {
		return c.ErrDenied
	}
	x.reconnected = true
	d.event("reconnect %s original identity after %s accepted", x.offline, r.To)
	return nil
}

func (x *dockCompetition) validate(t *testing.T, d *dockTrace, p planProgress) {
	t.Helper()
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.reconnected || !slices.ContainsFunc(p.Takeovers, func(m takeover) bool {
		return m.Step == x.oldStep && m.From == x.offline && m.Returned != 0 && m.To != m.From
	}) {
		t.Error("original connection not reconciled")
	}
	owners := map[string]string{}
	for _, s := range p.Steps {
		owners[s.ID] = s.Node
	}
	n := 0
	for _, s := range p.Steps {
		w, ok := x.deliveries[s.ID]
		if !ok || p.Applied[s.ID] != p.Required[s.ID] || s.Node == "lab/pier" {
			t.Errorf("unconfirmed step %s on %s", s.ID, s.Node)
		}
		if len(w.Inputs) != 0 {
			t.Errorf("%s inline payload", s.ID)
		}
		if w.Requires.Evidence() {
			if len(w.Reads) != 0 {
				t.Errorf("lookup %s received upstream bodies", s.ID)
			}
			continue
		}
		if len(w.Reads) != len(s.Depends) {
			t.Errorf("non-direct dependency %s", s.ID)
		}
		for _, dep := range s.Depends {
			h := w.Reads[dep]
			if h.Node != owners[dep] || h.Digest != projectDigest(p.Partial[dep]) || h.Task != p.ID || h.Node == x.offline {
				t.Errorf("wrong owner/digest for %s -> %s", dep, s.ID)
			}
			n++
		}
	}
	if n < 6 || d.reads != n || d.inline != 0 {
		t.Errorf("dependencies=%d reads=%d inline=%d", n, d.reads, d.inline)
	}
}

// A reused plan lane prefixes its JSON delta with a one-line note.
// Print only the capability summary in the actual request. Never log tickets.
func dockModelView(body string) string {
	var v struct {
		Stage, Event   string
		Affected       c.PlanStep
		Devices        []c.Resources
		CurrentDevices []deviceStatus
	}
	_, raw, ok := strings.Cut(body, "{")
	if !ok || json.Unmarshal([]byte("{"+raw), &v) != nil {
		return ""
	}
	for _, r := range v.Devices {
		v.CurrentDevices = append(v.CurrentDevices, deviceStatus{Resources: r, Eligible: true})
	}
	if len(v.CurrentDevices) == 0 {
		return ""
	}
	var peers []string
	for _, r := range v.CurrentDevices {
		peers = append(peers, fmt.Sprintf("%s(%d/%d,%t)", r.Node, r.CPU, r.Slots, r.Eligible))
	}
	return fmt.Sprintf("modelView %s %s %s CPU/slots,eligible %s", v.Stage, v.Event, v.Affected.ID, strings.Join(peers, " "))
}

func TestDockDeltaAudit(t *testing.T) {
	raw := `{"stage":"reschedule","affected":{"id":"qc"},"currentDevices":[{"node":"lab/book","cpu":4,"slots":2,"eligible":true,"fingerprint":"private"}]}`
	got := dockModelView("继续上轮，以下仅列出本轮变动，未列出的步骤和数据沿用前文。\n" + raw)
	if got != dockModelView(raw) || !strings.Contains(got, "lab/book(4/2,true)") || strings.Contains(got, "private") {
		t.Fatal("missing or unsafe model trace")
	}
}

// Simulate a second load change while the planner is choosing a peer.
// The stale decision must be re-evaluated before work leaves the leader.
func TestDockStaleChoiceAndKeepOwner(t *testing.T) {
	var original, preferred, decisions, runs atomic.Int32
	original.Store(2)
	preferred.Store(2)
	a := planNode(t, "sinan", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "navigator":
			original.Store(1)
			return `{"steps":[{"id":"qc","node":"lab/first","check":"签收"}]}`, nil
		case "reschedule":
			var view struct{ CurrentDevices []deviceStatus }
			if json.Unmarshal([]byte(in.Goal), &view) != nil {
				return "", c.ErrInvalid
			}
			fresh := availableSlots(view.CurrentDevices)
			if fresh["lab/first"] != 1 || fresh["lab/other"] != 2 {
				return "", c.ErrConflict
			}
			switch decisions.Add(1) {
			case 1:
				if fresh["lab/second"] != 2 {
					return "", c.ErrConflict
				}
				preferred.Store(1)
				return `{"node":"lab/second","reason":"two free slots"}`, nil
			case 2:
				if fresh["lab/second"] != 1 {
					return "", c.ErrConflict
				}
				return `{"node":"lab/first","reason":"one slot sufficient"}`, nil
			}
		case "reconcile":
			if strings.Contains(in.Goal, "receipt-ok") {
				return `{"answer":"done"}`, nil
			}
		}
		return "", c.ErrInvalid
	}))
	var peers []string
	for _, name := range []string{"first", "second", "other"} {
		b := planNode(t, name, modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
			runs.Add(1)
			if name != "first" {
				return "", c.ErrConflict
			}
			return "receipt-ok", nil
		}))
		limit := 2
		_, err := b.engine.Send(rhyax.Command{Op: "axonLimit", AxonLimit: &limit})
		mustPlan(t, err)
		b.host.Profile = func() c.Resources {
			r := b.localResources()
			if name == "first" {
				r.Slots = int(original.Load())
			}
			if name == "second" {
				r.Slots = int(preferred.Load())
			}
			return r
		}
		grantPlan(t, a, b, "质检")
		peers = append(peers, b.host.Node)
	}
	p := runPlan(t, a, peers...)
	if p.Answer != "done" || len(p.Takeovers) != 0 || runs.Load() != 1 || decisions.Load() != 2 {
		t.Fatalf("stale choice: %d decisions, %d runs, %v", decisions.Load(), runs.Load(), p.Events)
	}
}

func TestDockCompetition(t *testing.T) {
	var reviews atomic.Int32
	m := func(name string) rhyax.Model {
		return modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
			if name != "sinan" {
				var job bridge.TextWork
				if json.Unmarshal([]byte(in.Goal), &job) != nil {
					return "", c.ErrInvalid
				}
				if name == "fir" && len(job.Inputs) == 4 && strings.Contains(job.Inputs["s5"], "31.4") {
					return "signed 86 and 53", nil
				}
				if name == "quay" && len(job.Inputs) == 2 && strings.Contains(job.Inputs["rates"], "47.50") {
					return "217.35", nil
				}
				return "", fmt.Errorf("unexpected delegate %s", name)
			}
			if summary := dockModelView(in.Goal); summary != "" {
				fmt.Println(summary)
			}
			switch in.Role {
			case "navigator":
				if strings.Contains(in.Goal, "continueFrom") {
					return `{"steps":[{"id":"rates","node":"lab/dew","depends":["qc"],"check":"运费附表","requires":{"material":"运费附表.f4"}},{"id":"haul","node":"lab/quay","check":"物流","depends":["qc","rates"]}]}`, nil
				}
				return `{"steps":[{"id":"s3","node":"lab/mist","check":"3","requires":{"sample":"lab07.S3"}},{"id":"s5","node":"lab/fern","check":"5","requires":{"sample":"lab07.S5"}},{"id":"policy","node":"lab/oak","check":"仓储验收手册","requires":{"material":"验收手册.g2"}},{"id":"table","node":"lab/bay","check":"批次明细","requires":{"material":"批次明细.b7"}},{"id":"qc","node":"lab/pine","check":"签收","depends":["s3","s5","policy","table"]}]}`, nil
			case "reschedule":
				var a struct{ CurrentDevices []deviceStatus }
				if json.Unmarshal([]byte(in.Goal), &a) != nil {
					return "", c.ErrInvalid
				}
				var best deviceStatus
				count := 0
				for _, r := range a.CurrentDevices {
					if r.Eligible {
						count++
						if r.Slots > best.Slots {
							best = r
						}
					}
				}
				if count < 2 {
					return "", fmt.Errorf("need multiple qualified choices")
				}
				reviews.Add(1)
				return `{"node":"` + best.Node + `","reason":"free capacity"}`, nil
			case "reconcile":
				if strings.Contains(in.Goal, "217.35") {
					return `{"answer":"ok"}`, nil
				}
			}
			return "", c.ErrInvalid
		})
	}
	p, _ := runDock(t, m, &dockCompetition{})
	if p.Answer != "ok" || reviews.Load() != 3 || len(p.Takeovers) != 3 {
		t.Fatal("decisions", reviews.Load(), p.Takeovers)
	}
}
