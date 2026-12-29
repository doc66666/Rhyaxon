//go:build mesh

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func auditOp(t *testing.T, s *station, op string, v any) any {
	t.Helper()
	raw, _ := json.Marshal(v)
	o, e := s.action(t.Context(), request{Op: op, Payload: raw})
	mustPlan(t, e)
	return o
}
func auditText(t *testing.T, a, b *station, text string, n int) (string, int) {
	t.Helper()
	source := chatTestThread(t, a, b)
	var buf bytes.Buffer
	f := multipart.NewWriter(&buf)
	mustPlan(t, f.WriteField("text", text))
	for i := 0; i < n; i++ {
		w, err := f.CreateFormFile("file", fmt.Sprintf("巡检记录%d.csv", i))
		mustPlan(t, err)
		_, err = w.Write(bytes.Repeat([]byte("check,8,7\n"), 31001))
		mustPlan(t, err)
	}
	mustPlan(t, f.Close())
	id := rand.Text()
	req := httptest.NewRequest("POST", "/api/chat?kind=direct&op=send&peer="+url.QueryEscape(b.host.Node)+"&epoch="+source.epoch+"&id="+id, &buf)
	req.Header.Set("Content-Type", f.FormDataContentType())
	req.Header.Set("X-Rhyaxon-Chat", "1")
	res := httptest.NewRecorder()
	a.chatAPI(res, req)
	return id, res.Code
}
func auditWait(t *testing.T, s *station, id string, phase string) *coopJob {
	t.Helper()
	var j *coopJob
	for until := time.Now().Add(12 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		s.coop.Lock()
		j = coopCopy(s.coop.state.Jobs[id])
		s.coop.Unlock()
		if j != nil {
			if j.Phase == phase {
				return j
			}
			if j.terminal() {
				break
			}
		}
	}
	if j == nil {
		t.Fatal("no job for", phase)
	}
	t.Fatalf("wanted=%s got=%s reason=%q", phase, j.Phase, j.Reason)
	return nil
}
func TestContactDelivery(t *testing.T) {
	_, addr, ticket := memberLight(t)
	var profiles, work atomic.Int32
	model := modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "profile":
			profiles.Add(1)
			return `{"answer":"核对"}`, nil
		case "delegate":
			work.Add(1)
			return "120", nil
		}
		return "120", nil
	})
	wa, wb, wc := memberWithModel(t, addr, ticket, model), memberWithModel(t, addr, ticket, model), memberWizard(t, addr, ticket)
	a, b, c := memberJoin(t, wa, "甲", ""), memberJoin(t, wb, "乙", ""), memberJoin(t, wc, "丙", "")
	if a.host.Owner == b.host.Owner || b.host.Owner == c.host.Owner {
		t.Fatal("shared identity")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	waitStrict(t, ctx, func() bool { return a.link.(*meshLink).WANStatus().Reserved && b.link.(*meshLink).WANStatus().Reserved })
	t.Logf("before pairing known=%d/%d", len(a.link.(*meshLink).TrustedPeers()), len(b.link.(*meshLink).TrustedPeers()))
	inv := auditOp(t, a, "invite", nil)
	receipt := auditOp(t, b, "acceptContact", inv)
	if receipt != true || a.coopEpoch(b.host.Node) == "" {
		t.Fatal("no auto ack")
	}
	if again := auditOp(t, b, "acceptContact", inv); again != true {
		t.Fatal("lost ACK replay")
	}
	for _, op := range []string{"directory.resolve", "directory.topology.v2", "directory.ice.report", "directory.methods", "directory.experience"} {
		if err := a.link.(*meshLink).control(ctx, b.host.Node, op, nil, nil); err == nil {
			t.Fatal("leaked", op)
		}
	}
	if len(a.link.(*meshLink).ownerEpochs()) != 0 {
		t.Fatal("contact entered subnet")
	}
	_, err := a.action(ctx, request{Op: "coop.profile", Peer: b.host.Node})
	mustPlan(t, err)
	raw, _ := json.Marshal(receipt)
	iraw, _ := json.Marshal(inv)
	t.Logf("after accept only: known=%d/%d invite_bytes=%d receipt_bytes=%d", len(a.link.(*meshLink).TrustedPeers()), len(b.link.(*meshLink).TrustedPeers()), len(iraw), len(raw))

	auditOp(t, a, "complete", auditOp(t, c, "accept", inv))
	t.Logf("same invite reused across third owner: known=%d/%d/%d", len(a.link.(*meshLink).TrustedPeers()), len(b.link.(*meshLink).TrustedPeers()), len(c.link.(*meshLink).TrustedPeers()))
	for i, src := range []*station{a, b} {
		dst := []*station{b, a}[i]
		id, status := auditText(t, src, dst, "核对附件", 1)
		if status != 200 {
			t.Fatal("post status", status)
		}
		src.flushChat(ctx, chatTestThread(t, src, dst))
		target := chatTestThread(t, dst, src)
		file, err := target.attachment(id+".0", false)
		mustPlan(t, err)
		if !validChatBlob(target.blob(file), file) {
			t.Fatal("wrong data")
		}
		t.Logf("direction=%d chat+file bytes=%d verified=true relay_streams=%d", i, file.Bytes, src.link.(*meshLink).WANStatus().RelayStreams)
	}
	_, long := auditText(t, a, b, strings.Repeat("字", 5500), 0)
	_, nine := auditText(t, a, b, "测试", 9)
	if long != 200 || nine != 200 {
		t.Fatal(long, nine)
	}
	a.flushChat(ctx, chatTestThread(t, a, b))
	page, err := chatTestThread(t, b, a).page(false, 0)
	mustPlan(t, err)
	seenText, seenFiles := false, false
	for _, item := range page.Items {
		seenText = seenText || len(item.Text) == 16500
		seenFiles = seenFiles || len(item.Attachments) == 9
	}
	if !seenText || !seenFiles {
		t.Fatal("not delivered", len(page.Items))
	}
	t.Logf("HTTP 5500 CJK chars=%d, 9 files=%d", long, nine)
	t.Logf("model calls after pairing and chat profile=%d work=%d", profiles.Load(), work.Load())
	for i := 1; i <= 2; i++ {
		id := coopDo(t, a, "start", "", coopCommand{Goal: "核对汇总", Mode: "simple", Parties: []coopParty{{Peer: b.host.Node}}}).(string)
		if i == 1 {
			inv := auditWait(t, b, id, "invited")
			time.Sleep(350 * time.Millisecond)
			t.Logf("request=%d state=%s remaining=%v before acceptance cumulative profileCalls=%d workCalls=%d", i, inv.Phase, time.Until(time.UnixMilli(inv.Spec.Until)).Round(time.Second), profiles.Load(), work.Load())
			if profiles.Load() != 0 || work.Load() != 0 {
				t.Fatal("premature model call")
			}
			coopDo(t, b, "accept", id, coopCommand{})
			_, err := b.action(ctx, request{Op: "coop.trust", Peer: a.host.Node, Payload: json.RawMessage(`{"Text":"allow"}`)})
			mustPlan(t, err)
		}
		done := auditWait(t, a, id, "done")
		t.Logf("request=%d returned120=%t workCalls=%d", i, done.Answer == "120", work.Load())
		if done.Answer != "120" {
			t.Fatal("missing answer")
		}
		if len(done.Reports) != 1 || len(done.Reports[0].Graph) != 1 || done.Reports[0].Graph[0].Name != "本地处理" {
			t.Fatal("standalone delegation reported as a swarm")
		}
	}
}
func TestContactPendingRestart(t *testing.T) {
	_, addr, ticket := memberLight(t)
	w := memberWizard(t, addr, ticket)
	a := memberJoin(t, w, "甲", "")
	b := memberJoin(t, memberWizard(t, addr, ticket), "乙", "")
	r := auditOp(t, b, "accept", auditOp(t, a, "invite", nil))
	raw, _ := json.Marshal(r)
	w.b.stop()
	mustPlan(t, w.b.start(a.host.Node))
	again := w.hub.station.Load()
	if a.fingerprint != again.fingerprint {
		t.Fatal("not same identity")
	}
	_, err := again.action(t.Context(), request{Op: "complete", Payload: raw})
	mustPlan(t, err)
	t.Logf("inviter reopened same directory and key, receipt err=%v known=%d/%d", err, len(again.link.(*meshLink).TrustedPeers()), len(b.link.(*meshLink).TrustedPeers()))
}
func TestContactUpgrade(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(fmt.Sprintf("same=%v", same), func(t *testing.T) {
			h := newStrictHub(t)
			makeNode := func(owner string) *station {
				e, err := rhyax.New("", offline{})
				mustPlan(t, err)
				t.Cleanup(e.Close)
				s := localStation(e, owner+"/"+freshID("d-"))
				s.lighthouseFile = h.file
				s.udp6Addr = "[::1]:0"
				mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
				t.Cleanup(func() { s.link.Close() })
				return s
			}
			x, y := freshID("u-"), freshID("u-")
			if same {
				y = x
			}
			a, b := makeNode(x), makeNode(y)
			l, r := a.link.(*meshLink), b.link.(*meshLink)
			ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
			defer cancel()
			waitStrict(t, ctx, func() bool { return l.WANStatus().Observed && r.WANStatus().Observed })
			if same {
				pairForProfile(t, a, b)
			} else {
				pairPlan(t, a, b)
			}
			a.networkSetup = true
			b.networkSetup = true
			send := func() error {
				probe, stop := context.WithTimeout(ctx, 3*time.Second)
				defer stop()
				sess, err := l.Node.DialMux(probe, b.host.Node)
				if err != nil {
					return err
				}
				t.Logf("session path=%s", sess.DeliveryPath())
				return sess.Close()
			}

			mustPlan(t, send())
			start := time.Now()
			for i := 0; i < 7; i++ {
				l.maintainMap(ctx)
				r.maintainMap(ctx)
				time.Sleep(2 * time.Second)
			}
			mustPlan(t, send())
			s := l.WANStatus()
			t.Logf("after=%v v6_ready=%t direct=%t v6_connections=%d relay_streams=%d ice_attempts=%d", time.Since(start).Round(time.Millisecond), s.IPv6Ready, l.HasDirectPath(b.host.Node), s.IPv6Connections, s.RelayStreams, s.ICE.Attempts)

			h.stop()
			waitStrict(t, ctx, func() bool { return !l.WANStatus().Reserved && !r.WANStatus().Reserved })
			if !l.HasDirectPath(b.host.Node) {
				t.Fatal("no upgrade")
			}
			mustPlan(t, send())
		})
	}
}

func TestContactRestartPolling(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	began := make(chan struct{}, 1)
	model := modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Role == "delegate" {
			calls.Add(1)
			select {
			case began <- struct{}{}:
			default:
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-release:
			}
		}
		return "verified", nil
	})
	a, b := coopNode(t, "east/main", model), coopNode(t, "west/main", model)
	pairPlan(t, a, b)
	id := coopDo(t, a, "start", "", coopCommand{Mode: "simple", Goal: "核对多轮汇总", Parties: []coopParty{{Peer: b.host.Node}}}).(string)
	auditWait(t, b, id, "invited")
	coopDo(t, b, "accept", id, coopCommand{})
	select {
	case <-began:
	case <-time.After(15 * time.Second):
		t.Fatal("not started")
	}
	a.closeCoop()
	a.resumeCommitted = true
	mustPlan(t, a.openCoop(a.coop.dir))
	close(release)
	done := auditWait(t, a, id, "done")
	if calls.Load() != 1 || done.Answer != "verified" {
		t.Fatal(calls.Load(), done.Answer)
	}
	t.Log("poller restored during remote execution, original ID and one model call")
}
func TestContactInvitationClock(t *testing.T) {
	s := &station{}
	b := &s.coop
	mustPlan(t, s.openCoop(t.TempDir()))
	defer s.closeCoop()
	b.Lock()
	add := func(id string) *coopJob {
		j := &coopJob{Phase: "invited", OriginPin: "pin", Spec: coopSpec{ID: id, Until: time.Now().Add(120 * time.Millisecond).UnixMilli()}, Reports: []coopReport{{State: "invited"}}}
		b.state.Jobs[id] = j
		b.run(j)
		return j
	}
	j := add("accepted")
	run := b.runs[j.Spec.ID]
	j.Phase = "accepted"
	j.Reports[0].State = "accepted"
	add("ignored")
	b.Unlock()
	auditWait(t, s, "ignored", "hung")
	b.Lock()
	defer b.Unlock()
	if run.ctx.Err() != nil || j.Phase != "accepted" {
		t.Fatal("cancelled accepted work")
	}
	notes := make([]string, 50)
	for i := range notes {
		notes[i] = fmt.Sprint(i)
	}
	if _, err := s.coopControlLocked(j, coopWire{Action: "poll", Notes: notes}); err != nil || len(j.Notes) != 50 {
		t.Fatal("expired accepted work", err)
	}
	t.Log("same deadline. ignored invitation expired, accepted job received 50 updates")
}

func TestContactOfflineReturn(t *testing.T) {
	_, addr, ticket := memberLight(t)
	wa, wb := memberWizard(t, addr, ticket), memberWizard(t, addr, ticket)
	a, b := memberJoin(t, wa, "源", ""), memberJoin(t, wb, "目标", "")
	inv := auditOp(t, a, "invite", nil)
	wa.b.stop()
	value := auditOp(t, b, "acceptContact", inv)
	if row, ok := value.(map[string]any); !ok || row["queued"] != true {
		t.Fatal("missing durable receipt")
	}
	wb.b.stop()
	mustPlan(t, wa.b.start(a.host.Node))
	mustPlan(t, wb.b.start(b.host.Node))
	again, remote := wa.hub.station.Load(), wb.hub.station.Load()
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	waitStrict(t, ctx, func() bool {
		remote.link.(*meshLink).RetryContactReply(ctx)
		return again.coopEpoch(b.host.Node) != "" && remote.coopEpoch(a.host.Node) != ""
	})
	t.Log("inviter offline, both restarted, automatic delivery confirmed")
}

func TestMixedSubnets(t *testing.T) {
	_, addr, ticket := memberLight(t)
	const size = 8
	var owners, other [size]*station
	for i := range size {
		w := memberWizard(t, addr, ticket)
		owners[i] = memberJoin(t, w, fmt.Sprintf("组%d", i), "")
		other[i] = memberJoin(t, memberWizard(t, addr, ticket), fmt.Sprintf("副%d", i), w.state.Offer)
	}
	ctx, stop := context.WithTimeout(t.Context(), 90*time.Second)
	defer stop()
	waitStrict(t, ctx, func() bool {
		for i, x := range owners {
			if !x.link.(*meshLink).WANStatus().Reserved || !other[i].link.(*meshLink).WANStatus().Reserved {
				return false
			}
		}
		return true
	})
	for i, a := range owners {
		b := owners[(i+1)%size]
		if auditOp(t, b, "acceptContact", auditOp(t, a, "invite", nil)) != true || a.coopEpoch(b.host.Node) == "" {
			t.Fatal("missing signed reply", i)
		}
	}
	t.Run("exchange", func(t *testing.T) {
		for i, a := range owners {
			for _, dir := range []int{1, -1} {
				b := owners[(i+size+dir)%size]
				t.Run(fmt.Sprintf("from%d_dir%d", i, dir), func(t *testing.T) {
					t.Parallel()
					for j := range 3 {
						msg := fmt.Sprintf("from%d_dir%d_msg%d", i, dir, j)
						id, status := auditText(t, a, b, msg, 0)
						if status != 200 {
							t.Fatal(status)
						}
						a.flushChat(ctx, chatTestThread(t, a, b))
						page, err := chatTestThread(t, b, a).page(false, 0)
						mustPlan(t, err)
						count := 0
						for _, it := range page.Items {
							if it.Text == msg {
								count++
							}
						}
						if count != 1 {
							t.Fatal("delivery count", count, id)
						}
					}
				})
			}
		}
	})
	for i, x := range owners {
		l := x.link.(*meshLink)
		if len(l.TrustedPeers()) != 3 || len(l.ownerEpochs()) != 1 || len(other[i].link.(*meshLink).TrustedPeers()) != 1 {
			t.Fatal("incorrect trust boundary", i)
		}
		if x.coopEpoch(owners[(i+2)%size].host.Node) != "" || other[i].coopEpoch(owners[(i+1)%size].host.Node) != "" {
			t.Fatal("transitive contact", i)
		}
		if l.control(ctx, owners[(i+1)%size].host.Node, "directory.topology.v5", nil, nil) == nil {
			t.Fatal("foreign topology", i)
		}
	}
	t.Logf("subnets=%d nodes=%d owner_edges=%d contact_edges=%d directed_flows=%d delivered=%d", size, 2*size, size, size, 2*size, 6*size)
}

func TestContactAnswer(t *testing.T) {
	for _, raw := range []string{"120", `{"action":"notify","text":"done"}`, `{"action":"complete","amount":120}`} {
		if got, err := contactAnswer(raw); err != nil || got != raw {
			t.Fatal("corrupted answer", got, err)
		}
	}
	if got, err := contactAnswer(`{"action":"complete","text":"120"}`); err != nil || got != "120" {
		t.Fatal(got, err)
	}
	if _, err := contactAnswer(`{"action":"handoff","text":"transfer","node":"z"}`); err == nil {
		t.Fatal("delivered a routing decision")
	}
}
