package bridge

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestOwnWorkAdmissionAfterIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := c.Principal{Node: "lab/teacher", Subject: "lab", Audience: "own-device", TaskID: "class"}
		var run context.Context
		var finish func(string, *Share, error)
		h := Host{Node: "lab/worker", Owner: "lab", Inbox: &Inbox{},
			OwnEpoch: func(c.Principal) string { return "paired" },
			Profile: func() c.Resources {
				return c.Resources{ProfileVersion: 1, Node: "lab/worker", Subject: "lab", Fingerprint: "pin", Slots: 1, Online: true}
			},
			OpenText: func() TextWorker {
				return TextWorker{Start: func(ctx context.Context, _ string, _ TextWork, done func(string, *Share, error)) error {
					run, finish = ctx, done
					return nil
				}, Close: func() {}}
			},
		}
		h.EnsureOwnWork(t.Context(), p, true)
		var g Share
		for _, s := range h.List(p.Node) {
			if s.Automatic && s.Project {
				g = s
			}
		}
		if g.ID == "" {
			t.Fatal("missing own-device project")
		}
		time.Sleep(time.Until(g.Expires) - time.Second)
		r := c.Request{ProtocolVersion: c.Version, Provider: "host", Capability: ProjectCapability, CapabilityVersion: LeasedProject, OperationID: "plan/test", MessageID: "m", AttemptID: "a", From: p.Node, To: h.Node, TaskID: p.TaskID, StepID: "run", PlanVersion: 1, GrantRef: g.ID, ExpiresAt: time.Now().Add(time.Minute)}
		r.Arguments, _ = json.Marshal(TextWork{Instruction: "work", Project: true, Revision: 1, LeaseUntil: time.Now().Add(ProjectLease).UnixMilli()})
		if result, err := h.Accept(t.Context(), p, r); err != nil || result.Status != c.Accepted {
			t.Fatal(result, err)
		}
		time.Sleep(2 * time.Second)
		h.EnsureOwnWork(t.Context(), p, true)
		if got, err := h.Lookup(t.Context(), p, r.Operation()); err != nil || got.Status != c.Accepted || run.Err() != nil {
			t.Fatal("lost active work at idle offer expiry", got, err, run.Err())
		}
		finish("done", nil, nil)
		if got, err := h.Lookup(t.Context(), p, r.Operation()); err != nil || got.Status != c.Committed {
			t.Fatal("lost receipt", got, err)
		}
	})
}
