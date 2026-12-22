package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--rhyaxon-lab07-simulator" && (os.Args[2] == "S3" || os.Args[2] == "S5") {
		serveProbe(os.Stdin, os.Stdout, os.Args[2])
		return
	}
	os.Exit(m.Run())
}
func demoRegister(t *testing.T, s *station) c.Peripheral {
	t.Helper()
	v, err := s.action(t.Context(), request{Op: "probe.register"})
	if err != nil {
		t.Fatal("register", err)
	}
	return v.(c.Peripheral)
}
func TestDeviceReview(t *testing.T) {
	s := &station{host: &bridge.Host{Owner: "lab", Node: "lab/student"}}
	unmount, err := s.mountGuides(t.Context(), filepath.Join(ct.Load(t).Dir, "guides.json"))
	if err != nil {
		t.Fatal(err)
	}
	d := demoRegister(t, s)
	now := time.Now()
	s.lesson.now = func() time.Time { return now }
	path := filepath.Join(t.TempDir(), "report.json")
	if err := s.lesson.open(path); err != nil {
		t.Fatal(err)
	}
	read := func(op, args string) string {
		t.Helper()
		v, err := s.agentCapability(t.Context(), op, json.RawMessage(args))
		if err != nil {
			t.Fatal(op, err)
		}
		return v
	}
	if !strings.Contains(read("list_capabilities", "{}"), d.Ref) || !strings.Contains(read("load_skill", `{"id":"lab07-review"}`), "G2") {
		t.Fatal("missing catalog")
	}
	q := `{"ref":"` + d.Ref + `"}`
	if !strings.Contains(read("invoke_capability", q), "29.9") || !strings.Contains(read("inspect_device", q), "lastValidAt") {
		t.Fatal("invalid sample")
	}
	for _, op := range []string{"probe.register", "lab07.confirm", "probe.remove", "load_skill", "search_guides"} {
		if _, err := s.agentCapability(t.Context(), op, json.RawMessage(q)); err == nil {
			t.Fatal(op)
		}
	}
	act := func(a request) labView {
		t.Helper()
		v, err := s.action(t.Context(), a)
		if err != nil {
			t.Fatal(a.Op, err)
		}
		return v.(labView)
	}
	if !strings.Contains(read("search_guides", `{"text":"触发条件"}`), "G2/2.1") {
		t.Fatal("no citation")
	}
	v := act(request{Op: "lab07.start"})
	if len(v.Current.Evaluation.Triggers) != 1 || len(v.Comparison.Triggers) != 0 || len(v.Current.Evaluation.Missing) != 1 {
		t.Fatal("baseline")
	}
	rq := request{Op: "lab07.sample", Payload: json.RawMessage(`{"base":"` + v.Digest + `","ref":"` + d.Ref + `"}`)}
	first := act(rq)
	if first.Pending == nil || first.Current.Revision != 1 || strings.Contains(read("lab07_report", "{}"), first.Pending.ID) {
		t.Fatal("unconfirmed")
	}
	now = now.Add(6 * time.Minute)
	if _, err := s.action(t.Context(), request{Op: "lab07.confirm", ID: first.Pending.ID}); err == nil {
		t.Fatal("expiry")
	}
	second := act(rq)
	if act(request{Op: "lab07.reject", ID: second.Pending.ID}).Rejections != 1 {
		t.Fatal("reject")
	}
	manual := act(request{Op: "lab07.manual", Payload: json.RawMessage(`{"base":"` + v.Digest + `","value":0}`)})
	if *manual.Pending.Candidate.Reading.Value != 0 {
		t.Fatal("zero")
	}
	next := act(rq)
	if _, err := s.action(t.Context(), request{Op: "lab07.confirm", ID: manual.Pending.ID}); err == nil {
		t.Fatal("replaced")
	}
	ack := request{Op: "lab07.confirm", ID: next.Pending.ID}
	end := act(ack)
	if end.Current.Revision != 2 || end.Previous == nil || len(end.Current.Evaluation.Triggers) != 0 || len(end.Current.Evaluation.Missing) != 1 {
		t.Fatal("revision")
	}
	if _, err := s.action(t.Context(), ack); err == nil {
		t.Fatal("replay")
	}
	var disk reviewLedger
	if err := disk.open(path); err != nil {
		t.Fatal(err)
	}
	if restored, err := disk.view(true); err != nil || restored.Digest != end.Digest || restored.Pending != nil {
		t.Fatal("restore", err)
	}
	if _, err := s.action(t.Context(), request{Op: "lab07.status", Peer: "lab/other"}); err == nil {
		t.Fatal("scope")
	}
	unmount()
	if _, err := s.agentCapability(t.Context(), "lab07_report", json.RawMessage("{}")); err == nil {
		t.Fatal("cached conclusion without guide")
	}
}
