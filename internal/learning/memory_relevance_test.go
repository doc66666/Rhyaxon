package learning_test

import (
	"encoding/json"
	"os"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	l "github.com/doc66666/Rhyaxon/internal/learning"
)

// TestMemoryLexicalRelevance mirrors the 8 metadata rows and 12 questions used
// by P4's GPU relevance comparison, but exercises only the local lexical
// MemoryRanker (no CUDA, no network). It records the effect of base vocabulary
// v2 and keeps the known paraphrase miss explicit instead of hiding it.
func TestMemoryLexicalRelevance(t *testing.T) {
	raw, err := os.ReadFile("testdata/memory_relevance.json")
	if err != nil {
		t.Fatalf("read relevance samples: %v", err)
	}
	var set struct {
		Version      int                  `json:"version"`
		AliasVersion int                  `json:"aliasVersion"`
		Candidates   []relevanceCandidate `json:"candidates"`
		Cases        []relevanceCase      `json:"cases"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatalf("parse relevance samples: %v", err)
	}
	if set.Version != 1 || set.AliasVersion != l.MemoryAliasVersion {
		t.Fatalf("sample version=%d aliasVersion=%d, ranker aliasVersion=%d", set.Version, set.AliasVersion, l.MemoryAliasVersion)
	}
	if len(set.Candidates) != 8 || len(set.Cases) != 12 {
		t.Fatalf("sample shape candidates=%d cases=%d, want 8/12", len(set.Candidates), len(set.Cases))
	}
	items := make([]c.MemoryCandidate, 0, len(set.Candidates))
	for _, cand := range set.Candidates {
		items = append(items, c.MemoryCandidate{Revision: cand.Revision, Title: cand.Title, Tags: cand.Tags})
	}
	ranker := l.NewMemoryRanker()
	type tally struct{ total, correct int }
	counts := map[string]tally{}
	for _, tc := range set.Cases {
		ids, err := ranker.Rank(t.Context(), c.MemoryQuery{Scope: "lab", Text: tc.Text, Allowed: items, Limit: 1})
		if err != nil {
			t.Fatalf("%s: %v", tc.Text, err)
		}
		got := ""
		if len(ids) > 0 {
			got = ids[0]
		}
		if got != tc.Expect {
			t.Errorf("%s %q: got %q, want %q (ground truth %q)", tc.Group, tc.Text, got, tc.Expect, tc.Want)
		}
		cur := counts[tc.Group]
		cur.total++
		if got == tc.Want {
			cur.correct++
		}
		counts[tc.Group] = cur
	}
	for _, want := range []struct {
		group       string
		total, good int
	}{
		{"literal", 4, 4},
		{"paraphrase", 6, 5},
		{"unrelated", 2, 2},
	} {
		if got := counts[want.group]; got.total != want.total || got.correct != want.good {
			t.Errorf("%s: correct=%d/%d, want %d/%d", want.group, got.correct, got.total, want.good, want.total)
		}
	}
}

type relevanceCandidate struct {
	Revision string   `json:"revision"`
	Title    string   `json:"title"`
	Tags     []string `json:"tags"`
}

type relevanceCase struct {
	Group  string `json:"group"`
	Text   string `json:"text"`
	Want   string `json:"want"`
	Expect string `json:"expect"`
}
