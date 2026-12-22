package learning

import (
	"errors"
	"strings"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestLongSynonymExcerpt(t *testing.T) {
	s, lab := fixtureStore(t)
	for _, word := range []string{"告警", "报警", "警报"} {
		t.Run(word, func(t *testing.T) {
			rev := "guide-" + word
			original := strings.Repeat("甲", 400) + word + "阈值为30度。"
			_, err := s.Index(t.Context(), lab.Owner, IndexSpec{DocID: "guide", Revision: rev, Kind: KindGuide, Content: []byte("## 1 规则\n" + original), MakeCurrent: true})
			if err != nil {
				t.Fatal(err)
			}
			hits, err := s.Search(t.Context(), lab.Owner, c.SearchQuery{Collection: "lab-07", Current: rev, Text: "告警"})
			if err != nil || len(hits) != 1 {
				t.Fatalf("hits=%d err=%v", len(hits), err)
			}
			if !strings.Contains(hits[0].Excerpt, word) || !strings.Contains(original, hits[0].Excerpt) {
				t.Errorf("matched one section but its %d-rune excerpt omits original evidence %q", len([]rune(hits[0].Excerpt)), word)
			}
			if _, err := s.ResolveCitation(t.Context(), lab.Owner, hits[0]); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRemovedCSVSelectionCannotChangeSource(t *testing.T) {
	s, lab := fixtureStore(t)
	ctx, p := t.Context(), lab.Owner
	sel := exportSelection()
	sel.Revision = "csv-2"
	spec := IndexSpec{DocID: "readings", Revision: sel.Revision, Kind: KindData, Content: []byte("sample_id,elapsed_s,temp_c\nS2,10,30.0\nS3,20,30.2\n")}
	if _, err := s.Index(ctx, p, spec); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, p, sel.Revision); err != nil {
		t.Fatal(err)
	}
	changed := spec
	changed.Content = []byte("sample_id,elapsed_s,temp_c\nS2,10,12.0\nS3,20,13.0\n")
	other := spec
	other.DocID = "different"
	for _, replacement := range []IndexSpec{changed, other} {
		if _, err := s.Index(ctx, p, replacement); !errors.Is(err, c.ErrConflict) {
			t.Fatalf("reused CSV identity: %v", err)
		}
		if _, err := s.Export(ctx, p, sel); !errors.Is(err, c.ErrNotFound) {
			t.Fatalf("removed selection: %v", err)
		}
	}
	if _, err := s.Index(ctx, p, spec); err != nil {
		t.Fatal(err)
	}
	got, err := s.Export(ctx, p, sel)
	if err != nil || string(got.Content) != string(spec.Content) {
		t.Fatalf("restored bytes %q err=%v", got.Content, err)
	}
	changed.Revision = "csv-3"
	if _, err := s.Index(ctx, p, changed); err != nil {
		t.Fatal(err)
	}
}

func TestEvidenceKeepsRulePrecision(t *testing.T) {
	rule, err := LabRule("G2")
	if err != nil {
		t.Fatal(err)
	}
	rule.Threshold = 30.04
	rule.Consecutive = 1
	for _, tc := range []struct {
		value float64
		state string
	}{{30.02, RowNoTrigger}, {30.04, RowTrigger}} {
		ev, err := Evaluate(rule, []c.Reading{{SampleID: "one", Value: &tc.value, Unit: rule.Unit, Revision: 1}})
		if err != nil {
			t.Fatal(err)
		}
		if row := ev.Rows[0]; row.State != tc.state || !strings.Contains(row.Reason, ">= 30.04") {
			t.Fatalf("%g: %+v", tc.value, row)
		}
	}
}
