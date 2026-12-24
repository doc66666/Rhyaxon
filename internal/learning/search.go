package learning

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

type scored struct {
	rev   *Revision
	sec   Section
	score int
}

// Search implements the local term-frequency baseline.
//
// Version and visibility filtering happens before ranking: a normal query
// searches only the explicitly selected current revision; a comparison query
// (Compare non-empty) searches the current revision plus the requested
// historical revisions, skipping any that are missing or revoked. Results are
// ordered by score (descending) then source location; ties never depend on map
// iteration order. No lexical evidence yields a successful empty result.
func (s *Store) Search(ctx context.Context, p contracts.Principal, q contracts.SearchQuery) ([]contracts.Citation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.authorize(p); err != nil {
		return nil, err
	}
	if q.Collection == "" || q.Collection != s.cfg.ID {
		return nil, contracts.ErrInvalid
	}
	if strings.TrimSpace(q.Text) == "" || strings.TrimSpace(q.Current) == "" {
		return nil, contracts.ErrInvalid
	}
	query := tokenize(q.Text)
	if len(query) == 0 {
		return []contracts.Citation{}, nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	cur, ok := s.revs[q.Current]
	if !ok || cur.Kind != KindGuide {
		return nil, contracts.ErrNotFound
	}

	allowed := []*Revision{cur}
	if len(q.Compare) > 0 {
		seen := map[string]bool{cur.ID: true}
		for _, id := range q.Compare {
			if seen[id] {
				continue
			}
			rev, ok := s.revs[id]
			if !ok || rev.Kind != KindGuide {
				continue
			}
			seen[id] = true
			allowed = append(allowed, rev)
		}
	}

	out := make([]contracts.Citation, 0, maxResults)

	if len(q.Compare) == 0 {
		var hits []scored
		for _, rev := range allowed {
			for _, sec := range rev.Sections {
				if sc := matchScore(query, sectionTokens(sec)); sc > 0 {
					hits = append(hits, scored{rev: rev, sec: sec, score: sc})
				}
			}
		}
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].score != hits[j].score {
				return hits[i].score > hits[j].score
			}
			return hits[i].sec.Order < hits[j].sec.Order
		})
		for _, hit := range hits {
			if len(out) == maxResults {
				break
			}
			cite := citationFor(hit.rev, hit.sec, query)
			if q.Passage {
				cite.Excerpt = matchedPassage(hit.sec.Text, cite.Excerpt)
			}
			out = append(out, cite)
		}
		return out, nil
	}

	// Comparison: the best section of each allowed version (score descending,
	// source location ascending). A version without lexical evidence is skipped
	// rather than inventing a citation.
	for _, rev := range allowed {
		best := scored{rev: rev, score: -1}
		for _, sec := range rev.Sections {
			sc := matchScore(query, sectionTokens(sec))
			if sc > best.score {
				best = scored{rev: rev, sec: sec, score: sc}
			}
		}
		if best.score <= 0 {
			continue
		}
		out = append(out, citationFor(rev, best.sec, query))
		if len(out) == maxResults {
			break
		}
	}
	return out, nil
}

// ResolveCitation rechecks access and the content digest before returning the
// source section. A malformed citation or one whose excerpt is not in the
// stored section is ErrInvalid; a digest mismatch is ErrConflict; a removed
// revision or section is ErrNotFound. Archived revisions remain resolvable and
// are marked Current=false so callers can label the old version.
func (s *Store) ResolveCitation(ctx context.Context, p contracts.Principal, c contracts.Citation) (ResolvedCitation, error) {
	if err := ctx.Err(); err != nil {
		return ResolvedCitation{}, err
	}
	if err := s.authorize(p); err != nil {
		return ResolvedCitation{}, err
	}
	revID, loc, ok := strings.Cut(c.Source, "/")
	if !ok || revID == "" || loc == "" {
		return ResolvedCitation{}, contracts.ErrInvalid
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	rev, found := s.revs[revID]
	if !found || rev.Kind != KindGuide {
		return ResolvedCitation{}, contracts.ErrNotFound
	}
	if c.SHA256 != rev.SHA256 {
		return ResolvedCitation{}, contracts.ErrConflict
	}
	sec, found := sectionAt(rev.Sections, loc)
	if !found {
		return ResolvedCitation{}, contracts.ErrNotFound
	}
	if c.Excerpt == "" || !(strings.Contains(sec.Text, c.Excerpt) || (sec.Heading != "" && strings.Contains(sec.Heading, c.Excerpt))) {
		return ResolvedCitation{}, contracts.ErrInvalid
	}
	return ResolvedCitation{
		Source:   c.Source,
		Revision: rev.ID,
		Document: rev.DocID,
		Location: sec.Location,
		Heading:  sec.Heading,
		Text:     sec.Text,
		Excerpt:  c.Excerpt,
		SHA256:   rev.SHA256,
		State:    rev.State,
		Current:  s.current[rev.DocID] == rev.ID,
	}, nil
}

func sectionAt(sections []Section, location string) (Section, bool) {
	for _, sec := range sections {
		if sec.Location == location {
			return sec, true
		}
	}
	return Section{}, false
}

// A short clause may put the condition and the numerical consequence in
// separate sentences. Preserve the exact matching line, never the next
// line or an unrelated section. Ambiguous and long matches stay narrow.
func matchedPassage(text, excerpt string) string {
	if excerpt == "" || strings.Contains(excerpt, "\n") || strings.Count(text, excerpt) != 1 {
		return excerpt
	}
	for line := range strings.SplitSeq(text, "\n") {
		if strings.Contains(line, excerpt) && len([]rune(line)) <= maxExcerptRunes {
			return strings.TrimSpace(line)
		}
	}
	return excerpt
}

// citationFor anchors a citation at the best-scoring sentence of
// the section, including a neighbour if it adds a requested fact. With no sentence-level match the longest sentence is shown (the
// earliest on ties) so comparison queries can still display the rule text that
// matched at section/heading level. Excerpts are substrings of the source and
// are capped for projection length.
func citationFor(rev *Revision, sec Section, query map[string]int) contracts.Citation {
	return contracts.Citation{
		Source:  rev.ID + "/" + sec.Location,
		SHA256:  rev.SHA256,
		Excerpt: excerptFor(sec, query),
	}
}

func excerptFor(sec Section, query map[string]int) string {
	sentences := splitSentences(sec.Text)
	if len(sentences) == 0 {
		return windowExcerpt(sec.Heading, query, maxExcerptRunes)
	}
	best := 0
	bestScore := -1
	bestLen := -1
	for i, s := range sentences {
		sc := matchScore(query, tokenize(s))
		n := len([]rune(s))
		if sc > bestScore || (sc == bestScore && n > bestLen) {
			best, bestScore, bestLen = i, sc, n
		}
	}
	// If only the heading matched, cite the heading itself as the excerpt so
	// the returned evidence still contains the matched terms and resolves.
	if bestScore == 0 && sec.Heading != "" && matchScore(query, tokenize(sec.Heading)) > 0 {
		return windowExcerpt(sec.Heading, query, maxExcerptRunes)
	}
	// A question may ask for two facts in consecutive sentences. Include
	// one neighbour only if it contributes a missing search term and the
	// exact contiguous quotation still fits the existing excerpt limit.
	base := tokenize(sentences[best])
	for _, i := range []int{best + 1, best - 1} {
		if i < 0 || i >= len(sentences) {
			continue
		}
		adds := false
		for term := range tokenize(sentences[i]) {
			if query[term] > 0 && base[term] == 0 {
				adds = true
				break
			}
		}
		if !adds {
			continue
		}
		left, right := sentences[min(best, i)], sentences[max(best, i)]
		start := strings.Index(sec.Text, left)
		if start < 0 {
			continue
		}
		next := strings.TrimLeftFunc(sec.Text[start+len(left):], unicode.IsSpace)
		if strings.HasPrefix(next, right) {
			raw := sec.Text[start : len(sec.Text)-len(next)+len(right)]
			if len([]rune(raw)) <= maxExcerptRunes {
				return raw
			}
		}
	}
	return windowExcerpt(sentences[best], query, maxExcerptRunes)
}

// windowExcerpt returns at most limit runes of sentence. Long sentences are cut
// around a matching query term so the excerpt contains the evidence that
// matched; the result is always a substring of sentence. Matching is performed
// on a per-rune lowercased copy, so ASCII terms such as "gpu" still find "GPU"
// while the returned window keeps the original casing and text.
func windowExcerpt(sentence string, query map[string]int, limit int) string {
	runes := []rune(sentence)
	if len(runes) <= limit {
		return sentence
	}
	lowerRunes := make([]rune, len(runes))
	for i, r := range runes {
		lowerRunes[i] = unicode.ToLower(r)
	}
	starts := make(map[int]bool)
	for term := range query {
		needle := []rune(term)
		if len(needle) == 0 {
			continue
		}
		for from := 0; from+len(needle) <= len(lowerRunes); from++ {
			if !runePrefixEqual(lowerRunes[from:from+len(needle)], needle) {
				continue
			}
			start := from - (limit-len(needle))/2
			if start < 0 {
				start = 0
			}
			if start+limit > len(runes) {
				start = len(runes) - limit
			}
			starts[start] = true
			from += len(needle) - 1
		}
	}
	if len(starts) == 0 {
		return string(runes[:limit])
	}
	order := make([]int, 0, len(starts))
	for start := range starts {
		order = append(order, start)
	}
	sort.Ints(order)
	bestStart := order[0]
	bestScore := -1
	for _, start := range order {
		candidate := string(runes[start : start+limit])
		if sc := matchScore(query, tokenize(candidate)); sc > bestScore {
			bestStart, bestScore = start, sc
		}
	}
	return string(runes[bestStart : bestStart+limit])
}

func runePrefixEqual(hay, needle []rune) bool {
	for i := range needle {
		if hay[i] != needle[i] {
			return false
		}
	}
	return true
}
