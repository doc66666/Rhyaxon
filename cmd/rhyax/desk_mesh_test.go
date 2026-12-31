//go:build mesh

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func deskWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	until := time.Now().Add(70 * time.Second)
	for !ok() {
		if time.Now().After(until) {
			t.Fatal("timeout", what)
		}
		time.Sleep(80 * time.Millisecond)
	}
}
func deskDo(t *testing.T, s *station, a request, out any) {
	t.Helper()
	v, err := s.action(t.Context(), a)
	mustPlan(t, err)
	if out != nil {
		b, err := json.Marshal(v)
		mustPlan(t, err)
		mustPlan(t, json.Unmarshal(b, out))
	}
}
func deskPair(t *testing.T, a, b *station) {
	t.Helper()
	pairForProfile(t, a, b)
	mustPlan(t, a.grantDesk(b.host.Node, true))
	mustPlan(t, b.grantDesk(a.host.Node, true))
}
func deskJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
func deskSend(t *testing.T, s *station, peer string, in rhyax.DeviceInput) string {
	t.Helper()
	if in.Key == "" {
		in.Key = rand.Text()
	}
	var id string
	deskDo(t, s, request{Op: "desk.send", Peer: peer, Payload: deskJSON(in)}, &id)
	return id
}
func drainDesk(t *testing.T, s *station) {
	t.Helper()
	s.wakeDesk(t.Context())
	deskWait(t, "desk drain", func() bool { s.desk.mu.Lock(); defer s.desk.mu.Unlock(); return len(s.desk.sending) == 0 })
}
func deskTimerScenario(t *testing.T, model rhyax.Model) {
	t.Helper()
	owner := freshID("u-") + "/"
	source := enrolledStation(t, owner+freshID("d-"), model)
	viewerID, dir := owner+freshID("d-"), t.TempDir()
	var discovery mesh.LoopbackGroup
	mustPlan(t, discovery.Join(source.link.(*meshLink).Node))
	reopen := func() *station {
		e, err := rhyax.New("", offline{})
		mustPlan(t, err)
		t.Cleanup(e.Close)
		v := localStation(e, viewerID)
		mustPlan(t, v.connect(dir, "127.0.0.1:0"))
		mustPlan(t, discovery.Join(v.link.(*meshLink).Node))
		t.Cleanup(func() { v.link.Close() })
		return v
	}
	viewer := reopen()
	other := enrolledStation(t, owner+freshID("d-"), offline{})
	deskPair(t, source, viewer)
	deskPair(t, source, other)
	peer := source.host.Node
	deskSend(t, viewer, peer, rhyax.DeviceInput{Text: "3秒后帮我核算海棠展馆门票：成人票36张每张48元，儿童票17张每张25元，退了2张成人票。请告诉我净票款和入场人数。"})
	var page struct {
		View struct{ Messages []*rhyax.Message }
	}
	deskDo(t, viewer, request{Op: "desk.view", Peer: peer}, &page)
	var card string
	for _, m := range page.View.Messages {
		if m.Card != nil && m.Card.Kind == "timer" {
			card = m.ID
		}
	}
	if card == "" {
		t.Fatalf("no timer confirmation %s", deskJSON(page))
	}
	deskSend(t, viewer, peer, rhyax.DeviceInput{Text: "可以", TimerCard: card})
	var schedule []map[string]any
	deskDo(t, viewer, request{Op: "desk.schedule", Peer: peer}, &schedule)
	if len(schedule) != 1 || len(schedule[0]) != 4 || schedule[0]["title"] == nil || schedule[0]["next"] == nil {
		t.Fatal("invalid shared schedule", schedule)
	}
	drainDesk(t, source)
	viewer.link.Close()
	start := time.Now()
	deskWait(t, "timer", func() bool { return len(source.engine.TimerRuns()) > 0 })
	r := source.engine.TimerRuns()[0]
	detail, err := source.engine.RunDetail(r.ID)
	mustPlan(t, err)
	t.Logf("timer elapsed=%s revision=%v result=%q", time.Since(start).Round(time.Millisecond), detail.Revision != "", detail.Body)
	if r.Failed || !strings.Contains(strings.ReplaceAll(detail.Body, ",", ""), "2057") || !strings.Contains(detail.Body, "51") {
		t.Fatal("wrong ticket receipt")
	}
	drainDesk(t, source)
	if len(other.deskIndex().Notices) != 1 {
		t.Fatalf("observer sync failed %+v", other.deskIndex())
	}
	viewer = reopen()
	deskWait(t, "offline delivery", func() bool { drainDesk(t, source); return len(viewer.deskIndex().Notices) > 0 })
	notices := viewer.deskIndex().Notices
	if len(notices) != 1 || notices[0].Source != peer || notices[0].Read || notices[0].ID != r.ID {
		t.Fatal(notices)
	}
	// Random IDs and millisecond timestamps can contain "2057". Check the
	// transmitted header schema and its display text independently.
	var headers []map[string]any
	mustPlan(t, json.Unmarshal(deskJSON(notices), &headers))
	for key := range headers[0] {
		switch key {
		case "id", "timer", "request", "message", "day", "at", "title", "failed", "read", "source":
		default:
			t.Fatal("unexpected timer header field", key)
		}
	}
	if notices[0].TimerRun != r || strings.Contains(notices[0].Title, "2057") {
		t.Fatal("invalid result header", notices)
	}
	deskDo(t, viewer, request{Op: "desk.result", Peer: peer, ID: r.ID}, &detail)
	drainDesk(t, source)
	if !other.deskIndex().Notices[0].Read {
		t.Fatal("read not replicated")
	}
	// Insert an unrelated later reply before quoting. No financial data
	// from the original question is included in this second message.
	deskSend(t, viewer, peer, rhyax.DeviceInput{Text: "2秒后提醒我去取另一个活动的78元押金"})
	var page2 struct {
		View struct{ Messages []*rhyax.Message }
	}
	deskDo(t, viewer, request{Op: "desk.view", Peer: peer}, &page2)
	for _, m := range page2.View.Messages {
		if m.Card != nil && m.Card.Kind == "timer" {
			deskSend(t, viewer, peer, rhyax.DeviceInput{Text: "可以", TimerCard: m.ID})
		}
	}
	deskWait(t, "later reminder", func() bool { return len(source.engine.TimerRuns()) == 2 })
	in := rhyax.DeviceInput{Key: rand.Text(), Text: "再扣掉场地固定费357元，按入场人数均摊剩余票款，每人能分多少？保留两位小数。", Run: r.ID}
	id := deskSend(t, viewer, peer, in)
	if id == "" || deskSend(t, viewer, peer, in) != id {
		t.Fatal("duplicate invocation")
	}
	deskWait(t, "followup", func() bool {
		var out struct {
			View struct{ Messages []*rhyax.Message }
		}
		deskDo(t, viewer, request{Op: "desk.view", Peer: peer}, &out)
		for _, m := range out.View.Messages {
			if m.Role == "assistant" && m.ReplyTo == id {
				t.Log("followup", m.Text)
				if !strings.Contains(m.Text, "33.33") {
					t.Fatal("wrong quote")
				}
				return true
			}
		}
		return false
	})
	if len(viewer.engine.TimerRuns()) > 0 || len(viewer.plans.list()) > 0 || len(source.plans.list()) > 0 {
		t.Fatal("wrong device or plan")
	}
	mustPlan(t, source.grantDesk(viewerID, false))
	if _, err = viewer.action(t.Context(), request{Op: "desk.result", Peer: peer, ID: r.ID}); err == nil {
		t.Fatal("revoked device retained access")
	}
	t.Log("offline replay, read sync, quoted continuation, duplicate suppression and revocation passed")
}
func TestDeskTimer(t *testing.T) {
	deskTimerScenario(t, modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Quote != nil {
			if !strings.Contains(in.Quote.Answer, "2057") {
				return "", errors.New("quote missing")
			}
			return "33.33", nil
		}
		return "2057元，51人", nil
	}))
}

func deskSwitchScenario(t *testing.T, model func(string) rhyax.Model) {
	t.Helper()
	owner := freshID("u-") + "/"
	newNode := func(label string) *station { return enrolledStation(t, owner+freshID("d-"), model(label)) }
	a, b, client, w := newNode("first"), newNode("second"), newNode("controller"), newNode("worker")
	deskPair(t, a, client)
	deskPair(t, a, b)
	deskPair(t, b, client)
	for _, boss := range []*station{a, b} {
		pairForProfile(t, boss, w)
		_, err := w.host.AllowPlan(t.Context(), boss.host.Node, []string{"排班", "核算"})
		mustPlan(t, err)
	}
	drainDesk(t, a)
	if client.deskIndex().Choice.Node != a.host.Node {
		t.Fatal("creator missing")
	}
	ask := func(text string) string {
		var id string
		deskDo(t, client, request{Op: "plan", ID: stampDesk(text), Payload: deskJSON(planInput{Goal: text, Peers: []string{w.host.Node}})}, &id)
		return id
	}
	start := time.Now()
	id := ask("展会志愿者排班核算，上午共6个入口，每个入口需3人，另有4名机动人员。现有志愿者17人，还缺几人？请给出计算过程。")
	v := a.plans.get(id)
	if v == nil || v.snapshot().Phase == "completed" {
		t.Fatal("no active old task")
	}
	old := v.snapshot().Generation
	deskDo(t, client, request{Op: "desk.choose", Peer: b.host.Node, AfterSeq: old}, nil)
	if _, err := client.action(t.Context(), request{Op: "desk.choose", Peer: a.host.Node, AfterSeq: old}); !errors.Is(err, c.ErrConflict) {
		t.Fatal("stale update", err)
	}
	drainDesk(t, client)
	if a.deskIndex().Choice.Node != b.host.Node || b.deskIndex().Choice.Node != b.host.Node {
		t.Fatal("choice did not converge")
	}
	check := func(boss *station, id, want string) {
		v := boss.plans.get(id)
		if v == nil {
			t.Fatal("missing plan", id)
		}
		select {
		case <-v.done:
		case <-time.After(130 * time.Second):
			v.cancel()
			t.Fatal("plan timeout")
		}
		p := v.snapshot()
		t.Logf("generation=%d elapsed=%v phase=%s answer=%s", p.Generation, time.Since(start).Round(time.Millisecond), p.Phase, p.Answer)
		if p.Coordinator != boss.host.Node || p.Creator != client.host.Node || p.Phase != "completed" || !strings.Contains(p.Answer, want) || len(p.Steps) == 0 {
			t.Fatalf("wrong result: %s", deskJSON(p))
		}
		drainDesk(t, boss)
	}
	check(a, id, "5")
	if retry := ask(v.snapshot().Goal); retry != id || len(b.plans.list()) != 0 {
		t.Fatal("retry used new coordinator")
	}
	start = time.Now()
	second := ask("复核演出座位，16排每排22个座位，维修封闭19个，预留嘉宾席28个，已售出233张普通票，普通票还可售几张？给出计算。")
	check(b, second, "72")
	start = time.Now()
	first := v.snapshot()
	edit := deskJSON(map[string]any{"kind": "redo", "revision": first.Revision, "step": first.Steps[0].ID, "id": rand.Text(), "text": "志愿者有两人临时请假，现场实际只有15人。请重新计算缺口。"})
	deskDo(t, client, request{Op: "editPlan", ID: id, Payload: edit}, nil)
	check(a, id, "7")
	if p := v.snapshot(); p.Revision <= first.Revision || len(p.Changes) == 0 || p.Changes[0].Author != client.host.Node || b.plans.get(second).snapshot().Revision != 1 {
		t.Fatal("edit crossed coordinator boundary", p.Changes)
	}
	if a.plans.get(second) != nil || b.plans.get(id) != nil || len(client.allPlans()) != 2 || client.planOwner(id) != a.host.Node || client.planOwner(second) != b.host.Node || v.snapshot().Generation != old {
		t.Fatal("rerouted old task")
	}
	var answer planProgress
	deskDo(t, client, request{Op: "desk.plan", Peer: client.planOwner(id), ID: id}, &answer)
	if answer.Answer != v.snapshot().Answer {
		t.Fatal("lost old result")
	}
	// Simulate old-device unavailability. An edit must not hit the new issuer.
	mustPlan(t, a.grantDesk(client.host.Node, false))
	if _, err := client.action(t.Context(), request{Op: "stopPlan", ID: id}); err == nil {
		t.Fatal("stale controller")
	}
	if len(b.plans.list()) != 1 {
		t.Fatal("duplicated during outage")
	}
	t.Log("old & new owners verified; old receipt isolated; stale config and unauthorized update rejected")
}

func TestDeskSwitch(t *testing.T) {
	deskSwitchScenario(t, func(label string) rhyax.Model {
		return modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
			if in.Role == "navigator" {
				var p struct{ Devices []c.Resources }
				if json.Unmarshal([]byte(in.Goal), &p) != nil || len(p.Devices) == 0 {
					return "", fmt.Errorf("roster missing %s", in.Goal)
				}
				return fmt.Sprintf(`{"steps":[{"id":"check","node":%q,"check":"核算"}]}`, p.Devices[0].Node), nil
			}
			if in.Role == "reconcile" {
				if label == "first" {
					if strings.Contains(in.Goal, "请假") {
						return `{"answer":"缺7人"}`, nil
					}
					return `{"answer":"缺5人"}`, nil
				}
				return `{"answer":"剩72张"}`, nil
			}
			return "已核算", nil
		})
	})
}
