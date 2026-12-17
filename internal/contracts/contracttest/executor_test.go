package contracttest_test

import (
	"sync"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

// Run the five wire scenarios against fresh receivers. A crash is simulated
// by losing the evidence, not by testing durable storage or a real connection.
func TestHandoff(t *testing.T) {
	cases := ct.Load(t).Cases
	if len(cases) != 5 {
		t.Fatal("expected F1-F5")
	}
	for _, tc := range cases {
		t.Run(tc.ID, func(t *testing.T) {
			l := ct.Load(t)
			e := ct.NewExecutor(l.Clock)
			p, r := l.Owner, l.Request
			if err := e.Allow(p, r); err != nil {
				t.Fatal(err)
			}
			switch tc.ID {
			case "F1", "F2":
				if tc.ID == "F2" {
					e.StopNextAt(c.Uncertain)
				}
				if _, err := e.Accept(t.Context(), p, r); err != nil {
					t.Fatal(err)
				} // lose reply
				got, err := e.Lookup(t.Context(), p, r.Operation())
				if err != nil || got.Status != tc.Expect.Status {
					t.Fatalf("lookup %+v %v", got, err)
				}
			case "F3":
				e.Revoke(r.GrantRef)
			case "F4":
				r.Artifact.Ref = "other"
			case "F5":
				e.Advance(301 * time.Second)
			default:
				t.Fatal("unknown case")
			}
			got, err := e.Accept(t.Context(), p, r)
			w, n := e.Counts()
			if err != nil || got.Status != tc.Expect.Status || w != tc.Expect.Writes || n != tc.Expect.Receipts {
				t.Fatalf("got %+v err=%v writes=%d receipts=%d want %+v", got, err, w, n, tc.Expect)
			}
		})
	}
}

func TestConcurrentOperationsAndReplays(t *testing.T) {
	l := ct.Load(t)
	e := ct.NewExecutor(l.Clock)
	a, b := l.Request, l.Request
	b.OperationID, b.TaskID, b.MessageID, b.GrantRef = "op-08", "T08", "m-02", "grant-08"
	var group sync.WaitGroup
	for _, r := range []c.Request{a, b} {
		p := l.Owner
		p.TaskID = r.TaskID
		if err := e.Allow(p, r); err != nil {
			t.Fatal(err)
		}
		for range 12 {
			group.Go(func() {
				got, err := e.Accept(t.Context(), p, r)
				if err != nil || got.Status != c.Committed || got.TaskID != r.TaskID || got.Operation != r.Operation() {
					t.Errorf("wrong receipt %+v %v", got, err)
				}
			})
		}
	}
	group.Wait()
	if w, n := e.Counts(); w != 2 || n != 2 {
		t.Fatalf("writes=%d receipts=%d", w, n)
	}
	if v, _ := e.Lookup(t.Context(), l.Owner, b.Operation()); v.Status != c.Denied {
		t.Fatal("cross-task lookup")
	}
	a.PlanVersion++
	if v, _ := e.Accept(t.Context(), l.Owner, a); v.Status != c.Denied {
		t.Fatal("id rebound")
	}
	e.Revoke(b.GrantRef)
	p := l.Owner
	p.TaskID = b.TaskID
	if v, _ := e.Lookup(t.Context(), p, b.Operation()); v.Status != c.Denied {
		t.Fatal("revoked lookup")
	}
}

func TestReceiptStagesAndCancellation(t *testing.T) {
	l := ct.Load(t)
	p, r := l.Owner, l.Request
	for _, s := range []c.Status{c.Received, c.Accepted} {
		e := ct.NewExecutor(l.Clock)
		if err := e.Allow(p, r); err != nil {
			t.Fatal(err)
		}
		e.StopNextAt(s)
		got, err := e.Accept(t.Context(), p, r)
		if err != nil || got.Status != s {
			t.Fatal(got, err)
		}
		got, err = e.Cancel(t.Context(), p, r.Operation())
		if err != nil || got.Status != c.Cancelled {
			t.Fatal(got, err)
		}
		got, err = e.Accept(t.Context(), p, r)
		if err != nil || got.Status != c.Cancelled {
			t.Fatal(got, err)
		}
		if w, n := e.Counts(); w+n != 0 {
			t.Fatal("cancelled operation ran")
		}
	}
}
