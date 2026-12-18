package contracts

import "context"

// MemoryRetriever is a local optional ranking port. Only the host may resolve
// the opaque revisions. An empty successful result is an authoritative miss.
// Never index other scopes, upload the query or dereference an arbitrary hash.
type MemoryRetriever interface {
	Rank(context.Context, MemoryQuery) ([]string, error)
}
type MemoryQuery struct {
	Scope   string
	Text    string
	Allowed []MemoryCandidate
	Limit   int
}
type MemoryCandidate struct {
	Revision, Title string
	Tags            []string
	UpdatedUnixNano int64
}
