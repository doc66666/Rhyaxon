package learning

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"
	"unicode"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

var reviewAlphabet = []rune("温度记录校准探头说明告警规则设备步骤其他苹果香蕉橘子")

func randomText(r *rand.Rand, max int) string {
	var b strings.Builder
	n := r.Intn(max)
	for i := 0; i < n; i++ {
		switch r.Intn(10) {
		case 0:
			b.WriteString("GPU")
		case 1:
			b.WriteString("30.0 °C")
		case 2:
			b.WriteString("，")
		case 3:
			b.WriteString("。")
		case 4:
			b.WriteString(" ")
		case 5:
			b.WriteString("abc")
		default:
			b.WriteRune(reviewAlphabet[r.Intn(len(reviewAlphabet))])
		}
	}
	return b.String()
}

// windowExcerpt invariants: substring of the sentence, within limit, and when
// a query term shorter than the limit occurs, at least one matched term stays
// in the returned window (case-insensitively).
func TestPropertyWindowExcerpt(t *testing.T) {
	r := rand.New(rand.NewSource(20261220))
	for i := 0; i < 800; i++ {
		sentence := randomText(r, 500)
		query := tokenize(randomText(r, 40))
		got := windowExcerpt(sentence, query, maxExcerptRunes)
		if !strings.Contains(sentence, got) {
			t.Fatalf("iteration %d: excerpt is not a substring: %q not in %q", i, got, sentence)
		}
		if n := len([]rune(got)); n > maxExcerptRunes {
			t.Fatalf("iteration %d: excerpt length %d exceeds %d", i, n, maxExcerptRunes)
		}
		lowerSentence := []rune(strings.ToLower(sentence))
		lowerGot := []rune(strings.ToLower(got))
		hasMatchInSentence := false
		for term := range query {
			needle := []rune(term)
			if len(needle) == 0 || len(needle) > maxExcerptRunes {
				continue
			}
			if containsRunes(lowerSentence, needle) {
				hasMatchInSentence = true
				break
			}
		}
		if !hasMatchInSentence {
			continue
		}
		found := false
		for term := range query {
			needle := []rune(term)
			if len(needle) == 0 || len(needle) > maxExcerptRunes {
				continue
			}
			if containsRunes(lowerGot, needle) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("iteration %d: a query term occurs in %q but no term stays in excerpt %q", i, sentence, got)
		}
	}
}

func containsRunes(hay, needle []rune) bool {
	for i := 0; i+len(needle) <= len(hay); i++ {
		if runePrefixEqual(hay[i:i+len(needle)], needle) {
			return true
		}
	}
	return false
}

// parseGuide invariants: unique slash-free locators, non-empty body text,
// sequential order, and every section text appears in the normalized source.
func TestPropertyParseGuide(t *testing.T) {
	r := rand.New(rand.NewSource(20261221))
	for i := 0; i < 400; i++ {
		var b strings.Builder
		for j := 0; j < r.Intn(6); j++ {
			switch r.Intn(4) {
			case 0:
				b.WriteString("## 2.1 设备\n")
			case 1:
				b.WriteString("## 2.1 步骤\n")
			case 2:
				b.WriteString("## 1.2 其他\n")
			default:
				b.WriteString("## 附录\n")
			}
			if r.Intn(3) != 0 {
				b.WriteString(randomText(r, 80))
				b.WriteString("。\n")
			}
		}
		if r.Intn(2) == 0 {
			b.WriteString("无标题内容。\n")
		}
		content := b.String()
		sections := parseGuide([]byte(content))
		normalized := strings.ReplaceAll(content, "\r\n", "\n")
		seen := map[string]bool{}
		for idx, sec := range sections {
			if sec.Location == "" || strings.Contains(sec.Location, "/") {
				t.Fatalf("iteration %d: bad locator %q", i, sec.Location)
			}
			if seen[sec.Location] {
				t.Fatalf("iteration %d: duplicate locator %q", i, sec.Location)
			}
			seen[sec.Location] = true
			if sec.Text == "" {
				t.Fatalf("iteration %d: empty section text for %q", i, sec.Location)
			}
			if sec.Order != idx {
				t.Fatalf("iteration %d: order %d for section %d", i, sec.Order, idx)
			}
			if !strings.Contains(normalized, sec.Text) {
				t.Fatalf("iteration %d: section text is not a substring of the source: %q", i, sec.Text)
			}
		}
	}
}

// splitSentences invariants: non-empty substrings of the normalized text.
func TestPropertySplitSentences(t *testing.T) {
	r := rand.New(rand.NewSource(20261222))
	for i := 0; i < 400; i++ {
		text := randomText(r, 300)
		normalized := strings.ReplaceAll(text, "\r\n", "\n")
		for _, s := range splitSentences(text) {
			if s == "" {
				t.Fatalf("iteration %d: empty sentence", i)
			}
			if !strings.Contains(normalized, s) {
				t.Fatalf("iteration %d: sentence %q is not a substring", i, s)
			}
		}
	}
}

// tokenize keeps standalone percent/degree signs alongside "°C" unit tokens.
func TestRound3TokenizePercentAndDegree(t *testing.T) {
	counts := tokenize("湿度 85% 与 30 ° 和 30.0°C")
	for _, term := range []string{"85", "%", "°", "30.0", "°c"} {
		if counts[term] == 0 {
			t.Fatalf("tokenizer dropped %q: %v", term, counts)
		}
	}
	if got := tokenize("   "); len(got) != 0 {
		t.Fatalf("whitespace tokens = %v", got)
	}
	if got := tokenize("ABC"); got["abc"] != 1 {
		t.Fatalf("lowercase token = %v", got)
	}
}

// tokenize must never return empty keys and must keep Han bigrams / ASCII runs.
func TestPropertyTokenize(t *testing.T) {
	r := rand.New(rand.NewSource(20261223))
	for i := 0; i < 300; i++ {
		text := randomText(r, 120)
		for term := range tokenize(text) {
			if term == "" {
				t.Fatalf("iteration %d: empty token", i)
			}
			for _, run := range term {
				if unicode.IsSpace(run) {
					t.Fatalf("iteration %d: whitespace in token %q", i, term)
				}
			}
		}
	}
}

// TestPropertyMemoryRank checks ordering, duplicate-revision merging, limit and
// Allowed-membership invariants of the local memory ranker over random inputs.
func TestPropertyMemoryRank(t *testing.T) {
	r := rand.New(rand.NewSource(20261224))
	ranker := NewMemoryRanker()
	type expected struct {
		rev     string
		score   int
		updated int64
	}
	for iter := 0; iter < 300; iter++ {
		n := 1 + r.Intn(40)
		allowed := make([]c.MemoryCandidate, 0, n)
		for i := 0; i < n; i++ {
			rev := fmt.Sprintf("rev-%02d", r.Intn(12)) // deliberate duplicates
			if r.Intn(10) == 0 {
				rev = ""
			}
			allowed = append(allowed, c.MemoryCandidate{
				Revision:        rev,
				Title:           randomText(r, 10),
				Tags:            []string{randomText(r, 4), randomText(r, 5)},
				UpdatedUnixNano: int64(r.Intn(6)),
			})
		}
		text := randomText(r, 8)
		limit := r.Intn(6)
		got, err := ranker.Rank(context.Background(), c.MemoryQuery{Scope: "project/p", Text: text, Allowed: allowed, Limit: limit})
		if err != nil {
			t.Fatalf("iteration %d: Rank: %v", iter, err)
		}
		if len(got) > limit {
			t.Fatalf("iteration %d: len=%d > limit=%d", iter, len(got), limit)
		}

		// Independent recomputation using the same scoring primitives.
		query := tokenize(expandMemoryAliases(text))
		best := map[string]expected{}
		if limit > 0 && len(query) > 0 {
			for _, cand := range allowed {
				if cand.Revision == "" {
					continue
				}
				doc := cand.Title + "\n" + strings.Join(cand.Tags, " ")
				score := matchScore(query, tokenize(expandMemoryAliases(doc)))
				if score <= 0 {
					continue
				}
				cur, ok := best[cand.Revision]
				if !ok || score > cur.score || (score == cur.score && cand.UpdatedUnixNano > cur.updated) {
					best[cand.Revision] = expected{cand.Revision, score, cand.UpdatedUnixNano}
				}
			}
		}
		exps := make([]expected, 0, len(best))
		for _, e := range best {
			exps = append(exps, e)
		}
		sort.SliceStable(exps, func(i, j int) bool {
			if exps[i].score != exps[j].score {
				return exps[i].score > exps[j].score
			}
			if exps[i].updated != exps[j].updated {
				return exps[i].updated > exps[j].updated
			}
			return exps[i].rev < exps[j].rev
		})
		if len(exps) > limit {
			exps = exps[:limit]
		}
		want := make([]string, len(exps))
		for i, e := range exps {
			want[i] = e.rev
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("iteration %d: got %v, want %v (text=%q limit=%d allowed=%+v)", iter, got, want, text, limit, allowed)
		}
	}
}
