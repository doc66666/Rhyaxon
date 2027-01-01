package learning

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type sameTaskRetrievalFixture struct {
	Version       int    `json:"version"`
	Task          string `json:"task"`
	Collection    string `json:"collection"`
	Current       string `json:"current"`
	Archived      string `json:"archived"`
	OtherRev      string `json:"otherRevision"`
	OtherText     string `json:"otherText"`
	Authorization struct {
		StrangerError string `json:"strangerError"`
		BOnlyRevision string `json:"bOnlyRevision"`
		AG2Query      struct {
			Text    string   `json:"text"`
			Sources []string `json:"sources"`
		} `json:"aG2Query"`
		BG2OnlyQueries []struct {
			Text string `json:"text"`
			Hits int    `json:"hits"`
		} `json:"bG2OnlyQueries"`
		BG1Query struct {
			Text    string   `json:"text"`
			Sources []string `json:"sources"`
		} `json:"bG1Query"`
		BCompareG2Error string `json:"bCompareG2Error"`
	} `json:"authorization"`
	Semantic struct {
		LiteralCurrentOnly struct {
			Text    string   `json:"text"`
			Sources []string `json:"sources"`
		} `json:"literalCurrentOnly"`
		LiteralCompare struct {
			Text    string   `json:"text"`
			Compare []string `json:"compare"`
			Sources []string `json:"sources"`
		} `json:"literalCompare"`
		Aliases []struct {
			Text     string `json:"text"`
			Source   string `json:"source"`
			Contains string `json:"contains"`
		} `json:"aliases"`
		ComparisonQuestion struct {
			Text     string   `json:"text"`
			Sources  []string `json:"sources"`
			Excerpts []string `json:"excerpts"`
		} `json:"comparisonQuestion"`
		ZeroHit struct {
			Text string `json:"text"`
			Hits int    `json:"hits"`
		} `json:"zeroHit"`
		Passage struct {
			Text     string `json:"text"`
			Source   string `json:"source"`
			Contains string `json:"contains"`
		} `json:"passage"`
	} `json:"semantic"`
	TaskScope struct {
		CurrentOnlySources []string `json:"currentOnlySources"`
		CompareSources     []string `json:"compareSources"`
		Excluded           []string `json:"excluded"`
	} `json:"taskScope"`
	Correction struct {
		Before           float64  `json:"before"`
		After            float64  `json:"after"`
		Revision         int      `json:"revision"`
		PreviousRevision int      `json:"previousRevision"`
		Sources          []string `json:"sources"`
		BSources         []string `json:"bSources"`
	} `json:"correction"`
}

func sourceList(cits []c.Citation) []string {
	out := make([]string, 0, len(cits))
	for _, cit := range cits {
		out = append(out, cit.Source)
	}
	return out
}

func requireSources(t *testing.T, label string, cits []c.Citation, want []string) {
	t.Helper()
	got := sourceList(cits)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("%s sources = %v, want %v", label, got, want)
	}
}

// TestSameTaskGuideRetrieval is the P1-owned offline evidence for the remaining
// #18 item: retrieve the current task's authorized guide and keep authorization
// filtering separate from semantic matching. It models the same active task
// (T07) on the owner A (G2 current + G1 archived) and reviewer B (G1 only), and
// adds an unrelated task's guide to prove that the allowed set is task-bound.
// It does not claim host transport, `requires.material`, pairing, or cross-host
// same-task retrieval; those stay with P4/P2 and are recorded in
// docs/plan/learning-crossend.md.
func TestSameTaskGuideRetrieval(t *testing.T) {
	raw, err := os.ReadFile("testdata/same_task_retrieval.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx sameTaskRetrievalFixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	if fx.Version != 1 || fx.Task != "T07" || fx.Collection != "lab-07" || fx.Current != "G2" || fx.Archived != "G1" {
		t.Fatalf("fixture header = %+v", fx)
	}
	ctx := t.Context()

	// A owns the task's current guide G2 and archived G1. A separate revision
	// X1 for another task also mentions 告警; it must never enter T07 retrieval.
	aStore, lab := fixtureStore(t)
	if _, err := aStore.Index(ctx, lab.Owner, IndexSpec{
		DocID: "other-task", Revision: fx.OtherRev, Kind: KindGuide, Content: []byte(fx.OtherText),
	}); err != nil {
		t.Fatalf("index other task: %v", err)
	}

	// B only has the archived G1 of the same task (same TaskID, different
	// subject/device); it cannot read or resolve A's G2.
	bStore := NewStore(Config{ID: "lab-07", Owner: "B"})
	bOwner := c.Principal{Subject: "B", Node: "B/reviewer", TaskID: fx.Task, Audience: Audience}
	g1, err := os.ReadFile(filepath.Join(lab.Dir, "guide-v1.md"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bStore.Index(ctx, bOwner, IndexSpec{
		DocID: "guide", Revision: fx.Archived, Kind: KindGuide, Content: g1, MakeCurrent: true,
	}); err != nil {
		t.Fatalf("B index G1: %v", err)
	}

	t.Run("authorization-filter", func(t *testing.T) {
		// An unauthorized principal is rejected before it can retrieve anything.
		stranger := lab.Owner
		stranger.Subject = "stranger"
		if _, err := aStore.Search(ctx, stranger, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Current, Text: fx.Authorization.AG2Query.Text,
		}); !errors.Is(err, c.ErrDenied) {
			t.Fatalf("stranger search err = %v, want ErrDenied", err)
		}

		// A is authorized for G2 and can resolve its citation.
		aHits, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Current, Text: fx.Authorization.AG2Query.Text,
		})
		if err != nil {
			t.Fatalf("A G2 search: %v", err)
		}
		requireSources(t, "A authorized G2", aHits, fx.Authorization.AG2Query.Sources)
		if _, err := aStore.ResolveCitation(ctx, lab.Owner, aHits[0]); err != nil {
			t.Fatalf("A resolve G2: %v", err)
		}

		// B is limited to G1. Queries whose evidence exists only in G2 yield
		// zero hits rather than falling back to G2 or to the archived text.
		for _, q := range fx.Authorization.BG2OnlyQueries {
			hits, err := bStore.Search(ctx, bOwner, c.SearchQuery{
				Collection: fx.Collection, Current: fx.Archived, Text: q.Text,
			})
			if err != nil {
				t.Fatalf("B G2-only query %q: %v", q.Text, err)
			}
			if len(hits) != q.Hits {
				t.Fatalf("B G2-only query %q hits = %v, want %d", q.Text, sourceList(hits), q.Hits)
			}
		}

		// B cannot address G2 at all, nor resolve A's G2 citation.
		if _, err := bStore.Search(ctx, bOwner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Current, Text: fx.Authorization.BG1Query.Text,
		}); !errors.Is(err, c.ErrNotFound) {
			t.Fatalf("B G2 search err = %v, want ErrNotFound", err)
		}
		if _, err := bStore.ResolveCitation(ctx, bOwner, aHits[0]); !errors.Is(err, c.ErrNotFound) {
			t.Fatalf("B resolved A's G2 citation: %v", err)
		}

		// B's own authorized guide remains searchable; every hit is G1.
		bHits, err := bStore.Search(ctx, bOwner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Archived, Text: fx.Authorization.BG1Query.Text,
		})
		if err != nil {
			t.Fatalf("B G1 search: %v", err)
		}
		requireSources(t, "B authorized G1", bHits, fx.Authorization.BG1Query.Sources)
		for _, hit := range bHits {
			if !strings.HasPrefix(hit.Source, fx.Archived+"/") || strings.HasPrefix(hit.Source, fx.Current+"/") {
				t.Fatalf("B unauthorized source = %q", hit.Source)
			}
			if _, err := bStore.ResolveCitation(ctx, bOwner, hit); err != nil {
				t.Fatalf("B resolve %s: %v", hit.Source, err)
			}
		}
	})

	t.Run("semantic-matching", func(t *testing.T) {
		// Current-guide-only retrieval (the shape used by same-task material
		// lookups): archived G1 and the unrelated X1 are both excluded.
		literal, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Current, Text: fx.Semantic.LiteralCurrentOnly.Text,
		})
		if err != nil {
			t.Fatalf("literal current: %v", err)
		}
		requireSources(t, "literal current", literal, fx.Semantic.LiteralCurrentOnly.Sources)

		// Explicit comparison is the only path that adds the archived G1.
		compare, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Current, Compare: fx.Semantic.LiteralCompare.Compare, Text: fx.Semantic.LiteralCompare.Text,
		})
		if err != nil {
			t.Fatalf("literal compare: %v", err)
		}
		requireSources(t, "literal compare", compare, fx.Semantic.LiteralCompare.Sources)

		// General synonym wording (告警/报警/警报) matches the same G2 clause;
		// this is semantic normalization, not a different authorization grant.
		for _, a := range fx.Semantic.Aliases {
			hits, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{
				Collection: fx.Collection, Current: fx.Current, Text: a.Text,
			})
			if err != nil {
				t.Fatalf("alias %q: %v", a.Text, err)
			}
			if len(hits) != 1 || hits[0].Source != a.Source || !strings.Contains(hits[0].Excerpt, a.Contains) {
				t.Fatalf("alias %q hits = %+v", a.Text, hits)
			}
			if len([]rune(hits[0].Excerpt)) > maxExcerptRunes {
				t.Fatalf("alias %q excerpt too long: %d", a.Text, len([]rune(hits[0].Excerpt)))
			}
			if _, err := aStore.ResolveCitation(ctx, lab.Owner, hits[0]); err != nil {
				t.Fatalf("alias %q resolve: %v", a.Text, err)
			}
		}

		// The comparison question returns both versions with their distinct
		// rule wording and current/archived labels; G1 is never marked current.
		qHits, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Current, Compare: []string{fx.Archived}, Text: fx.Semantic.ComparisonQuestion.Text,
		})
		if err != nil {
			t.Fatalf("comparison question: %v", err)
		}
		requireSources(t, "comparison question", qHits, fx.Semantic.ComparisonQuestion.Sources)
		for i, hit := range qHits {
			if !strings.Contains(hit.Excerpt, fx.Semantic.ComparisonQuestion.Excerpts[i]) {
				t.Fatalf("comparison excerpt %d = %q, want contains %q", i, hit.Excerpt, fx.Semantic.ComparisonQuestion.Excerpts[i])
			}
			resolved, err := aStore.ResolveCitation(ctx, lab.Owner, hit)
			if err != nil {
				t.Fatalf("comparison resolve %s: %v", hit.Source, err)
			}
			if wantCurrent := hit.Source == fx.Semantic.ComparisonQuestion.Sources[0]; resolved.Current != wantCurrent {
				t.Fatalf("%s Current=%v, want %v", hit.Source, resolved.Current, wantCurrent)
			}
		}

		// No lexical evidence is an empty success; the unrelated task X1 is
		// not searched, so it cannot turn an empty task query into a hit.
		zero, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Current, Text: fx.Semantic.ZeroHit.Text,
		})
		if err != nil {
			t.Fatalf("zero-hit: %v", err)
		}
		if len(zero) != fx.Semantic.ZeroHit.Hits {
			t.Fatalf("zero-hit = %v, want %d", sourceList(zero), fx.Semantic.ZeroHit.Hits)
		}

		// Passage mode returns the exact matching line for the current guide.
		passage, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Current, Text: fx.Semantic.Passage.Text, Passage: true,
		})
		if err != nil || len(passage) != 1 || passage[0].Source != fx.Semantic.Passage.Source || !strings.Contains(passage[0].Excerpt, fx.Semantic.Passage.Contains) || strings.Contains(passage[0].Excerpt, "\n") {
			t.Fatalf("passage = %+v err=%v", passage, err)
		}
	})

	t.Run("task-scope", func(t *testing.T) {
		// X1 is indexed in A's store and mentions the same 告警 term, yet it
		// never appears in T07's current-only or compare retrieval.
		for _, tc := range []struct {
			label   string
			compare []string
			want    []string
		}{
			{"current", nil, fx.TaskScope.CurrentOnlySources},
			{"compare", []string{fx.Archived}, fx.TaskScope.CompareSources},
		} {
			hits, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{
				Collection: fx.Collection, Current: fx.Current, Compare: tc.compare, Text: "告警",
			})
			if err != nil {
				t.Fatalf("%s search: %v", tc.label, err)
			}
			requireSources(t, tc.label, hits, tc.want)
			for _, hit := range hits {
				if strings.HasPrefix(hit.Source, fx.OtherRev+"/") || !strings.Contains(strings.Join(tc.want, ","), hit.Source) {
					t.Fatalf("%s returned out-of-task source %q", tc.label, hit.Source)
				}
			}
		}
	})

	t.Run("correction-keeps-retrieval", func(t *testing.T) {
		// The reading revision and same-task retrieval are linked but separate:
		// accepting S3=29.9 changes the report revision/readings, while the
		// task's authorized guide citations and their access stay unchanged.
		rawCSV, err := os.ReadFile(filepath.Join(lab.Dir, "readings.csv"))
		if err != nil {
			t.Fatal(err)
		}
		table, err := parseTable(rawCSV)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
		exp, err := NewLab07(fx.Task, table, now)
		if err != nil {
			t.Fatal(err)
		}
		conf := Confirmation{TaskID: fx.Task, GuideRevision: fx.Current, SampleID: "S3", ConfirmedUntil: now.Add(5 * time.Minute)}
		rev2, err := exp.Correct(Correction{Reading: Sample07(), Confirmation: conf, Note: "用户确认 S3=29.9 °C"}, now.Add(time.Minute))
		if err != nil {
			t.Fatalf("correct: %v", err)
		}
		want := fx.Correction
		if rev2.Revision != want.Revision || rev2.Supersedes != want.PreviousRevision || len(rev2.Changes) != 1 || len(rev2.Corrections) != 1 {
			t.Fatalf("rev2 = %+v", rev2)
		}
		if rev2.Changes[0].Before.Value == nil || *rev2.Changes[0].Before.Value != want.Before || rev2.Changes[0].After.Value == nil || *rev2.Changes[0].After.Value != want.After {
			t.Fatalf("change = %+v", rev2.Changes[0])
		}
		if exp.Current().Revision != want.Revision || exp.Reports[0].Revision != want.PreviousRevision || exp.Basis(fx.Current).State != BasisCurrent {
			t.Fatalf("report versions/basis = current %d old %d basis %+v", exp.Current().Revision, exp.Reports[0].Revision, exp.Basis(fx.Current))
		}

		// Same-task retrieval after the correction still uses the same two
		// authorized guide revisions; B's G1-only view cannot see G2 or X1.
		aHits, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Current, Compare: []string{fx.Archived}, Text: "告警",
		})
		if err != nil {
			t.Fatalf("A retrieval after correction: %v", err)
		}
		requireSources(t, "A retrieval after correction", aHits, want.Sources)
		bHits, err := bStore.Search(ctx, bOwner, c.SearchQuery{
			Collection: fx.Collection, Current: fx.Archived, Text: "告警",
		})
		if err != nil {
			t.Fatalf("B retrieval after correction: %v", err)
		}
		requireSources(t, "B retrieval after correction", bHits, want.BSources)
		if _, err := bStore.ResolveCitation(ctx, bOwner, aHits[0]); !errors.Is(err, c.ErrNotFound) {
			t.Fatalf("B resolved G2 after correction: %v", err)
		}
	})
}
