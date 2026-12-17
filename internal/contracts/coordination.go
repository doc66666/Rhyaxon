package contracts

import (
	"context"
	"encoding/json"
	"time"
)

// Operation is scoped further by the authenticated caller. Never use a
// session, connection or Axon ID for idempotency.
type Operation struct {
	To          string `json:"to"`
	OperationID string `json:"operationId"`
}

func (r Request) Operation() Operation {
	return Operation{To: r.To, OperationID: r.OperationID}
}

type Status string

const (
	Received  Status = "received"
	Accepted  Status = "accepted"
	Committed Status = "committed"
	Denied    Status = "denied"
	Expired   Status = "expired"
	Cancelled Status = "cancelled"
	Uncertain Status = "uncertain"
)

type Receipt struct {
	Operation
	TaskID string  `json:"taskId"`
	Status Status  `json:"status"`
	Code   string  `json:"code,omitempty"`
	Result *Result `json:"result,omitempty"`
}

// An offer is permission to negotiate scope only. It carries no file bytes,
// grant, private arguments or executable instruction.
type Offer struct {
	To         string    `json:"to"`
	Capability string    `json:"capability"`
	Scope      string    `json:"scope"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

type Terms struct {
	Willing bool   `json:"willing"`
	Scope   string `json:"scope,omitempty"`
}

type Transport interface {
	Offer(context.Context, Principal, Offer) (Terms, error)
	Send(context.Context, Principal, Request) (Receipt, error)
	Query(context.Context, Principal, Operation) (Receipt, error)
}

// Transport stages authorized bytes separately. Accept resolves only the
// staged reference. Lookup and Cancel never start work.
type Executor interface {
	Accept(context.Context, Principal, Request) (Receipt, error)
	Lookup(context.Context, Principal, Operation) (Receipt, error)
	Cancel(context.Context, Principal, Operation) (Receipt, error)
}

// ExpectedRevision guards writes at the authority. Seq is a separate,
// contiguous cursor in this reader's filtered projection.
type Intent struct {
	TaskID           string          `json:"taskId"`
	ExpectedRevision uint64          `json:"expectedRevision"`
	PlanVersion      uint64          `json:"planVersion"`
	StepID           string          `json:"stepId"`
	AttemptID        string          `json:"attemptId"`
	OperationID      string          `json:"operationId"`
	Kind             string          `json:"kind"`
	Data             json.RawMessage `json:"data,omitempty"`
}

type Event struct {
	TaskID    string     `json:"taskId"`
	Seq       uint64     `json:"seq"`
	StepID    string     `json:"stepId"`
	AttemptID string     `json:"attemptId"`
	Kind      string     `json:"kind"`
	State     string     `json:"state"`
	Reason    string     `json:"reason,omitempty"`
	Evidence  []Artifact `json:"evidence,omitempty"`
}

type Snapshot struct {
	TaskID      string  `json:"taskId"`
	Revision    uint64  `json:"revision"`
	PlanVersion uint64  `json:"planVersion"`
	Seq         uint64  `json:"seq"`
	Steps       []Event `json:"steps"`
}

type TaskStore interface {
	Commit(context.Context, Principal, Intent) (Snapshot, error)
	Snapshot(ctx context.Context, caller Principal, taskID string) (Snapshot, error)
	After(ctx context.Context, caller Principal, taskID string, afterSeq uint64) ([]Event, error)
}
