package contracts

import (
	"context"
	"time"
)

// SearchQuery is learning.search v1 input. Sources in Result must be filtered
// before ranking. An authorized search with no visible hits returns no sources.
type SearchQuery struct {
	Passage    bool     `json:"passage,omitempty"`
	Collection string   `json:"collection"`
	Current    string   `json:"current"`
	Compare    []string `json:"compare,omitempty"`
	Text       string   `json:"text"`
}

type Citation struct {
	Source  string `json:"source"` // version/section, e.g. G2/2.1
	SHA256  string `json:"sha256"`
	Excerpt string `json:"excerpt"`
}

// Selection and Exported stay local. Only approved bytes and the matching
// artifact reference can be handed over to the transport.
type Selection struct {
	Collection string
	Revision   string
	Rows       []string
	Columns    []string
	Purpose    string
	Recipient  string
}

type Exported struct {
	Artifact Artifact
	Content  []byte `json:"-"`
}

type Draft interface {
	Export(context.Context, Principal, Selection) (Exported, error)
}

type DeviceQuery struct {
	Device string `json:"device"`
}

// Reading preserves the field names of docs/plan/lab/sensor.json.
// An unavailable sample has no value. A real zero is a valid measurement.
type Reading struct {
	Device         string     `json:"device"`
	Source         string     `json:"source"`
	SampleID       string     `json:"sample_id"`
	ElapsedSeconds int64      `json:"elapsed_s"`
	Value          *float64   `json:"value"`
	Unit           string     `json:"unit"`
	Quality        string     `json:"quality"`
	Revision       uint64     `json:"revision"`
	SampledAt      *time.Time `json:"sampledAt,omitempty"`
}

// VisiblePeer is the filtered mesh.peers view, not a discovery response.
type VisiblePeer struct {
	Node         string       `json:"node"`
	Online       bool         `json:"online"`
	Route        string       `json:"route"`
	Capabilities []Capability `json:"capabilities,omitempty"`
}
