// Package contracts defines Rhyaxon's v1 ports. It imports no application
// packages. Implementations belong to the role branches documented in #6.
package contracts

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

const Version = 1

var (
	ErrDisabled    = errors.New("adapter disabled")
	ErrInvalid     = errors.New("invalid request")
	ErrUnsupported = errors.New("unsupported capability or version")
	ErrDenied      = errors.New("access denied")
	ErrOffline     = errors.New("provider offline")
	ErrConflict    = errors.New("stale revision or attempt")
	ErrGap         = errors.New("snapshot required")
	ErrNotFound    = errors.New("no matching record")
)

// Principal is supplied by the authenticated host, never decoded from a frame.
// Node includes its owning network, e.g. "A/workstation". TaskID is the
// authorized local or delegated task. Audience selects a filtered view.
type Principal struct {
	Subject  string `json:"-"`
	Node     string `json:"-"`
	TaskID   string `json:"-"`
	Audience string `json:"-"`
}

type Capability struct {
	Name         string          `json:"name"`
	Provider     string          `json:"provider"`
	Version      uint32          `json:"version"`
	Kind         string          `json:"kind"` // read, write, export, control
	Scope        string          `json:"scope"`
	InputSchema  json.RawMessage `json:"inputSchema,omitempty"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Online       bool            `json:"online"`
	ViewOnly     bool            `json:"viewOnly,omitempty"`
	ExpiresAt    *time.Time      `json:"expiresAt,omitempty"`
}

// Artifact refers only to selected bytes. Ref is opaque, never a path or URL.
type Artifact struct {
	Ref    string `json:"ref"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type Request struct {
	ProtocolVersion   uint32          `json:"protocolVersion"`
	MessageID         string          `json:"messageId"`
	TaskID            string          `json:"taskId"`
	StepID            string          `json:"stepId"`
	PlanVersion       uint64          `json:"planVersion"`
	AttemptID         string          `json:"attemptId"`
	OperationID       string          `json:"operationId"`
	From              string          `json:"from"`
	To                string          `json:"to"`
	Provider          string          `json:"provider"`
	Capability        string          `json:"capability"`
	CapabilityVersion uint32          `json:"capabilityVersion"`
	Arguments         json.RawMessage `json:"arguments,omitempty"`
	Artifact          *Artifact       `json:"artifact,omitempty"`
	GrantRef          string          `json:"grantRef,omitempty"`
	ExpiresAt         time.Time       `json:"expiresAt"`
}

// Result is the allowed projection. Providers remove secrets and private context
// before returning. A rejected call returns an empty result and a typed error.
type Result struct {
	Summary  string          `json:"summary,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`
	Sources  []Citation      `json:"sources,omitempty"`
	Artifact *Artifact       `json:"artifact,omitempty"`
}

type Provider interface {
	List(context.Context, Principal) ([]Capability, error)
	Invoke(context.Context, Principal, Request) (Result, error)
}

// Catalog is the only capability surface given to the model. Propose returns
// either the result of an authorized read or a pending preview, never both.
type Catalog interface {
	List(context.Context, Principal) ([]Capability, error)
	Propose(context.Context, Principal, Request) (Proposal, error)
}

type Proposal struct {
	Result  *Result   `json:"result,omitempty"`
	Pending *Approval `json:"pending,omitempty"`
}

type Approval struct {
	ID          string    `json:"id"`
	Revision    uint64    `json:"revision"`
	OperationID string    `json:"operationId"`
	Digest      string    `json:"digest"`
	Preview     string    `json:"preview"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

type Decision struct {
	ID       string `json:"id"`
	Revision uint64 `json:"revision"`
	Digest   string `json:"digest"`
	Allow    bool   `json:"allow"`
}

// Approver is restricted to authenticated user actions. A denied decision
// records the refusal and returns no grant. Grants remain host-side.
type Approver interface {
	Decide(context.Context, Principal, Decision) (grantRef string, err error)
}
