//go:build mesh

package main

import (
	"context"
	"fmt"
	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSparseBridgeComponents(t *testing.T) {
	self := mapKey("home")
	net := localNetwork{Topology: []mapRow{{ID: self}}}
	epochs := map[string]string{}
	for _, p := range []string{"A", "B", "C", "visitor"} {
		var peer localPeer
		peer.Node, peer.Online, peer.Connected = p, true, true
		net.Peers = append(net.Peers, peer)
		net.Topology = append(net.Topology, mapRow{ID: mapKey(p), Hops: 1, Links: []mapEdge{{self, "direct"}}})
		if p != "visitor" {
			epochs[p] = "owned"
		}
	}
	got := bridgeCandidates(net, epochs)
	if len(got) != 3 || slices.Contains(got, "visitor") {
		t.Fatal(got)
	}
	net.Topology[1].Links = append(net.Topology[1].Links, mapEdge{mapKey("C"), "available"})
	if got = bridgeCandidates(net, epochs); len(got) != 2 {
		t.Fatal(got)
	}
	net.Topology[2].Links = append(net.Topology[2].Links, mapEdge{mapKey("C"), "relay"})
	if got = bridgeCandidates(net, epochs); len(got) > 1 {
		t.Fatal(got)
	}
	net.Topology[2].Links[1].Route = "offline"
	if got = bridgeCandidates(net, epochs); len(got) != 2 {
		t.Fatal(got)
	}
	net.Peers[1].Connected = false
	if got = bridgeCandidates(net, epochs); len(got) > 1 {
		t.Fatal(got)
	}
}

func TestDestinationPaths(t *testing.T) {
	p := planProgress{planBinding: planBinding{Creator: "dest"}, Phase: "completed", Deliveries: map[string]bridge.Delivery{"run": {Folder: "C:/work/axon-234", Digest: "abcdef"}}, Answer: "C:/work/axon-234/file.txt"}
	q := portablePlan(p)
	if !pendingFiles(q, "dest") || strings.Contains(q.Answer, "C:/work") || !strings.Contains(p.Answer, "C:/work") {
		t.Fatal(q)
	}
	if shown := presentedPlan(q, "dest"); shown.Phase != "receiving" || shown.Answer != "" {
		t.Fatal(shown)
	}
	if shown := presentedPlan(q, "observer"); strings.Contains(shown.Answer, "abcdef") {
		t.Fatal(shown)
	}
	d := q.Deliveries["run"]
	d.Folder = "D:/here/axon-112"
	q.Deliveries["run"] = d
	localDeliveryPaths(&q)
	if q.Answer != "D:/here/axon-112/file.txt" || pendingFiles(q, "dest") {
		t.Fatal(q)
	}
}

func TestCrossJobVerifiedFiles(t *testing.T) {
	s := new(station)
	s.coop.dir = t.TempDir()
	s.host = &bridge.Host{Node: "sender"}
	j := &coopJob{Spec: coopSpec{ID: "C-abcdefghijklmnop", Origin: "sender"}}
	for _, b := range []string{"one", "two"} {
		raw, h, err := (rhyax.StepFiles{"a.txt": []byte(b)}).Pack()
		if err != nil {
			t.Fatal(err)
		}
		if err = s.cacheOutput(j.Spec.ID, h, raw); err != nil {
			t.Fatal(err)
		}
		if err = s.cacheOutput(j.Spec.ID, h, append(raw, 'x')); err == nil {
			t.Fatal("accepted modified bytes")
		}
		j.Reports = append(j.Reports, coopReport{State: "done", Outputs: []string{h}})
	}
	if err := s.publishOutputs(j); err != nil {
		t.Fatal(err)
	}
	if len(j.Files) != 2 {
		t.Fatal(j.Files)
	}
	for i, name := range []string{"a.txt", "a (2).txt"} {
		b, e := os.ReadFile(filepath.Join(s.coop.dir, "deliveries", j.Spec.ID, name))
		if e != nil || string(b) != []string{"one", "two"}[i] {
			t.Fatal(e, string(b))
		}
	}
	j.Spec.ID = "C-qrstuvwxyzabcdef"
	if err := s.publishOutputs(j); err == nil {
		t.Fatal("cross-job data reuse")
	}
}

func TestLocalProjectWithoutRemoteOffer(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	mustPlan(t, err)
	t.Cleanup(func() { w.Close() })
	e, err := rhyax.NewLocalAt("", offline{}, w, true)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	s := localStation(e, freshID("u-")+"/"+freshID("d-"))
	mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
	t.Cleanup(func() { s.link.Close() })
	s.tools = []string{"node"}
	ids, grants, err := s.projectScope(nil, "node")
	if err != nil || len(ids) != 1 || ids[0] != s.host.Node || grants[s.host.Node] != localProjectGrant(s.fingerprint) {
		t.Fatal(ids, grants, err)
	}
	if _, _, err = s.projectScope([]string{"unavailable"}, "node"); err == nil {
		t.Fatal("changed explicit target")
	}
	if _, _, err = s.projectScope(nil, "python"); err == nil {
		t.Fatal("selected missing tool")
	}
}

func TestPauseDrainsWorkerBeforeReview(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var reviews atomic.Int32
	a := planNode(t, "home", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "navigator":
			return `{"steps":[{"id":"work","node":"lab/home","check":"verify"}]}`, nil
		case "delegate":
			close(started)
			select {
			case <-release:
				return "done", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		case "reconcile":
			reviews.Add(1)
			return `{"answer":"ok"}`, nil
		}
		return "", fmt.Errorf("unexpected role %s", in.Role)
	}))
	id, err := a.startPlan(planInput{Goal: "verify", Peers: []string{a.host.Node}})
	mustPlan(t, err)
	v := a.plans.get(id)
	limit := time.After(10 * time.Second)
	select {
	case <-started:
	case <-limit:
		t.Fatal(v.snapshot())
	}
	mustPlan(t, a.setPaused(id, true))
	close(release)
	for v.snapshot().State["work"] != "completed" {
		select {
		case <-limit:
			t.Fatal(v.snapshot())
		case <-time.After(10 * time.Millisecond):
		}
	}
	p := v.snapshot()
	if !p.Paused || p.Phase != "running" || reviews.Load() != 0 || strings.Contains(strings.Join(p.Events, " "), "核对结果") {
		t.Fatalf("advanced during pause: %+v", p)
	}
	mustPlan(t, a.resumePlan(id))
	select {
	case <-v.done:
	case <-limit:
		t.Fatal(v.snapshot())
	}
	if v.snapshot().Phase != "completed" || reviews.Load() != 1 {
		t.Fatal(v.snapshot(), reviews.Load())
	}
}

func TestInvitationWatch(t *testing.T) {
	var book coopBook
	a, b := book.invitationWatch(), book.invitationWatch()
	change := func(phase string) {
		book.Lock()
		defer book.Unlock()
		mustPlan(t, book.change(&coopJob{Phase: phase}))
	}
	change("running")
	select {
	case <-a:
		t.Fatal("unrelated task woke invitation stream")
	default:
	}
	change("invited")
	for _, ch := range []<-chan struct{}{a, b} {
		select {
		case <-ch:
		default:
			t.Fatal("listener not notified")
		}
	}
	next := book.invitationWatch()
	select {
	case <-next:
		t.Fatal("new listener replayed stale invite")
	default:
	}
	change("invited")
	select {
	case <-next:
	default:
		t.Fatal("second invitation lost")
	}
}
