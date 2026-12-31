package bridge

import (
	"context"
	"errors"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestProjectRecoverSingleOperation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &Host{Node: "worker", Owner: "user", live: map[string]*live{}}
	req := c.Request{From: "leader", To: h.Node, GrantRef: "grant", OperationID: "op", TaskID: "task", AttemptID: "attempt", StepID: "step", PlanVersion: 3, Capability: ProjectCapability, CapabilityVersion: LeasedProject}
	tr := &turn{standby: "backup", step: req.StepID, operationAttempt: req.AttemptID, revision: req.PlanVersion, author: c.Principal{Node: req.From, Subject: h.Owner, Audience: "own-device", TaskID: req.TaskID}, receipt: c.Receipt{Status: c.Accepted}, cancel: cancel}
	defer tr.stopLease()
	until := time.Now().Add(time.Hour)
	h.live["grant"] = &live{Share: Share{ID: "grant", Peer: req.From, Kind: "plan", Project: true, Automatic: true, Expires: until}, bound: req.TaskID, turns: map[string]*turn{"op": tr}}
	if !h.armLease(tr, time.Now().Add(time.Second)) {
		t.Fatal("cannot arm")
	}
	before := tr.lease
	if time.Until(before) <= ProjectLease || ProjectHorizon(false) != ProjectLease {
		t.Fatal("missing handoff grace")
	}
	if h.armLease(tr, time.Now().Add(-time.Millisecond)) || h.armLease(tr, time.Now().Add(ProjectHorizon(true))) {
		t.Fatal("admission window changed")
	}
	h.OwnEpoch = func(c.Principal) string { return "new" }
	if _, _, _, err := h.RecoverProject("backup", req); !errors.Is(err, c.ErrDenied) {
		t.Fatal("retired pairing renewed")
	}
	h.OwnEpoch = nil
	for _, mutate := range []func(*c.Request){func(q *c.Request) { q.TaskID = "other" }, func(q *c.Request) { q.AttemptID = "other" }, func(q *c.Request) { q.PlanVersion++ }, func(q *c.Request) { q.StepID = "other" }, func(q *c.Request) { q.From = "other" }} {
		q := req
		mutate(&q)
		if _, _, _, err := h.RecoverProject("backup", q); !errors.Is(err, c.ErrDenied) {
			t.Fatal(err)
		}
	}
	if _, _, _, err := h.RecoverProject("viewer", req); !errors.Is(err, c.ErrDenied) || !tr.lease.Equal(before) {
		t.Fatal("viewer renewed")
	}
	if st, _, _, err := h.RecoverProject("backup", req); err != nil || st != c.Accepted || !tr.lease.After(before) {
		t.Fatal(st, err)
	}
	tr.stopLease()
	tr.lease = time.Now().Add(-time.Second)
	if st, code, _, err := h.RecoverProject("backup", req); err != nil || st != c.Cancelled || code != LeaseExpired || ctx.Err() == nil {
		t.Fatal(st, code, err)
	}
	data := []byte("verified")
	tr.receipt = c.Receipt{Status: c.Committed, Result: &c.Result{Summary: "done"}}
	tr.file = "file"
	h.live["file"] = &live{Share: Share{ID: "file", Kind: "file", Peer: req.From, Project: true, Artifact: &c.Artifact{SHA256: hash(data)}, Expires: until}, data: data}
	for range 2 {
		st, _, b, err := h.RecoverProject("backup", req)
		if st != c.Committed || err != nil || string(b) != "verified" || len(h.live["grant"].turns) != 1 {
			t.Fatal(st, err)
		}
		b[0] = 'x'
	}
	data[0] = 'x'
	if _, _, _, err := h.RecoverProject("backup", req); !errors.Is(err, c.ErrConflict) {
		t.Fatal(err)
	}
}
