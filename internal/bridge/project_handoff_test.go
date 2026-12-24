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

func TestProjectHandoffLease(t *testing.T) {
	for _, mode := range []string{"working", "expired", "unsent"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				old := c.Principal{Subject: "owner", Node: "old", Audience: "own-device", TaskID: "project"}
				next := old
				next.Node = "next"
				starts, closes := 0, 0
				var finish func(string, *Share, error)
				h := Host{Node: "peer", Owner: "owner", Inbox: &Inbox{}, Profile: func() c.Resources {
					return c.Resources{Node: "peer", Subject: "owner", Tools: []string{"node"}, Fingerprint: "pin", Slots: 1, Online: true}
				},
					OpenText: func() TextWorker {
						return TextWorker{Start: func(_ context.Context, _ string, _ TextWork, done func(string, *Share, error)) error {
							finish = done
							starts++
							return nil
						}, Close: func() { closes++ }}
					}}
				a, err := h.AllowProject(ctx, old.Node, nil)
				if err != nil {
					t.Fatal(err)
				}
				b, err := h.AllowProject(ctx, next.Node, nil)
				if err != nil {
					t.Fatal(err)
				}
				r := c.Request{ProtocolVersion: c.Version, Provider: "host", Capability: ProjectCapability, CapabilityVersion: LeasedProject, OperationID: "plan/work", AttemptID: "attempt", MessageID: "m", GrantRef: a.ID, From: old.Node, To: h.Node, TaskID: old.TaskID, StepID: "invent", PlanVersion: 1, ExpiresAt: time.Now().Add(time.Minute)}
				r.Arguments, _ = json.Marshal(TextWork{Instruction: "write", Project: true, Revision: 1, LeaseUntil: time.Now().Add(ProjectLease).UnixMilli()})
				if mode != "unsent" {
					if rec, err := h.Accept(ctx, old, r); err != nil || rec.Status != c.Accepted {
						t.Fatal(rec, err)
					}
				}
				if mode == "expired" {
					time.Sleep(ProjectLease + time.Second)
				} else {
					time.Sleep(3 * time.Second)
				}
				move := r
				move.From, move.GrantRef, move.OperationID, move.Capability, move.CapabilityVersion = next.Node, b.ID, "handoff", ProjectHandoffCapability, 1
				claim := ProjectHandoff{From: old.Node, Task: old.TaskID, Grant: a.ID, Pending: []string{r.OperationID}}
				move.Arguments, _ = json.Marshal(claim)
				stranger := next
				stranger.Subject = "other"
				if _, err := h.Accept(ctx, stranger, move); !errors.Is(err, c.ErrDenied) {
					t.Fatal("cross-owner", err)
				}
				wrong := claim
				wrong.Digests = map[string]string{"invent": "unrelated"}
				bad := move
				bad.Arguments, _ = json.Marshal(wrong)
				if _, err := h.Accept(ctx, next, bad); !errors.Is(err, c.ErrNotFound) {
					t.Fatal("unknown digest", err)
				}
				for i := 0; i < 2; i++ {
					rec, err := h.Accept(ctx, next, move)
					var result HandoffResult
					if err != nil || rec.Result == nil || json.Unmarshal(rec.Result.Data, &result) != nil {
						t.Fatal("move", err)
					}
					switch mode {
					case "working":
						if result.Status[r.OperationID] != c.Accepted {
							t.Fatal(result)
						}
					case "expired":
						if result.Codes[r.OperationID] != LeaseExpired || closes != 1 {
							t.Fatal(result, closes)
						}
					case "unsent":
						if result.Status[r.OperationID] != "absent" {
							t.Fatal(result)
						}
					}
				}
				if _, err := h.Accept(ctx, old, r); err == nil {
					t.Fatal("late dispatch accepted")
				}
				if _, err := h.Lookup(ctx, old, r.Operation()); err == nil {
					t.Fatal("old receipt readable")
				}
				if mode == "unsent" {
					if starts != 0 {
						t.Fatal("unexpected start")
					}
					return
				}
				time.Sleep(4 * time.Second)
				file, err := h.ShareProject(ctx, old.Node, []byte(`{"file.js":"ok"}`))
				if err != nil {
					t.Fatal(err)
				}
				finish("done", &file, nil)
				got, err := h.Lookup(ctx, next, r.Operation())
				if err != nil || starts != 1 {
					t.Fatal("receipt", got, err)
				}
				if mode == "expired" {
					if got.Status != c.Cancelled || got.Result != nil {
						t.Fatal("expired write", got)
					}
				} else {
					var result WorkResult
					if got.Status != c.Committed || json.Unmarshal(got.Result.Data, &result) != nil || result.Output == nil || result.Output.Peer != next.Node {
						t.Fatal("not transferred", got)
					}
				}
			})
		})
	}
}
