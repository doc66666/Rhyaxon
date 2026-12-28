//go:build mesh

package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

func TestDeskLabReview(t *testing.T) {
	owner := freshID("u-") + "/"
	home := enrolledStation(t, owner+freshID("d-"), offline{})
	away := enrolledStation(t, owner+freshID("d-"), offline{})
	deskPair(t, home, away)
	unmount, err := home.mountGuides(t.Context(), filepath.Join(ct.Load(t).Dir, "guides.json"))
	mustPlan(t, err)
	now := time.Now()
	home.lesson.now = func() time.Time { return now }
	path := filepath.Join(t.TempDir(), "state.lab07.json")
	mustPlan(t, home.lesson.open(path))
	source, viewer := home.host.Node, away.host.Node
	var start labView
	deskDo(t, home, request{Op: "lab07.start"}, &start)
	call := func(a labResume, out any, want bool) {
		t.Helper()
		v, err := away.action(t.Context(), request{Op: "desk.lab", Peer: source, Payload: deskJSON(a)})
		if (err == nil) != want {
			t.Fatalf("%s expected success %v, got %v", a.Action, want, err)
		}
		if out != nil && err == nil {
			raw := deskJSON(v)
			if strings.Contains(string(raw), "LOCAL_ONLY_") || strings.Contains(string(raw), "private_note") {
				t.Fatal("private data in review")
			}
			mustPlan(t, json.Unmarshal(raw, out))
		}
	}
	status := labResume{Action: "status"}
	if home.lesson.hasAccess(viewer, "read-only-snapshot") {
		t.Fatal("reading a snapshot granted report access")
	}
	call(status, nil, false)
	grant := func() { deskDo(t, home, request{Op: "desk.labAllow", Peer: viewer}, nil) }
	grant()
	var v labView
	read := func() {
		v = labView{}
		call(status, &v, true)
		if v.Task != start.Task || v.Version == "" || v.Focus != "S3" {
			t.Fatal("wrong report")
		}
	}
	read()
	for _, op := range []string{"preview", "share", "sample", "start", "probe.register"} {
		call(labResume{Action: op, Version: v.Version}, nil, false)
	}
	var cache struct {
		Unchanged bool
		Task      string
	}
	call(labResume{Action: "status", Version: v.Version}, &cache, true)
	if !cache.Unchanged || cache.Task != "" {
		t.Fatal("unchanged report retransmitted")
	}
	var draft labDraft
	deskDo(t, home, request{Op: "lab07.preview", Payload: deskJSON(map[string]string{"base": v.Digest, "recipient": viewer})}, &draft)
	value := 29.9
	propose := func() labResume {
		read()
		manual := labResume{Action: "manual", Base: v.Digest, Version: v.Version, Value: &value}
		call(manual, nil, true)
		call(manual, nil, false)
		read()
		if v.Pending == nil || v.Pending.ID != "" || v.Current.Revision != 1 {
			t.Fatal("proposal leaked a handle or changed current revision")
		}
		return labResume{Action: "confirm", Version: v.Version}
	}
	expired := propose()
	now = now.Add(5 * time.Minute)
	call(expired, nil, false)
	old := propose()
	call(labResume{Action: "reject", Version: old.Version}, nil, true)
	read()
	if v.Rejections != 1 || v.Digest != start.Digest {
		t.Fatal("rejected change was applied")
	}
	if _, err := home.action(t.Context(), request{Op: "lab07.share", ID: draft.ID}); err == nil {
		t.Fatal("old preview usable")
	}
	stale := propose()
	mustPlan(t, home.grantDesk(viewer, false))
	call(status, nil, false)
	mustPlan(t, home.grantDesk(viewer, true))
	call(status, nil, false)
	grant()
	read()
	if v.Pending != nil {
		t.Fatal("revoked proposal reappeared")
	}
	call(stale, nil, false)
	final := propose()
	call(old, nil, false)
	call(final, nil, true)
	call(final, nil, false)
	read()
	if v.Current.Revision != 2 || len(v.Current.Evaluation.Triggers) != 0 || v.Previous == nil || len(v.Previous.Evaluation.Triggers) != 1 || v.Pending != nil || len(home.host.List("")) != 0 || len(away.host.List("")) != 0 || away.lesson.exp != nil {
		t.Fatal("revision, transfer or storage boundary")
	}
	var loaded reviewLedger
	mustPlan(t, loaded.open(path))
	saved, err := loaded.view(true)
	mustPlan(t, err)
	if saved.Digest != v.Digest {
		t.Fatal("continuation not persisted on owner")
	}
	unmount()
	call(status, nil, false)
}

func TestDeskLabConcurrentConfirm(t *testing.T) {
	owner := freshID("u-") + "/"
	home := enrolledStation(t, owner+freshID("d-"), offline{})
	away := enrolledStation(t, owner+freshID("d-"), offline{})
	deskPair(t, home, away)
	stop, err := home.mountGuides(t.Context(), filepath.Join(ct.Load(t).Dir, "guides.json"))
	mustPlan(t, err)
	defer stop()
	var start, pending, remote labView
	deskDo(t, home, request{Op: "lab07.start"}, &start)
	deskDo(t, home, request{Op: "lab07.manual", Payload: deskJSON(map[string]any{"base": start.Digest, "value": 29.9})}, &pending)
	deskDo(t, home, request{Op: "desk.labAllow", Peer: away.host.Node}, nil)
	remoteAction := func(q labResume) request { return request{Op: "desk.lab", Peer: home.host.Node, Payload: deskJSON(q)} }
	deskDo(t, away, remoteAction(labResume{Action: "status"}), &remote)
	if remote.Pending == nil || remote.Pending.ID != "" || pending.Pending == nil || pending.Pending.ID == "" {
		t.Fatal("confirmation handles not scoped")
	}
	barrier := make(chan struct{})
	result := make(chan error, 2)
	confirm := func(s *station, r request) {
		<-barrier
		_, err := s.action(t.Context(), r)
		result <- err
	}
	go confirm(away, remoteAction(labResume{Action: "confirm", Version: remote.Version}))
	go confirm(home, request{Op: "lab07.confirm", ID: pending.Pending.ID})
	close(barrier)
	x, y := <-result, <-result
	if (x == nil) == (y == nil) {
		t.Fatalf("expected only one commit, got %v / %v", x, y)
	}
	var final labView
	deskDo(t, home, request{Op: "lab07.status"}, &final)
	if final.Current.Revision != 2 || len(final.Current.Corrections) != 1 || final.Pending != nil {
		t.Fatal("concurrent commit duplicated or lost")
	}
}
