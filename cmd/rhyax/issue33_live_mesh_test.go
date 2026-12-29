//go:build mesh && netaudit && plantrial

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/mesh"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Inspect the actual serialized request, recording only copies of our
// synthetic original and no HTTP credentials or provider instructions.
func trialUserRequest(raw []byte) string {
	var x any
	if json.Unmarshal(raw, &x) != nil {
		return ""
	}
	var find func(any) string
	find = func(v any) string {
		switch t := v.(type) {
		case map[string]any:
			if req, ok := t["userRequest"].(string); ok {
				return req
			}
			for _, item := range t {
				if f := find(item); f != "" {
					return f
				}
			}
		case []any:
			for _, item := range t {
				if f := find(item); f != "" {
					return f
				}
			}
		case string:
			if strings.Contains(t, "userRequest") {
				if i := strings.IndexByte(t, '{'); i >= 0 {
					var nested any
					if json.NewDecoder(strings.NewReader(t[i:])).Decode(&nested) == nil {
						return find(nested)
					}
				}
			}
		}
		return ""
	}
	return find(x)
}

// Only synthetic identities and a local TCP lighthouse. A and C have a
// working direct path. A, B and D advertise no public UDP candidates.
// The billing switch is independent of the network-only dry run.
func TestIssue33LocalGPT(t *testing.T) {
	mode := os.Getenv("RHYAX_LOCAL33")
	if mode == "" {
		t.Skip("explicit opt-in")
	}
	if mode != "parallel" && mode != "network" && mode != "blog" && mode != "resume" && mode != "remote" && mode != "replay" && mode != "custom" && mode != "conflict" {
		t.Fatal("unknown scenario")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if mode != "network" && mode != "replay" && key == "" {
		t.Fatal("missing GPT configuration")
	}
	out := os.Getenv("RHYAX_LOCAL33_DIR")
	if !filepath.IsAbs(out) {
		t.Fatal("choose an isolated output directory")
	}
	mustPlan(t, os.MkdirAll(out, 0700))
	logFile, err := os.OpenFile(filepath.Join(out, "events.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	mustPlan(t, err)
	t.Cleanup(func() { logFile.Close() })
	start := time.Now()
	var mu sync.Mutex
	record := func(event string, values ...any) {
		mu.Lock()
		defer mu.Unlock()
		row := map[string]any{"ms": time.Since(start).Milliseconds(), "event": event}
		for i := 0; i < len(values); i += 2 {
			row[values[i].(string)] = values[i+1]
		}
		_ = json.NewEncoder(logFile).Encode(row)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	gateway, udp := testLightSockets(t)
	backend := testLightAddress(t)
	dir := t.TempDir()
	mustPlan(t, mesh.InitLighthouse(dir, gateway.Addr().String()))
	go mesh.ServeLighthouse(ctx, dir, backend, false)
	t.Cleanup(func() { cancel(); gateway.Close(); udp.Close() })
	var tcp atomic.Int32
	var outage atomic.Int64
	var affected atomic.Bool
	var relayMu sync.Mutex
	var second net.Conn
	var held atomic.Bool
	holdNode := os.Getenv("RHYAX_TRIAL_NODE")
	if holdNode == "" {
		holdNode = "A"
	}
	var bDelay atomic.Int64
	bDelay.Store(25)
	proxy := func(to, from net.Conn, seq int32) {
		defer to.Close()
		defer from.Close()
		type piece struct {
			data []byte
			due  time.Time
		}
		queue := make(chan piece, 100)
		go func() {
			defer close(queue)
			for {
				buf := make([]byte, 32768)
				n, err := from.Read(buf)
				if err != nil {
					return
				}
				ms := int64(25)
				if seq == 2 {
					ms = bDelay.Load()
				} else if seq == 4 {
					ms = 55
				}
				select {
				case queue <- piece{buf[:n], time.Now().Add(time.Duration(ms) * time.Millisecond)}:
				case <-ctx.Done():
					return
				}
			}
		}()
		for p := range queue {
			if d := time.Until(p.due); d > 0 {
				time.Sleep(d)
			}
			if _, err := to.Write(p.data); err != nil {
				return
			}
		}
	}
	go func() {
		for {
			local, err := gateway.Accept()
			if err != nil {
				return
			}
			if time.Now().UnixMilli() < outage.Load() {
				record("outage-retry")
				local.Close()
				continue
			}
			remote, err := net.DialTimeout("tcp4", backend, time.Second)
			if err != nil {
				local.Close()
				continue
			}
			id := tcp.Add(1)
			if id == 2 {
				relayMu.Lock()
				second = local
				relayMu.Unlock()
			}
			record("tcp", "index", id)
			go proxy(remote, local, id)
			go proxy(local, remote, id)
		}
	}()
	time.Sleep(180 * time.Millisecond)
	silent, err := net.Listen("tcp6", "[::1]:0")
	mustPlan(t, err)
	t.Cleanup(func() { silent.Close() })
	go func() {
		for {
			sock, e := silent.Accept()
			if e != nil {
				return
			}
			go func() {
				defer sock.Close()
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
				}
			}()
		}
	}()
	owner := freshID("u-")
	labels := map[string]string{}
	stations := map[string]*station{}
	var running sync.WaitGroup
	var stopWatch context.CancelFunc
	watchCtx, stopWatch := context.WithCancel(ctx)
	var spent atomic.Int32
	var stored planProgress
	if mode == "replay" || mode == "conflict" {
		body, err := os.ReadFile(filepath.Join(filepath.Dir(out), "blog2", "plan.json"))
		mustPlan(t, err)
		mustPlan(t, json.Unmarshal(body, &stored))
	}
	recordedPlan := func() (string, error) {
		record("replay-navigator", "source", "blog2")
		steps := make([]map[string]any, 3)
		for i, id := range []string{"A", "B", "C"} {
			st := stored.Steps[i]
			steps[i] = map[string]any{"id": st.ID, "node": stations[id].host.Node, "check": st.Check, "depends": st.Depends}
		}
		body, _ := json.Marshal(map[string]any{"steps": steps})
		return string(body), nil
	}
	for index, label := range []string{"A", "B", "C", "D"} {
		var model rhyax.Model = offline{}
		if label != "D" {
			if mode == "replay" {
				model = modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
					if in.Role == "navigator" {
						return recordedPlan()
					}
					if in.Role == "reconcile" {
						return "{\"answer\":\"offline replay handoff\"}", nil
					}
					rawOriginal := trialUserRequest([]byte(in.Goal))
					record("replayed", "node", label, "original", rawOriginal == stored.Goal)
					if rawOriginal != stored.Goal {
						return "", fmt.Errorf("original data lost")
					}
					if label == "A" {
						return stored.Partial[stored.Steps[0].ID], nil
					}
					if label == "B" {
						return stored.Partial[stored.Steps[1].ID], nil
					}
					if !strings.Contains(in.Goal, "52.93%") {
						return "", fmt.Errorf("missing receipt payload")
					}
					return "verified audit received by C", nil
				})
			} else if mode == "network" {
				model = modelFunc(func(context.Context, rhyax.Input) (string, error) { return "", fmt.Errorf("network-only run") })
			} else {
				m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
				mustPlan(t, err)
				m.UseResponses(true)
				mustPlan(t, m.Configure("", "high", false))
				m.ObservePlanTrial(func(raw []byte) func(rhyax.PlanTrialReceipt) {
					num := spent.Add(1)
					if label == "B" && os.Getenv("RHYAX_TRIAL_DROP") == "1" && affected.CompareAndSwap(false, true) {
						// Cut B's actual relay after the worker has been invoked.
						// Reject new reservations briefly; established peers remain up.
						outage.Store(time.Now().Add(35 * time.Second).UnixMilli())
						relayMu.Lock()
						record("disconnect", "connection", 2, "worker", label, "duration_ms", 35000)
						if second != nil {
							second.Close()
						}
						relayMu.Unlock()
					}
					record("request", "n", num, "node", label, "bytes", len(raw), "original", trialUserRequest(raw))
					return func(r rhyax.PlanTrialReceipt) {
						record("response", "n", num, "node", label, "status", r.HTTP, "model", r.Model, "elapsed", r.Elapsed, "input", r.Usage.Input, "cached", r.Usage.InputDetails.Cached, "output", r.Usage.Output, "finish", r.Finish)
						if span, err := time.ParseDuration(os.Getenv("RHYAX_TRIAL_HOLD")); err == nil && mode == "parallel" && label == holdNode && span > 0 && r.HTTP == 200 && (label != "A" || num == 1) && held.CompareAndSwap(false, true) {
							record("hold-response", "duration", span.String())
							select {
							case <-ctx.Done():
							case <-time.After(span):
							}
							record("release-response")
						}
					}
				}, nil)
				model = m
				if mode == "conflict" && label == "A" {
					model = modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
						if in.Role == "navigator" {
							return recordedPlan()
						}
						return m.Generate(ctx, in)
					})
				}
			}
		}
		e, err := rhyax.New("", model)
		mustPlan(t, err)
		t.Cleanup(e.Close)
		s := localStation(e, owner+"/"+freshID("d-"))
		s.networkSetup = true // desktop settings: no paid cross-user summary on pairing
		s.lighthouseFile = filepath.Join(dir, "lighthouse.json")
		if os.Getenv("RHYAX_LOCAL33_LOSS") == "1" && (label == "B" || label == "D") {
			s.udpAddr = "127.0.0.2:0"
		}
		if label == "C" {
			s.udpAddr = "127.0.0.1:0"
		} else {
			s.advertise = silent.Addr().String()
		}
		mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
		t.Cleanup(func() { s.link.Close() })
		mustPlan(t, s.defaultCard())
		testCard(s, []string{"4060笔记本", "云电脑", "云服务器", "Redmi手机"}[index])
		if label == "D" {
			mustPlan(t, s.pauseOwnWork(true))
		}
		labels[s.host.Node] = label
		stations[label] = s
		for d := time.Now().Add(8 * time.Second); !s.link.(*meshLink).WANStatus().Reserved; {
			if time.Now().After(d) {
				t.Fatal("lighthouse reservation failed", label)
			}
			time.Sleep(50 * time.Millisecond)
		}
		if tcp.Load() != int32(index+1) {
			t.Fatal("unexpected connection count")
		}
		record("station", "label", label, "id", s.host.Node, "name", s.localResources().DisplayName)
	}
	t.Cleanup(func() { stopWatch(); running.Wait() })
	a, b, c, d := stations["A"], stations["B"], stations["C"], stations["D"]
	// Seed only the test topology via station pairing. Task submission still uses the normal desktop handler.
	for _, s := range []*station{c, b, d} {
		inv, err := a.pairStation(request{Op: "inviteOwn"})
		mustPlan(t, err)
		raw, _ := json.Marshal(inv)
		reply, err := s.pairStation(request{Op: "accept", Payload: raw})
		mustPlan(t, err)
		data, _ := json.Marshal(reply)
		_, err = a.pairStation(request{Op: "complete", Payload: data})
		mustPlan(t, err)
		mustPlan(t, a.link.refresh(ctx, s.host.Node))
	}
	observe := func(label string, s *station) map[string]string {
		routes := map[string]string{}
		view := s.deviceNetwork()
		for _, p := range view.Peers {
			routes[labels[p.Node]] = p.Route
			var session string
			l := s.link.(*meshLink)
			l.pool.mu.Lock()
			if v := l.pool.peers[p.Node]; v != nil && v.session != nil && v.route == nil {
				st := v.session.State()
				if !st.Closed {
					session = "direct"
					if st.Relayed {
						session = "relay"
					}
				}
			}
			l.pool.mu.Unlock()
			record("link", "pooled", session, "node", label, "to", labels[p.Node], "online", p.Online, "route", p.Route, "tier", p.Tier, "name", p.DisplayName, "shares", len(p.Shares), "family", p.DirectFamily, "direct", s.link.(*meshLink).HasDirectPath(p.Node), "punch", p.PunchAttempts, "timeouts", p.PunchTimeouts)
		}
		return routes
	}
	for _, s := range []*station{b, c, d} {
		mustPlan(t, s.link.refresh(ctx, a.host.Node))
	}
	for label, s := range stations {
		running.Go(func() { s.watch(watchCtx) })
		running.Go(func() {
			for {
				select {
				case <-watchCtx.Done():
					return
				case <-time.After(time.Second):
					observe(label, s)
				}
			}
		})
	}
	ready := false
	for deadline := time.Now().Add(18 * time.Second); time.Now().Before(deadline); {
		routes := observe("A", a)
		if routes["C"] == "direct" && routes["B"] == "relay" && routes["D"] == "relay" && b.planPin(c.host.Node) == "" {
			ready = true
			break
		}
		time.Sleep(time.Second)
	}
	for _, label := range []string{"A", "B", "C", "D"} {
		t.Log(label, observe(label, stations[label]))
	}
	if !ready {
		t.Fatal("could not recreate direct + two relays")
	}
	if tcp.Load() != 4 {
		t.Fatal("unstable setup", tcp.Load())
	}
	l := a.link.(*meshLink)
	bDelay.Store(115)
	record("latency", "B_rtt_ms", 230)
	setCooling := func() {
		l.pool.mu.Lock()
		l.pool.history[b.host.Node].retry = time.Now().Add(15 * time.Second)
		l.pool.mu.Unlock()
		record("inject", "case", "recent authenticated B, direct redial in cooldown")
	}
	setCooling()
	if mode == "network" {
		for _, ms := range []int64{115, 135} {
			bDelay.Store(ms)
			record("latency", "B_rtt_ms", 2*ms)
			v := &voyage{view: planProgress{ID: "fixture", Goal: "本机完成，云电脑验收，云服务器部署"}}
			mustPlan(t, a.resolveTargets(ctx, v))
			roster := a.knownPlan(ctx, v)
			for _, p := range roster {
				t.Log("available", labels[p.Node], p.DisplayName, p.Route, p.Slots)
			}
			mustPlan(t, a.checkTargets(v, roster))
			if len(roster) != 3 || len(v.targets) != 3 {
				t.Fatal("roster", len(roster), len(v.targets))
			}
		}
		t.Log("tcp", tcp.Load(), "calls", spent.Load())
		return
	}
	if os.Getenv("RHYAX_LOCAL33_PAIR") == "1" {
		mustPlan(t, b.link.(*meshLink).introduceOwn(ctx, a.host.Node, c.host.Node))
		if b.planPin(c.host.Node) != c.fingerprint || c.planPin(b.host.Node) != b.fingerprint {
			t.Fatal("no mutual pins")
		}
		record("control-pair", "link", "B-C")
	}
	record("pair-test", "B_knows_C", b.planPin(c.host.Node) == c.fingerprint, "C_knows_B", c.planPin(b.host.Node) == b.fingerprint)
	if mode == "parallel" {
		runParallelTrial(t, ctx, out, record, stations, labels, &spent, &bDelay)
	} else {
		run33Paid(t, ctx, mode, out, record, stations, labels, &bDelay, &spent, &tcp)
	}
	if mode == "replay" && os.Getenv("RHYAX_LOCAL33_OBSERVE") != "" {
		duration, err := time.ParseDuration(os.Getenv("RHYAX_LOCAL33_OBSERVE"))
		mustPlan(t, err)
		record("observe", "duration", duration.String())
		time.Sleep(duration)
	}
	bc, cb := b.planPin(c.host.Node) != "", c.planPin(b.host.Node) != ""
	record("final-pair", "B_knows_C", bc, "C_knows_B", cb, "tcp", tcp.Load())
	if mode != "remote" && os.Getenv("RHYAX_LOCAL33_PAIR") != "1" && (bc || cb) {
		t.Error("unexpected trust mutation")
	}
}

func run33Paid(t *testing.T, ctx context.Context, mode, out string, record func(string, ...any), stations map[string]*station, labels map[string]string, delay *atomic.Int64, spent, tcp *atomic.Int32) {
	a, b := stations["A"], stations["B"]
	goal := "做一份能直接打开的中文博客 demo《海风周报》。本机负责实现单文件网页，云电脑独立复算数据并验收页面，云服务器根据验收结果交付最终完整 HTML 和本地发布方法。依次交接。按静态站点做，内联 CSS、无需脚本或外部资源，不访问任何真实服务器。页面应有标题、简短分析及带表头的语义化表格。表中按净收入降序列门店，末行合计。各行列为店名、净收入、毛利、毛利率，金额和百分比都保留两位小数。写明合计毛利率是否达标 54%。东店售出 12 件单价 18 元，退 2 件，另扣整店优惠 6 元，单位成本 8 元。西店售出 15 件单价 16 元，退 3 件，另扣整店优惠 12 元，单位成本 7 元。北店售出 19 件单价 13.5 元，退 4 件，另扣整店优惠 10.5 元，单位成本 6.2 元。退货全额退款且不计成本，优惠只扣一次。交付时用代码块给出源码。"
	leader := a
	want := "ABC"
	if mode == "resume" {
		goal = "让云电脑完成博客代码，云服务器验收并给出本地发布步骤。是两台机器，别搞错了！做一个可直接打开的静态博客归档页，单文件内联 CSS，不依赖脚本和网络。输入每条按编号、标题、发布日期、状态、修订号记录，先按编号保留最新修订，再排除草稿，按日期倒序、同日按编号升序排列。用有序列表逐项显示编号、标题和日期，附按月计数。用 HTML 代码块交付全文，无需对公网发布。记录如下。P2 星轨 2026-11-07 发布 1，P1 旧潮 2026-10-14 发布 1，P3 岛屿 2026-11-07 发布 1，P4 沉船 2026-12-02 发布 1，P1 新潮 2026-12-15 发布 2，P5 松林 2026-10-01 发布 1，P4 撤稿 2026-12-03 草稿 2。"
		want = "BC"
		mustPlan(t, b.pauseOwnWork(true))
		mustPlan(t, a.link.refresh(ctx, b.host.Node))
		record("inject", "case", "B paused accepting work")
	}
	if mode == "remote" {
		leader = b
		mustPlan(t, b.chooseLeader(b.host.Node, b.deskIndex().Choice.Version))
		for until := time.Now().Add(12 * time.Second); ; {
			net := b.deviceNetwork()
			b.link.(*meshLink).projectMap(&net)
			found := false
			for _, row := range net.Topology {
				if row.Name == "云服务器" && row.Hops == 2 {
					found = true
				}
			}
			if found {
				record("twohop", "leader", "B", "target", "C")
				break
			}
			if time.Now().After(until) {
				t.Fatal("B cannot yet see C")
			}
			time.Sleep(250 * time.Millisecond)
		}
		goal = "笔记本负责写一份静态博客重定向配置，云服务器独立验收并交付最终 JSON。输入是旧路径和新路径的映射，请把多级跳转压成一步，已自指和成环以及会进入环的路径都不能发布，列为异常。输入 /a→/b，/b→/c，/c→/blog，/u→/v，/v→/u，/w→/u，/s→/s，/t→/index。最终返回一个 JSON 对象，redirects 为有效来源到最终路径的映射，rejected 为异常来源的排序数组。无需实际修改服务器。"
		want = "AC"
	}
	if mode == "custom" {
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(out), filepath.Base(out)+".task"))
		mustPlan(t, err)
		goal = strings.TrimSpace(string(raw))
		if goal == "" {
			t.Fatal("missing goal")
		}
	}
	record("goal", "text", goal, "leader", labels[leader.host.Node])
	goTime := time.Now()
	submit := func(text, token string) string {
		raw, err := json.Marshal(planInput{Discover: true, Goal: text})
		mustPlan(t, err)
		v, err := leader.action(ctx, request{Op: "plan", Payload: raw, ID: token})
		mustPlan(t, err)
		return v.(string)
	}
	wait := func(id, file string) planProgress {
		v := leader.plans.get(id)
		if v == nil {
			t.Fatal("plan not found")
		}
		v.mu.Lock()
		done := v.done
		v.mu.Unlock()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		last := ""
		for {
			select {
			case <-done:
				view := v.snapshot()
				body, err := json.MarshalIndent(view, "", "  ")
				mustPlan(t, err)
				mustPlan(t, os.WriteFile(filepath.Join(out, file+".json"), body, 0600))
				record("end", "phase", view.Phase, "id", view.ID, "calls", spent.Load(), "tcp", tcp.Load())
				t.Logf("outcome=%s steps=%d calls=%d elapsed=%v tcp=%d", view.Phase, len(view.Steps), spent.Load(), time.Since(goTime).Round(time.Millisecond), tcp.Load())
				return view
			case <-ticker.C:
				view := v.snapshot()
				now := fmt.Sprint(view.Phase, view.State, len(view.Events))
				if last != now {
					record("progress", "phase", view.Phase, "state", view.State, "events", len(view.Events))
					last = now
				}
				if time.Since(goTime) > 360*time.Second || spent.Load() > 12 {
					v.cancel()
					t.Fatal("trial guard reached")
				}
				if time.Since(goTime) > 9*time.Second && delay.Swap(135) != 135 {
					record("latency", "B_rtt_ms", 270)
				}
			}
		}
	}
	id := submit(goal, "submit-"+mode)
	if mode == "resume" {
		p := wait(id, "paused")
		if p.Phase != "blocked" || !p.Resumable || spent.Load() != 0 {
			t.Fatal("B was not retained before dispatch")
		}
		if !strings.Contains(p.Answer, "暂停接单") {
			t.Error("incorrect blocked reason", p.Answer)
		}
		mustPlan(t, b.pauseOwnWork(false))
		mustPlan(t, a.link.refresh(ctx, b.host.Node))
		record("restore", "case", "B available")
		if next := submit("接着做啊", "continue-"+mode); next != id {
			t.Fatal("continued on new id")
		}
	}
	view := wait(id, "plan")
	if view.Phase != "completed" {
		t.Fatal("no delivery", view.Answer)
	}
	var got string
	for i, st := range view.Steps {
		peer := labels[st.Node]
		got += peer
		text := view.Partial[st.ID]
		record("step", "node", peer, "id", st.ID, "bytes", len(text), "pinned", st.Pinned, "state", view.State[st.ID])
		mustPlan(t, os.WriteFile(filepath.Join(out, fmt.Sprintf("step-%02d-%s.txt", i+1, peer)), []byte(text), 0600))
		if text == "" {
			t.Error("missing step delivery", st.ID)
		}
	}
	mustPlan(t, os.WriteFile(filepath.Join(out, "answer.md"), []byte(view.Answer), 0600))
	t.Log("actual", got, "target", want)
	for _, l := range want {
		if !strings.ContainsRune(got, l) {
			t.Error("missing intended worker", string(l))
		}
	}
	for _, l := range got {
		if !strings.ContainsRune(want, l) {
			t.Error("unexpected worker", string(l))
		}
	}
	if id2 := submit(goal, "submit-"+mode); id2 != id {
		t.Error("non-idempotent submission")
	}
	record("resubmit", "same", true, "id", id)
}
