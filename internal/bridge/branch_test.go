package bridge_test

import (
	"errors"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestPrivateBranchGrant(t *testing.T) {
	h := &bridge.Host{Node: "sender/pc", Owner: "sender"}
	peer := "receiver/pc"
	sh, err := h.ShareBranch(t.Context(), peer, []byte(`{"events.js":"module.exports=1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !sh.Project || !sh.Branch || len(h.List(peer)) != 0 || len(h.List("")) != 0 {
		t.Fatal("checkpoint published in general directory")
	}
	p := c.Principal{Node: peer, TaskID: sh.Task, Subject: "receiver", Audience: "member"}
	r := c.Request{From: peer, To: h.Node, ProtocolVersion: c.Version, Provider: "host",
		TaskID: sh.Task, GrantRef: sh.ID, Capability: "artifact.verify", CapabilityVersion: 1,
		StepID: "read", PlanVersion: 1, AttemptID: "a1", MessageID: "message",
		OperationID: "operation", ExpiresAt: time.Now().Add(time.Minute)}
	if _, err = h.Accept(t.Context(), p, r); err != nil {
		t.Fatal("recipient cannot verify", err)
	}
	stranger, probe := p, r
	stranger.Node = "third/desk"
	stranger.Subject = "third"
	probe.From = stranger.Node
	if _, err = h.Accept(t.Context(), stranger, probe); !errors.Is(err, c.ErrDenied) {
		t.Fatal("wrong grant audience", err)
	}
	for _, op := range []string{"project.delegate", "project.release"} {
		r.Capability = op
		if _, err := h.Accept(t.Context(), p, r); !errors.Is(err, c.ErrUnsupported) {
			t.Fatalf("branch exposed %s: %v", op, err)
		}
	}
	h.Revoke(sh.ID)
	r.Capability = "artifact.verify"
	if _, err = h.Accept(t.Context(), p, r); !errors.Is(err, c.ErrDenied) {
		t.Fatal("revoked grant accepted", err)
	}
	normal, err := h.ShareProject(t.Context(), peer, []byte(`{"a.js":"export default 1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if list := h.List(peer); len(list) != 1 || list[0].ID != normal.ID {
		t.Fatal("ordinary project grant changed")
	}
}
