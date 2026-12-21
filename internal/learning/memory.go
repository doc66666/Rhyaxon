package learning

import (
	"context"
	"sort"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

// MemoryRanker is the local reference implementation of
// contracts.MemoryRetriever (#9, P1). It is stateless: it only ranks the
// authorized metadata in MemoryQuery.Allowed and never reads, stores, uploads
// or resolves memory bodies or revisions. The host filters principal,
// audience, scope, project, purpose, expiry, supersession and revocation
// before calling Rank and rechecks them before loading a body.
type MemoryRanker struct{}

var _ contracts.MemoryRetriever = (*MemoryRanker)(nil)

// NewMemoryRanker returns the default local ranker using alias vocabulary v1.
func NewMemoryRanker() *MemoryRanker { return &MemoryRanker{} }

// Rank implements contracts.MemoryRetriever.
//
// Order: relevance score descending, then UpdatedUnixNano descending, then
// Revision ascending. Only allowed, distinct, non-empty revisions with a
// positive match are returned, at most Limit of them. A non-positive Limit,
// no candidates and no matches are successful empty results. Cancellation or
// an expired deadline returns ctx.Err() with no partial results.
//
// Relevance reuses the local term-frequency baseline from learning.Search:
// ASCII alphanumeric tokens (numbers and units kept, lowercased) plus CJK
// character bigrams, with the versioned base alias table applied to both the
// query text and each candidate's Title/Tags. Bodies are never loaded; the
// only ranking text is the host-redacted Title and Tags.
//
// If the same Revision appears more than once in Allowed, the entry with the
// highest score wins; a higher UpdatedUnixNano breaks that tie, then the first
// occurrence is kept. Scope is opaque to the ranker (the host already filtered
// by it). A missing ranker or host-side fallback policy is out of scope here:
// this type never widens Allowed and never returns ids outside it.
func (r *MemoryRanker) Rank(ctx context.Context, q contracts.MemoryQuery) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if q.Limit <= 0 || len(q.Allowed) == 0 {
		return []string{}, nil
	}
	query := tokenize(expandMemoryAliases(q.Text))
	if len(query) == 0 {
		return []string{}, nil
	}

	type hit struct {
		revision string
		score    int
		updated  int64
	}
	// Deduplicate by opaque revision while keeping the most relevant metadata
	// for each revision. Allowed is normally unique (the host builds it from a
	// grant map); this only makes duplicate input deterministic and lossless.
	best := make(map[string]hit, len(q.Allowed))
	for i, cand := range q.Allowed {
		if i%64 == 63 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if cand.Revision == "" {
			continue
		}
		doc := cand.Title + "\n" + strings.Join(cand.Tags, " ")
		doc = expandMemoryAliases(doc)
		score := matchScore(query, tokenize(doc))
		if score <= 0 {
			continue
		}
		cur, exists := best[cand.Revision]
		if !exists || score > cur.score || (score == cur.score && cand.UpdatedUnixNano > cur.updated) {
			best[cand.Revision] = hit{revision: cand.Revision, score: score, updated: cand.UpdatedUnixNano}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	hits := make([]hit, 0, len(best))
	for _, h := range best {
		hits = append(hits, h)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		if hits[i].updated != hits[j].updated {
			return hits[i].updated > hits[j].updated
		}
		return hits[i].revision < hits[j].revision
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(hits) > q.Limit {
		hits = hits[:q.Limit]
	}
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.revision
	}
	return out, nil
}
