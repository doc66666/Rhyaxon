package bridge

import (
	"encoding/json"
	"errors"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"testing"
	"time"
)

func TestProjectReadScope(t *testing.T) {
	h := &Host{Node: "lab/source"}
	grant := ProjectReader{Task: "task-a", Attempt: "round-1", Peer: "lab/target"}
	token, err := h.ExposeProject(grant, map[string]string{"x.js": "read only"}, "goal")
	if err != nil {
		t.Fatal(err)
	}
	if len(h.List(grant.Peer)) != 0 || len(h.List("")) != 0 {
		t.Fatal("index leaked")
	}
	read := func(peer, task, attempt, path string) error {
		args, _ := json.Marshal(ProjectChunk{Attempt: attempt, Path: path})
		p := c.Principal{Subject: "lab", Audience: "member", Node: peer, TaskID: task}
		r := c.Request{ProtocolVersion: c.Version, MessageID: "message", OperationID: "read", TaskID: task, StepID: "view", AttemptID: "request", PlanVersion: 1, From: peer, To: h.Node, Provider: "host", Capability: "project.chunk", CapabilityVersion: 1, GrantRef: token, Arguments: args, ExpiresAt: time.Now().Add(time.Minute)}
		_, err := h.Accept(t.Context(), p, r)
		return err
	}
	if err := read(grant.Peer, grant.Task, grant.Attempt, "x.js"); err != nil {
		t.Fatal(err)
	}
	for _, v := range [][4]string{{"lab/other", grant.Task, grant.Attempt, "x.js"}, {grant.Peer, "task-b", grant.Attempt, "x.js"}, {grant.Peer, grant.Task, "round-2", "x.js"}, {grant.Peer, grant.Task, grant.Attempt, "other.js"}} {
		if err := read(v[0], v[1], v[2], v[3]); !errors.Is(err, c.ErrDenied) && !errors.Is(err, c.ErrInvalid) {
			t.Fatal(v, err)
		}
	}
	other := grant
	other.Attempt = "replacement"
	h.ReleaseProject(other)
	if err := read(grant.Peer, grant.Task, grant.Attempt, "x.js"); err != nil {
		t.Fatal("release crossed attempt", err)
	}
	h.ReleaseProject(grant)
	if err := read(grant.Peer, grant.Task, grant.Attempt, "x.js"); !errors.Is(err, c.ErrDenied) {
		t.Fatal("retired attempt retained access", err)
	}
	token, err = h.ExposeProject(grant, map[string]string{"x.js": "another"}, "goal")
	if err != nil {
		t.Fatal(err)
	}
	h.Revoke(token)
	if err := read(grant.Peer, grant.Task, grant.Attempt, "x.js"); !errors.Is(err, c.ErrDenied) {
		t.Fatal(err)
	}
}
