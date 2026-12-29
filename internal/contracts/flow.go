package contracts

import "context"

// Flow is the authorized v1 projection. Separate graph metadata preserves
// compatibility with Snapshot and the ordered event cursor.
type Flow struct {
	Snapshot
	Phase   string              `json:"phase"`
	Round   int                 `json:"round"`
	Links   map[string][]string `json:"links"`
	Workers map[string]string   `json:"workers"`
	Marks   []Mark              `json:"marks,omitempty"`
	Updated int64               `json:"updated"`
}
type Mark struct {
	StepID    string `json:"stepId"`
	AttemptID string `json:"attemptId"`
	Kind      string `json:"kind"`
	Author    string `json:"author"`
	Text      string `json:"text"`
	At        int64  `json:"at"`
}
type FlowStore interface {
	TaskStore
	Flow(context.Context, Principal, string) (Flow, error)
}

// P2 proposes policy. Authority, live grants and execution stay with P4.
type Strategy string

const (
	Plan  Strategy = "plan"
	Swarm Strategy = "swarm"
)

type PlanStep struct {
	Delivery   string   `json:"delivery,omitempty"`
	Pinned     bool     `json:"pinned,omitempty"`
	Requires   *Needs   `json:"requires,omitempty"`
	ID         string   `json:"id"`
	Node       string   `json:"node"`
	Capability string   `json:"capability"`
	Check      string   `json:"check"`
	Depends    []string `json:"depends"`
}
type AssignmentPlan struct {
	TaskID  string     `json:"taskId"`
	Version uint64     `json:"version"`
	Boss    string     `json:"boss"`
	Mode    Strategy   `json:"mode"`
	Steps   []PlanStep `json:"steps"`
}
type BossPolicy interface {
	Propose(context.Context, Principal, Flow, []VisiblePeer) (AssignmentPlan, error)
	Handoff(context.Context, Principal, Flow, []VisiblePeer) (Intent, error)
}
