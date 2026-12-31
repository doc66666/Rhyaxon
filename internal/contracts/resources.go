package contracts

import (
	"context"
	"strings"
	"time"
)

// Peripheral is a public projection. Ref changes on re-registration. It is
// never sufficient to read a device without a separate, task-scoped grant.
type Peripheral struct {
	Sample      string `json:"sample,omitempty"`
	Ref         string `json:"ref"`
	Kind        string `json:"kind"`
	Source      string `json:"source"`
	Unit        string `json:"unit"`
	Online      bool   `json:"online"`
	Busy        bool   `json:"busy"`
	ViewOnly    bool   `json:"viewOnly"`
	CheckedAt   int64  `json:"checkedAt"`
	LastValidAt int64  `json:"lastValidAt,omitempty"`
}

// SkillHint is an opt-in summary. Only an exact grant authorizes loading.
type SkillHint struct {
	Tag         string `json:"tag"`
	Description string `json:"description"`
}

// ToolHint is host-written display data. Parameters, credentials, executable
// paths and MCP handles stay with the granting node.
type ToolHint struct {
	Capability  string `json:"capability,omitempty"`
	Tag         string `json:"tag"`
	Description string `json:"description"`
}

// Identity comes from the authenticated peer pin. Resources are hints for
// planning, never evidence of a grant. Tools describe presence, not versions.
type Resources struct {
	Queueable      bool         `json:"queueable,omitempty"` // saturated but still accepting work
	Unlimited      bool         `json:"unlimited,omitempty"`
	MCP            []ToolHint   `json:"mcp,omitempty"`
	Skills         []SkillHint  `json:"skills,omitempty"`
	CapabilityIDs  []string     `json:"capabilityIds,omitempty"`
	ProfileVersion uint64       `json:"profileVersion,omitempty"`
	DisplayName    string       `json:"displayName,omitempty"`
	Role           string       `json:"role,omitempty"`
	Description    string       `json:"description,omitempty"`
	Material       string       `json:"material,omitempty"`
	PeerReads      bool         `json:"peerReads,omitempty"`
	Devices        []Peripheral `json:"devices,omitempty"`
	Node           string       `json:"node"`
	Subject        string       `json:"subject"`
	Fingerprint    string       `json:"fingerprint"`
	OS             string       `json:"os"`
	Arch           string       `json:"arch"`
	CPU            int          `json:"cpu"`
	Slots          int          `json:"slots"`
	Tools          []string     `json:"tools"`
	Tags           []string     `json:"tags"`
	Files          []Artifact   `json:"files,omitempty"`
	Online         bool         `json:"online"`
	Route          string       `json:"route"`
	Expires        time.Time    `json:"expires"`
}

// Communication-only platforms never accept executable work.
func (r Resources) CommunicationOnly() bool {
	switch strings.ToLower(strings.TrimSpace(r.OS)) {
	case "android", "ios", "ipados":
		return true
	}
	return false
}

type Needs struct {
	Material string   `json:"material,omitempty"`
	Sample   string   `json:"sample,omitempty"`
	Devices  []string `json:"devices,omitempty"`
	OS       string   `json:"os,omitempty"`
	Arch     string   `json:"arch,omitempty"`
	CPU      int      `json:"cpu,omitempty"`
	Tools    []string `json:"tools,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	SHA256   []string `json:"sha256,omitempty"`
}

// Evidence tasks are read-only. An explicit device is pinned. A named
// sample allows Sinan to select another grant for that same measurement.
func (n Needs) Evidence() bool { return n.Material != "" || n.Sample != "" || len(n.Devices) > 0 }

type Directory interface {
	Candidates(context.Context, Principal, Needs) ([]Resources, error)
}
