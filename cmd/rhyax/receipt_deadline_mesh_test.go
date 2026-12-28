//go:build mesh

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type deadlineQuery struct {
	link
	ticket  c.Request
	queries int
}

func (d *deadlineQuery) Query(ctx context.Context, who c.Principal, op c.Operation) (c.Receipt, error) {
	if ctx.Err() != nil || op != d.ticket.Operation() {
		return c.Receipt{}, c.ErrInvalid
	}
	d.queries++
	r := c.Receipt{Operation: op, TaskID: d.ticket.TaskID, Status: c.Accepted}
	if d.queries > 1 && time.Now().After(d.ticket.ExpiresAt) {
		r.Status = c.Cancelled
		r.Code = "operation_cancelled"
	}
	return r, nil
}

func TestSwarmCollectTerminalAfterDeadline(t *testing.T) {
	a := planNode(t, "observer", offline{})
	req := c.Request{TaskID: "task", StepID: "1", AttemptID: "one", To: "lab/student", OperationID: "saved", ExpiresAt: time.Now().Add(120 * time.Millisecond)}
	wire := &deadlineQuery{link: a.link, ticket: req}
	a.link = wire
	v := &voyage{view: planProgress{Swarm: true, State: map[string]string{}}, active: map[string]*guideRoute{}, recovery: continuation{Pending: map[string]c.Request{"1": req}}}
	_, err := a.dispatch(t.Context(), v, c.PlanStep{ID: "1"}, candidate{}, bridge.TextWork{}, req)
	if err == nil || !strings.Contains(err.Error(), "超时") || wire.queries != 2 {
		t.Fatalf("expected terminal cancellation, got %v after %d queries", err, wire.queries)
	}
}
