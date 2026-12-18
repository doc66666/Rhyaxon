package contracts

import (
	"context"
	"time"
)

// Identity comes from the authenticated peer pin. Resources are hints for
// planning, never evidence of a grant. Tools describe presence, not versions.
type Resources struct {
	Node        string     `json:"node"`
	Subject     string     `json:"subject"`
	Fingerprint string     `json:"fingerprint"`
	OS          string     `json:"os"`
	Arch        string     `json:"arch"`
	CPU         int        `json:"cpu"`
	Slots       int        `json:"slots"`
	Tools       []string   `json:"tools"`
	Tags        []string   `json:"tags"`
	Files       []Artifact `json:"files,omitempty"`
	Online      bool       `json:"online"`
	Route       string     `json:"route"`
	Expires     time.Time  `json:"expires"`
}
type Needs struct {
	OS     string   `json:"os,omitempty"`
	Arch   string   `json:"arch,omitempty"`
	CPU    int      `json:"cpu,omitempty"`
	Tools  []string `json:"tools,omitempty"`
	Tags   []string `json:"tags,omitempty"`
	SHA256 []string `json:"sha256,omitempty"`
}
type Directory interface {
	Candidates(context.Context, Principal, Needs) ([]Resources, error)
}
