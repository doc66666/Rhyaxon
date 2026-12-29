//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

const settlement = `为今晚两家门店做一份简短结算。请两家门店分别核对自己的账，把结果交财务复核。东店卖了12份，每份18元，全额退了2份，店铺另承担优惠6元，每份成本8元。西店卖了15份，每份16元，全额退了3份，另承担优惠12元，每份成本7元。退货不计成本，优惠按店只扣一次。给出每店净收入与毛利，合计净收入、毛利和整体毛利率（保留两位小数），判断是否达到54%的目标，并指出毛利更高的店。`

type modelFunc func(context.Context, rhyax.Input) (string, error)

func (m modelFunc) Name() string                                                 { return "plan-test" }
func (m modelFunc) Generate(ctx context.Context, in rhyax.Input) (string, error) { return m(ctx, in) }
func mustPlan(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func planNode(t *testing.T, id string, model rhyax.Model) *station {
	t.Helper()
	return planNodeAt(t, id, model, t.TempDir())
}
func planNodeAt(t *testing.T, id string, model rhyax.Model, dir string) *station {
	t.Helper()
	e, err := rhyax.New("", model)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	s := localStation(e, "lab/"+id)
	mustPlan(t, s.connect(dir, "127.0.0.1:0"))
	t.Cleanup(func() { s.link.Close() })
	return s
}
func pairPlan(t *testing.T, a, b *station) {
	t.Helper()
	pair := func(s *station, op string, input any) any {
		raw, err := json.Marshal(input)
		mustPlan(t, err)
		result, err := s.action(t.Context(), request{Op: op, Payload: raw})
		mustPlan(t, err)
		return result
	}
	pair(a, "complete", pair(b, "accept", pair(a, "invite", nil)))
}
func grantPlan(t *testing.T, a, b *station, tags ...string) bridge.Share {
	t.Helper()
	pairPlan(t, a, b)
	r, err := b.action(t.Context(), request{Op: "allowPlan", Peer: a.host.Node, Tags: tags})
	mustPlan(t, err)
	return r.(bridge.Share)
}
func runPlan(t *testing.T, a *station, ids ...string) planProgress {
	t.Helper()
	input, _ := json.Marshal(planInput{Goal: settlement, Peers: ids})
	start := time.Now()
	id, err := a.action(t.Context(), request{Op: "plan", Payload: input})
	mustPlan(t, err)
	if time.Since(start) > time.Second {
		t.Fatal("submission blocked on work")
	}
	v := a.plans.items[0]
	if id != v.view.ID {
		t.Fatal("id mismatch")
	}
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(210 * time.Second):
		t.Fatal("plan stalled")
	}
	snapshot := v.snapshot()
	b, _ := json.Marshal(snapshot)
	t.Logf("wall=%v plan=%s", time.Since(start).Round(time.Millisecond), b)
	return snapshot
}
func blockSlots(t *testing.T, a *station) {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	limit := 2
	_, err := a.engine.Send(rhyax.Command{Op: "axonLimit", AxonLimit: &limit})
	mustPlan(t, err)
	for a.engine.FreeSlots() > 0 {
		_, err := a.engine.NewPlanLane().Start(ctx, "delegate", "test", "hold")
		mustPlan(t, err)
	}
}
func hold(ctx context.Context, in rhyax.Input) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

// Drop a real TLS reply after execution began; do not fake the lookup.
type lostReply struct {
	link
	dropped atomic.Bool
	queries atomic.Int32
}

func (d *lostReply) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	receipt, err := d.link.Send(ctx, p, r)
	if r.Capability == bridge.PlanCapability && err == nil && !d.dropped.Swap(true) {
		return c.Receipt{}, c.ErrOffline
	}
	return receipt, err
}
func (d *lostReply) Query(ctx context.Context, p c.Principal, o c.Operation) (c.Receipt, error) {
	d.queries.Add(1)
	return d.link.Query(ctx, p, o)
}

func TestNavigatorMesh(t *testing.T) {
	var bad, good, west, finance, review atomic.Int32
	var seen sync.WaitGroup
	seen.Add(2)
	ready := make(chan struct{})
	go func() { seen.Wait(); close(ready) }()
	a := planNode(t, "sinan", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			if strings.Contains(in.Goal, "lab/busy") {
				return "", errors.New("busy node listed")
			}
			return `{"steps":[{"id":"fin","node":"lab/finance","check":"combine","depends":["east","west"]},{"id":"east","node":"lab/failing","check":"E","requires":{"tags":["east"]}},{"id":"west","node":"lab/west","check":"W"}]}`, nil
		}
		if review.Add(1) == 1 {
			return `{"redo":"east","feedback":"correct"}`, nil
		}
		if !strings.Contains(in.Goal, "corrected total") {
			return "", errors.New("stale dependent")
		}
		return `{"answer":"ok"}`, nil
	}))
	broken := planNode(t, "failing", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		bad.Add(1)
		seen.Done()
		select {
		case <-ready:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return "", errors.New("fixture exception")
	}))
	east := planNode(t, "east", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if good.Add(1) == 2 && strings.Contains(in.Goal, "correct") {
			return "fixed", nil
		}
		return "initial", nil
	}))
	w := planNode(t, "west", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		west.Add(1)
		seen.Done()
		select {
		case <-ready:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return "unchanged", nil
	}))
	f := planNode(t, "finance", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		finance.Add(1)
		var job bridge.TextWork
		if json.Unmarshal([]byte(in.Goal), &job) != nil || job.Inputs["west"] != "unchanged" {
			return "", errors.New("missing handoff")
		}
		if job.Inputs["east"] == "fixed" {
			return "corrected total", nil
		}
		return "total", nil
	}))
	busy := planNode(t, "busy", modelFunc(hold))
	blockSlots(t, busy)
	grantPlan(t, a, broken, "east")
	grantPlan(t, a, east, "east")
	grantPlan(t, a, w, "west")
	grantPlan(t, a, f, "finance")
	grantPlan(t, a, busy, "east")
	d := &lostReply{link: a.link}
	a.link = d
	p := runPlan(t, a, "lab/busy", "lab/west", "lab/failing", "lab/east", "lab/finance")
	if p.Phase != "completed" || p.Answer != "ok" || !d.dropped.Load() || d.queries.Load() == 0 || bad.Load() != 1 || west.Load() != 1 || good.Load() != 2 || finance.Load() != 2 || review.Load() != 2 {
		t.Fatalf("incorrect execution: %d %d %d %d %d", bad.Load(), west.Load(), good.Load(), finance.Load(), review.Load())
	}
}

func TestPlanGrantLedger(t *testing.T) {
	var calls atomic.Int32
	a := planNode(t, "boss", offline{})
	b := planNode(t, "worker", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) { calls.Add(1); return "delivered", nil }))
	pairPlan(t, a, b)
	share, err := b.host.Publish(t.Context(), a.host.Node, []string{"east"})
	mustPlan(t, err)
	r := c.Request{ProtocolVersion: c.Version, From: a.host.Node, To: b.host.Node, TaskID: "one", Provider: "host", Capability: bridge.PlanCapability, CapabilityVersion: 1, GrantRef: share.ID, StepID: "check", AttemptID: "01", PlanVersion: 1, MessageID: "msg", OperationID: bridge.PlanPrefix + "op", ExpiresAt: time.Now().Add(time.Minute), Arguments: json.RawMessage(`{"instruction":"hello"}`)}
	send := func() (c.Receipt, error) { return a.link.Send(t.Context(), a.host.OwnerFor(r.TaskID), r) }
	if _, err = send(); !errors.Is(err, c.ErrDenied) {
		t.Fatal("profile implied consent", err)
	}
	share, err = b.host.AllowPlan(t.Context(), a.host.Node, []string{"east"})
	mustPlan(t, err)
	r.GrantRef = share.ID
	r.Capability = bridge.ProjectCapability
	r.Arguments = json.RawMessage(`{"project":true,"instruction":"run"}`)
	if _, err = send(); !errors.Is(err, c.ErrDenied) {
		t.Fatal("text grant allowed project tools", err)
	}
	r.Capability = bridge.PlanCapability
	r.Arguments = json.RawMessage(`{"instruction":"hello"}`)
	if rec, err := send(); err != nil || rec.Status != c.Accepted {
		t.Fatal(rec, err)
	}
	for range 3 {
		_, err = send()
		mustPlan(t, err)
	}
	r.AttemptID = "02"
	if _, err = send(); !errors.Is(err, c.ErrConflict) {
		t.Fatal("conflicting replay", err)
	}
	r.TaskID = "two"
	if _, err = send(); !errors.Is(err, c.ErrDenied) {
		t.Fatal("second task", err)
	}
	// Admission precedes the Git start checkpoint. Wait for the real
	// result before revoking so cancellation cannot hide a duplicate.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		rec, err := a.link.Query(t.Context(), a.host.OwnerFor("one"), r.Operation())
		mustPlan(t, err)
		if rec.Status == c.Committed {
			break
		}
		if rec.Status != c.Accepted || time.Now().After(deadline) {
			t.Fatal("missing completion", rec)
		}
	}
	b.host.Revoke(share.ID)
	if _, err = a.link.Query(t.Context(), a.host.OwnerFor("one"), r.Operation()); err == nil || calls.Load() != 1 {
		t.Fatal("revocation or duplicate execution", err, calls.Load())
	}
}

func TestPlanSteerRecovery(t *testing.T) {
	const correction = "优惠改为八元"
	started := make(chan struct{})
	var first, second atomic.Int32
	lead := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			return `{"steps":[{"id":"east","node":"lab/primary","check":"核账"}]}`, nil
		}
		if strings.Count(in.Goal, correction) != 1 || !strings.Contains(in.Goal, "corrected-result") {
			return "", errors.New("lost user amendment at review")
		}
		if in.Context != "" || strings.Contains(in.Goal, `"steps"`) || strings.Contains(in.Goal, `"requirements"`) {
			return "", errors.New("draft plan leaked into the delivery snapshot")
		}
		return `{"answer":"ok"}`, nil
	}))
	primary := planNode(t, "primary", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if first.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		}
		if !strings.Contains(in.Guidance, correction) {
			return "unamended", nil
		}
		return "", errors.New("worker failed after applying guidance")
	}))
	backup := planNode(t, "spare", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		second.Add(1)
		var work bridge.TextWork
		if json.Unmarshal([]byte(in.Goal), &work) != nil || !slices.Equal(work.Changes, []string{correction}) {
			return "", errors.New("lost user amendment at spare")
		}
		return "corrected-result", nil
	}))
	grantPlan(t, lead, primary, "east")
	grantPlan(t, lead, backup, "east")
	id, err := lead.startPlan(planInput{Goal: "核算东店优惠", Peers: []string{"lab/primary", "lab/spare"}})
	mustPlan(t, err)
	v := lead.plans.items[0]
	defer v.cancel()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var attempt string
	for attempt == "" {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
			attempt = v.snapshot().Targets["east"]
		}
	}
	if err := lead.guidePlan(ctx, id, "east", "lab/primary", "superseded", correction); !errors.Is(err, c.ErrConflict) {
		t.Fatal("stale attempt accepted", err)
	}
	if err := lead.guidePlan(ctx, id, "east", "lab/spare", attempt, correction); !errors.Is(err, c.ErrConflict) {
		t.Fatal("wrong peer accepted", err)
	}
	mustPlan(t, lead.guidePlan(ctx, id, "east", "lab/primary", attempt, correction))
	select {
	case <-v.done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	progress := v.snapshot()
	if progress.Phase != "completed" || progress.Answer != "ok" || first.Load() != 2 || second.Load() != 1 {
		t.Fatal(progress, first.Load(), second.Load())
	}
	if err := lead.guidePlan(ctx, id, "east", "lab/primary", attempt, correction); !errors.Is(err, c.ErrConflict) {
		t.Fatal("finished attempt accepted", err)
	}
}

func TestPlanBlockedReason(t *testing.T) {
	var calls atomic.Int32
	a := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		return `{"steps":[{"id":"store","node":"lab/east","check":"check sales"}]}`, nil
	}))
	b := planNode(t, "east", modelFunc(func(context.Context, rhyax.Input) (string, error) {
		calls.Add(1)
		return "BLOCKED: 缺少退货数量", nil
	}))
	grantPlan(t, a, b, "east")
	p := runPlan(t, a, "lab/east")
	if p.Phase != "blocked" || calls.Load() != 1 || !strings.Contains(p.Answer, "缺少退货数量") {
		t.Fatal("lost worker diagnosis", p)
	}
}

func TestPlanOfflineSpecialist(t *testing.T) {
	var primary *station
	var wrong, backup atomic.Int32
	a := planNode(t, "lead", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			// Drop the selected node AFTER discovery, BEFORE admission. The
			// planner chose a store by name and did not repeat its tags.
			_ = primary.link.Close()
			return `{"steps":[{"id":"store","node":"lab/primary","check":"east totals"}]}`, nil
		}
		return `{"answer":"done"}`, nil
	}))
	primary = planNode(t, "primary", offline{})
	w := planNode(t, "aaa", modelFunc(func(context.Context, rhyax.Input) (string, error) { wrong.Add(1); return "wrong", nil }))
	e := planNode(t, "backup", modelFunc(func(context.Context, rhyax.Input) (string, error) { backup.Add(1); return "east", nil }))
	grantPlan(t, a, primary, "east")
	grantPlan(t, a, w, "west")
	grantPlan(t, a, e, "east")
	p := runPlan(t, a, "lab/primary", "lab/aaa", "lab/backup")
	if p.Phase != "completed" || wrong.Load() != 0 || backup.Load() != 1 || p.Steps[0].Node != "lab/backup" {
		t.Fatal("incorrect fallback", p)
	}
}

// The first result arrives, but the second node becomes unreachable just
// after admission. A compatible spare must not duplicate its work.
type missingResult struct {
	link
	lookups atomic.Int32
}

func (l *missingResult) Query(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	if op.To == "lab/primary" {
		l.lookups.Add(1)
		return c.Receipt{}, c.ErrOffline
	}
	return l.link.Query(ctx, p, op)
}

func TestPlanUnknownReceipt(t *testing.T) {
	var calls, spare atomic.Int32
	a := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		return `{"steps":[{"id":"one","node":"lab/start","check":"prepare"},{"id":"two","node":"lab/primary","check":"process","depends":["one"]}]}`, nil
	}))
	seed := planNode(t, "start", modelFunc(func(context.Context, rhyax.Input) (string, error) { return "first result", nil }))
	primary := planNode(t, "primary", modelFunc(func(context.Context, rhyax.Input) (string, error) { calls.Add(1); return "completed", nil }))
	backup := planNode(t, "backup", modelFunc(func(context.Context, rhyax.Input) (string, error) { spare.Add(1); return "duplicate", nil }))
	grantPlan(t, a, seed, "seed")
	grantPlan(t, a, primary, "worker")
	grantPlan(t, a, backup, "worker")
	l := &missingResult{link: a.link}
	a.link = l
	p := runPlan(t, a, "lab/start", "lab/primary", "lab/backup")
	if p.Phase != "blocked" || p.State["two"] != "uncertain" || p.Partial["one"] != "first result" || calls.Load() != 1 || spare.Load() != 0 || l.lookups.Load() < 2 {
		t.Fatalf("unknown receipt was replayed or partial output lost: %+v", p)
	}
}

// Opt-in, no API key in command arguments. The same model runs on each
// active station, using the existing Responses API adapter. One provider per run.
func TestLiveNavigator(t *testing.T) {
	provider := os.Getenv("RHYAX_NAV_TRIAL")
	if provider == "" {
		t.Skip("explicit opt-in only")
	}
	var model, base string
	switch provider {
	case "deepseek":
		model, base = "deepseek-flash", "https://api.deepseek.com"
	case "openai":
		model, base = "gpt-6.2-sol", "https://api.openai.com/v1"
	default:
		t.Fatal("invalid provider")
	}
	key := os.Getenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("no key")
	}
	var mu sync.Mutex
	var usage rhyax.Usage
	var completed []string
	makeNode := func(name string) *station {
		m, err := rhyax.NewChatModel(base, model, key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "low", false))
		return planNode(t, name, modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
			start := time.Now()
			text, err := m.Generate(ctx, in)
			mu.Lock()
			defer mu.Unlock()
			u := in.Usage
			usage.Calls += u.Calls
			usage.Reported += u.Reported
			usage.Tokens += u.Tokens
			usage.CacheHit += u.CacheHit
			usage.CacheMiss += u.CacheMiss
			usage.CacheWrite += u.CacheWrite
			if in.Role == "delegate" && err == nil {
				completed = append(completed, name)
			}
			t.Logf("node=%s role=%s elapsed=%s tokens=%d hit=%d miss=%d write=%d resumed=%d summaries=%d error=%v result=%s", name, in.Role, time.Since(start).Round(time.Millisecond), u.Tokens, u.CacheHit, u.CacheMiss, u.CacheWrite, u.Reuse.Reworks, u.Summaries, err, text)
			return text, err
		}))
	}
	a := makeNode("sinan")
	for _, pair := range [][2]string{{"east", "东店"}, {"west", "西店"}, {"finance", "财务"}} {
		node := makeNode(pair[0])
		grantPlan(t, a, node, pair[1])
	}
	busy := planNode(t, "busy", modelFunc(hold))
	blockSlots(t, busy)
	grantPlan(t, a, busy, "东店", "西店", "财务")
	p := runPlan(t, a, "lab/busy", "lab/west", "lab/east", "lab/finance")
	mu.Lock()
	defer mu.Unlock()
	fmt.Printf("model=%s calls=%d reported=%d tokens=%d hit=%d miss=%d write=%d completed=%v\n", model, usage.Calls, usage.Reported, usage.Tokens, usage.CacheHit, usage.CacheMiss, usage.CacheWrite, completed)
	if p.Phase != "completed" || !slices.Contains(completed, "east") || !slices.Contains(completed, "west") || !slices.Contains(completed, "finance") {
		t.Error("check coverage/result")
	}
}
