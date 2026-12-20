package contracts

import "context"

// MemoryRetriever ranks only this request's authorized metadata locally.
// Return distinct allowed revisions by score descending, then UpdatedUnixNano
// descending and Revision ascending. Return at most Limit relevant results.
// Nonpositive Limit, no candidates and no matches are successful empty results.
// On cancellation return ctx.Err() and no partial results. Do not retain or
// upload the query or resolve revisions. Only the host may load a body.
type MemoryRetriever interface {
	Rank(context.Context, MemoryQuery) ([]string, error)
}
type MemoryQuery struct {
	Scope string
	Text  string
	// Host filters principal, audience, scope, project, purpose, expiry,
	// supersession and revocation BEFORE ranking and again before loading.
	// Errors may fall back within that same scope. A successful miss is final.
	Allowed []MemoryCandidate
	Limit   int
}
type MemoryCandidate struct {
	Revision, Title string
	Tags            []string
	UpdatedUnixNano int64
}
