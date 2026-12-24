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
)

const galleryGoal = "给科技展做一份模拟闭馆值班交接单。请现场调度岗根据展柜温控规程和 S3、S5 两个展柜的最新模拟补测，判断各自要不要开风机。另请物资保障岗独立按备件清单核算 4 套夜班应急包需要多少节电池、现有库存够不够。最终由值班主管签发一张合并的交接单，列出依据和数据来源。"

type swarmTrace struct {
	mu                                        sync.Mutex
	start                                     time.Time
	reads, bytes, dispatch, offers, cur, peak int
	paths                                     []string
	lost, drop                                atomic.Bool
	invalid                                   bool
}
type swarmLink struct {
	link
	trace *swarmTrace
}

func (w *swarmLink) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	d := w.trace
	if r.Capability == bridge.PlanCapability {
		var work bridge.TextWork
		if json.Unmarshal(r.Arguments, &work) != nil {
			return c.Receipt{}, c.ErrInvalid
		}
		d.mu.Lock()
		d.dispatch++
		if len(work.Inputs) > 0 || work.Swarm == nil || work.Swarm.Ticket == "" {
			d.invalid = true
		}
		fmt.Printf("%d send %s %s refs=%d sample=%s material=%s\n", time.Since(d.start).Milliseconds(), r.StepID, r.To, len(work.Reads), work.Requires.Sample, work.Requires.Material)
		d.mu.Unlock()
	}
	rec, err := w.link.Send(ctx, p, r)
	if err != nil {
		if r.Capability == "swarm.offer" {
			var q bridge.SwarmOffer
			_ = json.Unmarshal(r.Arguments, &q)
			fmt.Printf("offer rejected node=%s sample=%s material=%s err=%v\n", r.To, q.Requires.Sample, q.Requires.Material, err)
		}
		return rec, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch r.Capability {
	case "swarm.offer":
		d.offers++
	case bridge.PlanCapability:
		if rec.Status == c.Accepted {
			d.cur++
			d.peak = max(d.peak, d.cur)
			if d.drop.Load() && d.lost.CompareAndSwap(false, true) {
				return c.Receipt{}, c.ErrOffline
			}
		}
	case "project.chunk":
		var b []byte
		if rec.Result == nil || json.Unmarshal(rec.Result.Data, &b) != nil || strings.Contains(string(b), privateCanary) {
			d.invalid = true
		}
		d.reads++
		d.bytes += len(b)
		d.paths = append(d.paths, r.To+"->"+r.From)
		fmt.Printf("%d direct %s -> %s %dB\n", time.Since(d.start).Milliseconds(), r.To, r.From, len(b))
	}
	return rec, nil
}
func (w *swarmLink) Query(ctx context.Context, p c.Principal, o c.Operation) (c.Receipt, error) {
	rec, err := w.link.Query(ctx, p, o)
	if err == nil && rec.Status == c.Committed {
		d := w.trace
		d.mu.Lock()
		defer d.mu.Unlock()
		d.cur--
		var choice swarmDecision
		if rec.Result != nil && json.Unmarshal([]byte(rec.Result.Summary), &choice) == nil && choice.Action != "" {
			fmt.Printf("%d decision %s %s node=%s requests=%d\n", time.Since(d.start).Milliseconds(), o.To, choice.Action, choice.Node, len(choice.Requests))
		}
	}
	return rec, err
}

func swarmStart(t *testing.T, a *station, input planInput) *voyage {
	t.Helper()
	raw, _ := json.Marshal(input)
	id, err := a.action(t.Context(), request{Op: "plan", Payload: raw})
	mustPlan(t, err)
	return a.plans.get(id.(string))
}
func awaitSwarm(t *testing.T, v *voyage) planProgress {
	t.Helper()
	select {
	case <-v.done:
	case <-time.After(5 * time.Minute):
		v.cancel()
		t.Fatal("swarm timed out")
	}
	p := v.snapshot()
	fmt.Printf("swarm %s steps=%d events=%v answer=%s\n", p.Phase, len(p.Steps), p.Events, p.Answer)
	return p
}

func gallery(t *testing.T, model func(string) rhyax.Model, drop bool) (planProgress, *swarmTrace) {
	t.Helper()
	a := planNode(t, "desk", offline{})
	trace := &swarmTrace{}
	trace.drop.Store(drop)
	var nodes []*station
	input := planInput{Swarm: true, Goal: galleryGoal, Entry: "lab/field"}
	for _, spec := range []struct{ name, role, point, book, version, body string }{
		{"field", "现场调度", "", "", "", ""},
		{"north", "展柜温度", "S3", "", "", ""},
		{"south", "展柜温度", "S5", "", "", ""},
		{"book", "展柜温控规程", "", "展柜温控规程", "V3", "展柜温控规程：最新模拟补测达到或超过 31.0 °C 的展柜开风机，其余保持关闭。每个展柜独立判断。"},
		{"stock", "备件清单", "", "备件清单", "K2", "备件清单：每套夜班应急包需 6 节电池。电池现有库存 21 节，所有电池均可用。"},
		{"supply", "物资保障", "", "", "", ""},
		{"chief", "值班主管", "", "", "", ""},
	} {
		b := planNode(t, spec.name, model(spec.name))
		pairPlan(t, a, b)
		for _, other := range nodes {
			pairPlan(t, b, other)
		}
		grant := request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{spec.role}}
		if spec.point != "" {
			sensor, err := b.registerPoint(t.Context(), spec.point)
			mustPlan(t, err)
			grant.Devices = []string{sensor.Ref}
			go b.peripherals.watch(t.Context())
		}
		if spec.book != "" {
			dir := t.TempDir()
			manifest, _ := json.Marshal(map[string]any{"collection": spec.book, "current": spec.version, "guides": map[string]string{spec.version: "current.md"}})
			mustPlan(t, os.WriteFile(filepath.Join(dir, "guides.json"), manifest, 0600))
			mustPlan(t, os.WriteFile(filepath.Join(dir, "current.md"), []byte("# "+spec.book+"\n\n## 1.1 "+spec.book+"\n\n"+spec.body+"\n"), 0600))
			mustPlan(t, os.WriteFile(filepath.Join(dir, "private.md"), []byte(privateCanary), 0600))
			unmount, err := b.mountGuides(t.Context(), filepath.Join(dir, "guides.json"))
			mustPlan(t, err)
			t.Cleanup(unmount)
			grant.Material = b.localResources().Material
		}
		_, err := b.action(t.Context(), grant)
		mustPlan(t, err)
		nodes = append(nodes, b)
		input.Peers = append(input.Peers, b.host.Node)
	}
	for _, n := range append(nodes, a) {
		n.link = &swarmLink{n.link, trace}
	}
	trace.start = time.Now()
	v := swarmStart(t, a, input)
	p := awaitSwarm(t, v)
	fmt.Printf("metrics ms=%d offers=%d sent=%d read=%d bytes=%d peakOutstanding=%d invalid=%t moves=%d\n", time.Since(trace.start).Milliseconds(), trace.offers, trace.dispatch, trace.reads, trace.bytes, trace.peak, trace.invalid, len(v.recovery.Swarm.Moves))
	if p.Phase != "completed" || !p.Swarm || trace.invalid || trace.dispatch != len(p.Steps) || trace.offers != trace.dispatch || !slices.ContainsFunc(p.Steps, func(st c.PlanStep) bool { return st.Node == "lab/chief" }) {
		t.Error("incomplete workflow")
	}
	return p, trace
}

func TestSwarmGallery(t *testing.T) { galleryScript(t, nil) }

func galleryScript(t *testing.T, supply rhyax.Model) *swarmTrace {
	m := func(name string) rhyax.Model {
		if supply != nil && name == "supply" {
			return supply
		}
		return modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
			var w bridge.TextWork
			if json.Unmarshal([]byte(in.Goal), &w) != nil || w.Swarm == nil || w.Swarm.Ticket != "" || w.Swarm.Self != "lab/"+name || len(w.Reads) > 0 || strings.Contains(in.Goal, privateCanary) {
				return "", errors.New("unexpected input")
			}
			switch name {
			case "field":
				if len(w.Inputs) == 0 {
					return `{"action":"gather","text":"等待展柜补测和应急包核算","requests":[{"kind":"consult","node":"lab/north","question":"S3","requires":{"sample":"lab07.S3"}},{"kind":"consult","node":"lab/south","question":"S5","requires":{"sample":"lab07.S5"}},{"kind":"consult","node":"lab/book","question":"展柜温控规程","requires":{"material":"展柜温控规程.v3"}},{"kind":"delegate","node":"lab/supply","question":"核算4套夜班应急包"}]}`, nil
				}
				for _, fact := range []string{"29.9", "31.4", "V3/1.1", "差3节"} {
					if !strings.Contains(in.Goal, fact) {
						return "", c.ErrInvalid
					}
				}
				return `{"action":"handoff","node":"lab/chief","text":"按 V3，S3 29.9 关闭，S5 31.4 开启。按 K2，24 节需用量，差3节。"}`, nil
			case "supply":
				if len(w.Inputs) == 0 {
					return `{"action":"gather","text":"需查电池","requests":[{"kind":"consult","node":"lab/stock","question":"夜班应急包电池库存","requires":{"material":"备件清单.k2"}}]}`, nil
				}
				if len(w.Inputs) == 1 && strings.Contains(in.Goal, "K2/1.1") && strings.Contains(in.Goal, "21") {
					return `{"action":"complete","text":"按 K2，需24节，库存21节，差3节"}`, nil
				}
			case "chief":
				if len(w.Inputs) == 1 && strings.Contains(in.Goal, "差3节") {
					return `{"action":"complete","text":"签发 S3 关，S5 开，电池差3节"}`, nil
				}
			}
			return "", c.ErrInvalid
		})
	}
	p, tr := gallery(t, m, true)
	if p.Answer != "签发 S3 关，S5 开，电池差3节" || !tr.lost.Load() || tr.peak < 2 || tr.reads != 6 || !slices.Contains(tr.paths, "lab/stock->lab/supply") || !slices.Contains(tr.paths, "lab/field->lab/chief") {
		t.Fatal(tr.paths)
	}
	return tr
}

// Exercise the full wire transcript, not just Input.Goal. An identical query
// and a differently worded query that returns the very same passage should
// cost no second content transfer and must not reset working memory.
func TestSwarmRepeatedLookup(t *testing.T) {
	for _, paraphrase := range []bool{false, true} {
		t.Run(fmt.Sprintf("paraphrase=%t", paraphrase), func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					fmt.Fprint(w, `{"data":[]}`)
					return
				}
				var req struct {
					Messages []struct{ Role, Content string }
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				n := calls.Add(1)
				var text strings.Builder
				for _, m := range req.Messages {
					text.WriteString(m.Content)
				}
				transcript := text.String()
				if n > 1 && (strings.Count(transcript, "电池现有库存 21 节") != 1 || !strings.Contains(transcript, "需 6 节电池") || !strings.Contains(transcript, "核算4套") || strings.Contains(transcript, "ticket")) {
					t.Errorf("lost transcript on return %d: %s", n, transcript)
				}
				query := "夜班应急包电池库存"
				if paraphrase && n == 2 {
					query = "电池库存和每套用量"
				}
				out := `{"action":"gather","text":"查原文","requests":[{"kind":"consult","node":"lab/stock","question":"` + query + `","requires":{"material":"备件清单.k2"}}]}`
				if n >= 3 {
					if !strings.Contains(transcript, "没有新增资料") {
						t.Error("repeat not detected")
					}
					out = `{"action":"complete","text":"按 K2，需24节，库存21节，差3节"}`
				}
				raw, _ := json.Marshal(out)
				fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%s}}]}`, raw)
			}))
			defer srv.Close()
			m, err := rhyax.NewChatModel(srv.URL, "offline-swarm", "")
			mustPlan(t, err)
			trace := galleryScript(t, m)
			want := 10
			if paraphrase {
				want++
			}
			if calls.Load() != 3 || trace.dispatch != want {
				t.Fatal(calls.Load(), trace.dispatch)
			}
		})
	}
}

func TestSwarmSameDeviceJoin(t *testing.T) {
	a := planNode(t, "root", offline{})
	b := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		var w bridge.TextWork
		if json.Unmarshal([]byte(in.Goal), &w) != nil {
			return "", c.ErrInvalid
		}
		switch {
		case len(w.Inputs) == 0:
			return `{"action":"gather","text":"等待回报","requests":[{"kind":"delegate","node":"lab/other","question":"处理分支"}]}`, nil
		case strings.Contains(w.Inputs["1.1"], "请确认"):
			return `{"action":"complete","text":"已确认"}`, nil
		case strings.Contains(w.Inputs["1.1.h"], "已确认"):
			return `{"action":"complete","text":"已汇总"}`, nil
		}
		return "", c.ErrInvalid
	}))
	d := planNode(t, "other", modelFunc(func(context.Context, rhyax.Input) (string, error) {
		return `{"action":"handoff","text":"请确认","node":"lab/lead"}`, nil
	}))
	pairPlan(t, b, d)
	for _, worker := range []*station{b, d} {
		pairPlan(t, a, worker)
		_, err := worker.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node})
		mustPlan(t, err)
	}
	trace := &swarmTrace{start: time.Now()}
	for _, n := range []*station{a, b, d} {
		n.link = &swarmLink{n.link, trace}
	}
	p := awaitSwarm(t, swarmStart(t, a, planInput{Goal: "汇总", Entry: "lab/lead", Peers: []string{"lab/lead", "lab/other"}, Swarm: true}))
	if p.Phase != "completed" || p.Answer != "已汇总" || trace.invalid || trace.reads != 1 || trace.dispatch != 4 {
		t.Fatal(p)
	}
}

func TestSwarmScope(t *testing.T) {
	a, b := planNode(t, "origin", offline{}), planNode(t, "agent", offline{})
	plain := grantPlan(t, a, b)
	q := bridge.SwarmOffer{Task: "root", Step: "1", Kind: "worker"}
	var ticket string
	offer := func(g bridge.Share) error {
		return a.host.Call(t.Context(), a.link, b.host.Node, g, "swarm.offer", q, &ticket)
	}
	if offer(plain) == nil {
		t.Fatal("ordinary plan allowed swarm")
	}
	if _, err := b.host.AllowSwarm(t.Context(), "elsewhere/origin", nil, "", nil); err == nil {
		t.Fatal("cross owner")
	}
	v, err := b.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node})
	mustPlan(t, err)
	g := v.(bridge.Share)
	q.Kind = "consult"
	q.Requires.Sample = "lab07.S3"
	if offer(g) == nil {
		t.Fatal("ungranted sensor")
	}
	q.Kind = "worker"
	q.Requires.Sample = ""
	mustPlan(t, offer(g))
	prev := ticket
	mustPlan(t, offer(g))
	if prev == "" || ticket != prev {
		t.Fatal("lost idempotency")
	}
	q.Task = "other"
	if offer(g) == nil {
		t.Fatal("reused outside task")
	}
	q.Task = "root"
	q.Kind = "consult"
	if offer(g) == nil {
		t.Fatal("changed accepted offer")
	}
	q.Kind = "worker"
	b.host.Revoke(g.ID)
	if offer(g) == nil {
		t.Fatal("revoked")
	}
}

func TestSwarmLocalResourceAndGuide(t *testing.T) {
	a := planNode(t, "origin", offline{})
	const update = "保留一位小数"
	var calls atomic.Int32
	started := make(chan struct{})
	b := planNode(t, "sensor", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch calls.Add(1) {
		case 1:
			if !strings.Contains(in.Goal, "lab07.S3") {
				return "", c.ErrDenied
			}
			return `{"action":"gather","text":"查本机","requests":[{"kind":"consult","node":"lab/sensor","question":"S3","requires":{"sample":"lab07.S3"}}]}`, nil
		case 2:
			if !strings.Contains(in.Goal, "29.9") {
				return "", c.ErrInvalid
			}
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		default:
			if !strings.Contains(in.Guidance, update) {
				return "", c.ErrInvalid
			}
			return `{"action":"complete","text":"模拟值 29.9 °C"}`, nil
		}
	}))
	pairPlan(t, a, b)
	sensor, err := b.registerPoint(t.Context(), "S3")
	mustPlan(t, err)
	go b.peripherals.watch(t.Context())
	_, err = b.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node, Devices: []string{sensor.Ref}})
	mustPlan(t, err)
	trace := &swarmTrace{start: time.Now()}
	a.link = &swarmLink{a.link, trace}
	v := swarmStart(t, a, planInput{Goal: "核对本机温度", Entry: b.host.Node, Peers: []string{b.host.Node}, Swarm: true})
	defer v.cancel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	select {
	case <-started:
	case <-v.done:
		t.Fatal(v.snapshot())
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for v.snapshot().Targets["1.r"] == "" {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	p := v.snapshot()
	mustPlan(t, a.guidePlan(ctx, p.ID, "1.r", b.host.Node, p.Targets["1.r"], update))
	p = awaitSwarm(t, v)
	if p.Phase != "completed" || p.Answer != "模拟值 29.9 °C" || p.Applied["1.r"] != 2 || calls.Load() != 3 || trace.reads != 0 || trace.dispatch != 3 || trace.invalid {
		t.Fatal(p)
	}
}

func TestSwarmResumeHandoff(t *testing.T) {
	a := planNode(t, "origin", offline{})
	var count, final atomic.Int32
	b := planNode(t, "start", modelFunc(func(context.Context, rhyax.Input) (string, error) {
		count.Add(1)
		return `{"action":"handoff","node":"lab/primary","text":"任务交给签发岗"}`, nil
	}))
	d := planNode(t, "primary", modelFunc(func(context.Context, rhyax.Input) (string, error) {
		final.Add(1)
		return `{"action":"complete","text":"已签发"}`, nil
	}))
	pairPlan(t, b, d)
	for _, n := range []*station{b, d} {
		pairPlan(t, a, n)
		_, err := n.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node})
		mustPlan(t, err)
	}
	a.link = &missingResult{link: a.link}
	v := swarmStart(t, a, planInput{Goal: "由签发岗签发", Entry: "lab/start", Peers: []string{"lab/start", "lab/primary"}, Swarm: true})
	p := awaitSwarm(t, v)
	if !p.Resumable || p.Partial["1"] != "任务交给签发岗" || len(v.recovery.Swarm.Moves) != 1 {
		t.Fatal(p)
	}
	mustPlan(t, a.link.Close())
	e, err := rhyax.New("", offline{})
	mustPlan(t, err)
	t.Cleanup(e.Close)
	next := localStation(e, "lab/origin")
	mustPlan(t, next.connect(filepath.Dir(a.plans.dir), "127.0.0.1:0"))
	t.Cleanup(func() { next.link.Close() })
	mustPlan(t, next.resumePlan(p.ID))
	restored := next.plans.get(p.ID)
	result := awaitSwarm(t, restored)
	if result.Phase != "completed" || result.Answer != "已签发" || count.Load() != 1 || final.Load() != 1 || len(restored.recovery.Swarm.Moves) != 1 {
		t.Fatal(result, count.Load(), final.Load())
	}
}

func TestSwarmFreezeMesh(t *testing.T) {
	a := planNode(t, "root", offline{})
	var calls atomic.Int32
	actor := func(name, target string) *station {
		b := planNode(t, name, modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
			calls.Add(1)
			return `{"action":"handoff","text":"重复请求","node":"lab/` + target + `"}`, nil
		}))
		pairPlan(t, a, b)
		_, err := b.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node})
		mustPlan(t, err)
		return b
	}
	b, cNode := actor("a", "b"), actor("b", "a")
	pairPlan(t, b, cNode)
	v := swarmStart(t, a, planInput{Goal: "查找未提供的意见", Peers: []string{"lab/a", "lab/b"}, Entry: "lab/a", Swarm: true})
	p := awaitSwarm(t, v)
	if p.Phase != "blocked" || !strings.Contains(p.Answer, "冻结") || calls.Load() != 4 || len(v.recovery.Swarm.Moves) != 4 {
		t.Fatal("loop did not freeze")
	}
}
