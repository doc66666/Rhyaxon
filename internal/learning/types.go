package learning

// Kind classifies a revision. Guides are searchable and citable; data tables
// are used for row-level verification and selection export.
type Kind string

const (
	KindGuide Kind = "guide"
	KindData  Kind = "data"
)

// State is the version state selected by the user. The active version is
// always chosen explicitly and never inferred from file modification time.
type State string

const (
	StateCurrent  State = "current"
	StateArchived State = "archived"
)

const (
	// CapabilityName is the single capability this module publishes.
	CapabilityName = "learning.search"
	// ProviderName identifies the provider in capability records.
	ProviderName = "learning"
	// Audience is the only view that may read, cite or export the collection.
	Audience = "owner"
	// VisibilityOwner records that the collection is visible to its owner.
	VisibilityOwner = "owner"
)

const (
	maxResults      = 3
	maxExcerptRunes = 240
)

// Config identifies one local collection and its owner. An empty ID or Owner
// disables every operation with contracts.ErrDisabled.
type Config struct {
	ID    string
	Owner string
}

// Section is one heading-delimited part of a guide. Location is the short
// locator shown to users ("2.1"); citations expose version/location, never a
// file path.
type Section struct {
	Location string
	Heading  string
	Text     string
	Order    int
}

// Row is one CSV record. ID is the first column value (or a synthetic row-N
// when that value is empty); Values keeps the original strings so numbers such
// as "30.0" are never re-formatted.
type Row struct {
	ID     string
	Values []string
}

// Table is an immutable parsed CSV revision.
type Table struct {
	Columns  []string
	Rows     []Row
	IDColumn string

	idIndex  map[string]int
	colIndex map[string]int
}

// Revision is one immutable content snapshot. SHA256 covers the complete file
// bytes. Source holds only the base name for local provenance; full paths are
// never recorded or returned.
type Revision struct {
	ID                      string
	DocID                   string
	Kind                    Kind
	State                   State
	SHA256                  string
	Bytes                   int64
	Source                  string
	Visibility              string
	Sections                []Section
	Table                   *Table
	LocalOnly               map[string]bool
	SamplingIntervalSeconds int
}

// IndexSpec describes one import or replacement. Callers pass MakeCurrent to
// make the revision the active version; the previous active revision is kept
// as archived. Reusing a revision ID is rejected as ErrConflict.
type IndexSpec struct {
	DocID                   string
	Revision                string
	Kind                    Kind
	Path                    string
	Content                 []byte
	MakeCurrent             bool
	LocalOnlyColumns        []string
	SamplingIntervalSeconds int
}

// RevisionInfo is the owner-visible manifest entry. It contains no full path.
type RevisionInfo struct {
	ID                      string   `json:"id"`
	DocID                   string   `json:"docId"`
	Kind                    Kind     `json:"kind"`
	State                   State    `json:"state"`
	Visibility              string   `json:"visibility"`
	Source                  string   `json:"source"`
	SHA256                  string   `json:"sha256"`
	Bytes                   int64    `json:"bytes"`
	Sections                []string `json:"sections,omitempty"`
	Columns                 []string `json:"columns,omitempty"`
	Rows                    int      `json:"rows,omitempty"`
	LocalOnlyColumns        []string `json:"localOnlyColumns,omitempty"`
	SamplingIntervalSeconds int      `json:"samplingIntervalSeconds,omitempty"`
}

// Manifest is the deterministic index listing for one collection.
type Manifest struct {
	Collection string            `json:"collection"`
	Owner      string            `json:"owner"`
	Current    map[string]string `json:"current"`
	Revisions  []RevisionInfo    `json:"revisions"`
}

// ResolvedCitation is a citation whose access, digest and excerpt were
// rechecked against the stored immutable revision.
type ResolvedCitation struct {
	Source   string
	Revision string
	Document string
	Location string
	Heading  string
	Text     string
	Excerpt  string
	SHA256   string
	State    State
	Current  bool
}
