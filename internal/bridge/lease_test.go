package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestProjectLeaseCannotResurrect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		who := c.Principal{Subject: "owner", Node: "boss", Audience: "owner", TaskID: "T"}
		var run context.Context
		var finish func(string, *Share, error)
		starts := 0
		h := Host{Node: "peer", Inbox: &Inbox{}, Profile: func() c.Resources {
			return c.Resources{Node: "peer", Subject: "owner", Fingerprint: "pinned", Slots: 1, Online: true}
		}, OpenText: func() TextWorker {
			return TextWorker{Start: func(r context.Context, _ string, _ TextWork, done func(string, *Share, error)) error {
				run, finish = r, done
				starts++
				return nil
			}, Guide: func(string) error { t.Fatal("expired guide reached worker"); return nil }, Close: func() {}}
		}}
		g, err := h.AllowProject(ctx, who.Node, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := c.Request{ProtocolVersion: c.Version, Provider: "host", Capability: ProjectCapability, CapabilityVersion: LeasedProject, OperationID: "plan/exec", AttemptID: "a", MessageID: "m", GrantRef: g.ID, From: who.Node, To: h.Node, TaskID: "T", StepID: "part", PlanVersion: 1, ExpiresAt: time.Now().Add(time.Minute)}
		r.Arguments, _ = json.Marshal(TextWork{Instruction: "work", Project: true, Revision: 1, LeaseUntil: time.Now().Add(ProjectLease).UnixMilli()})
		legacy := r
		legacy.CapabilityVersion = 1
		if _, err = h.Accept(ctx, who, legacy); !errors.Is(err, c.ErrInvalid) {
			t.Fatal("downgraded", err)
		}
		if result, err := h.Accept(ctx, who, r); err != nil || result.Status != c.Accepted {
			t.Fatal(result, err)
		}
		renew := r
		renew.Capability, renew.CapabilityVersion, renew.OperationID = LeaseCapability, 1, "plan/heartbeat"
		renew.Arguments, _ = json.Marshal(r.OperationID)
		time.Sleep(3 * time.Second)
		renew.ExpiresAt = time.Now().Add(ProjectLease)
		bad := renew
		bad.AttemptID = "another"
		if _, err = h.Accept(ctx, who, bad); !errors.Is(err, c.ErrDenied) {
			t.Fatal(err)
		}
		bad = renew
		bad.ExpiresAt = bad.ExpiresAt.Add(time.Minute)
		if _, err = h.Accept(ctx, who, bad); !errors.Is(err, c.ErrConflict) {
			t.Fatal(err)
		}
		if _, err = h.Accept(ctx, who, renew); err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second)
		if run.Err() != nil {
			t.Fatal("old timer cancelled a renewed worker")
		}
		if _, err = h.Accept(ctx, who, renew); err != nil {
			t.Fatal(err)
		}
		if _, err = h.Lookup(ctx, who, r.Operation()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2100 * time.Millisecond)
		synctest.Wait()
		if run.Err() == nil {
			t.Fatal("worker was not interrupted on partition")
		}
		renew.ExpiresAt = time.Now().Add(ProjectLease)
		if _, err = h.Accept(ctx, who, renew); !errors.Is(err, c.ErrConflict) {
			t.Fatal("late renew", err)
		}
		guide := renew
		guide.Capability, guide.OperationID = GuideCapability, "plan/guide"
		guide.Arguments, _ = json.Marshal(PlanGuide{Revision: 2, Operation: r.OperationID, Text: "late"})
		if _, err = h.Accept(ctx, who, guide); !errors.Is(err, c.ErrConflict) {
			t.Fatal("late guide", err)
		}
		finish("late output", nil, nil)
		got, err := h.Accept(ctx, who, r)
		if err != nil || starts != 1 || got.Status != c.Cancelled || got.Code != LeaseExpired || got.Result != nil {
			t.Fatal("stale publication", got, err)
		}
	})
}
