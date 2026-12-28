package learning

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// TestRealQuerySamples covers the P4-requested real-query relevance scenarios:
// synonyms, a long sentence whose matched wording sits at the end, an archived
// guide citation, and re-import after removal.
func TestRealQuerySamples(t *testing.T) {
	ctx := t.Context()

	t.Run("synonym", func(t *testing.T) {
		store, lab := fixtureStore(t)
		for _, word := range []string{"报警", "警报", "告警"} {
			hits, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: word})
			if err != nil || len(hits) != 1 || hits[0].Source != "G2/2.1" {
				t.Fatalf("%s: hits=%+v err=%v", word, hits, err)
			}
			if !strings.Contains(hits[0].Excerpt, "告警") || len([]rune(hits[0].Excerpt)) > maxExcerptRunes {
				t.Fatalf("%s: excerpt = %q", word, hits[0].Excerpt)
			}
			if _, err := store.ResolveCitation(ctx, lab.Owner, hits[0]); err != nil {
				t.Fatalf("%s: resolve: %v", word, err)
			}
		}
	})

	t.Run("long-sentence", func(t *testing.T) {
		store, lab := fixtureStore(t)
		original := strings.Repeat("甲", 400) + "报警阈值为30度。"
		if _, err := store.Index(ctx, lab.Owner, IndexSpec{
			DocID: "notes", Revision: "L1", Kind: KindGuide,
			Content: []byte("## 1 规则\n" + original), MakeCurrent: true,
		}); err != nil {
			t.Fatal(err)
		}
		hits, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "L1", Text: "告警"})
		if err != nil || len(hits) != 1 {
			t.Fatalf("hits=%+v err=%v", hits, err)
		}
		if !strings.Contains(hits[0].Excerpt, "报警") || !strings.Contains(original, hits[0].Excerpt) {
			t.Fatalf("long excerpt lost matched synonym: %q", hits[0].Excerpt)
		}
		if len([]rune(hits[0].Excerpt)) > maxExcerptRunes {
			t.Fatalf("excerpt too long: %d", len([]rune(hits[0].Excerpt)))
		}
		if _, err := store.ResolveCitation(ctx, lab.Owner, hits[0]); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("old-version", func(t *testing.T) {
		store, lab := fixtureStore(t)
		hits, err := store.Search(ctx, lab.Owner, c.SearchQuery{
			Collection: "lab-07", Current: "G2", Compare: []string{"G1"},
			Text: "为什么两组报警结论不同？",
		})
		if err != nil || len(hits) != 2 || hits[0].Source != "G2/2.1" || hits[1].Source != "G1/2.1" {
			t.Fatalf("hits=%+v err=%v", hits, err)
		}
		if !strings.Contains(hits[0].Excerpt, "达到或超过 30.0") || !strings.Contains(hits[1].Excerpt, "严格大于 30.0") {
			t.Fatalf("excerpts=%q / %q", hits[0].Excerpt, hits[1].Excerpt)
		}
		for _, cit := range hits {
			res, err := store.ResolveCitation(ctx, lab.Owner, cit)
			if err != nil {
				t.Fatalf("%s: %v", cit.Source, err)
			}
			if cit.Source == "G1/2.1" && res.Current {
				t.Fatal("archived G1 citation marked current")
			}
		}
		// Normal search only returns the current guide; the old wording is available in Compare.
		normal, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "告警"})
		if err != nil || len(normal) != 1 || normal[0].Source != "G2/2.1" {
			t.Fatalf("normal=%+v err=%v", normal, err)
		}
	})

	t.Run("reimport", func(t *testing.T) {
		store, lab := fixtureStore(t)
		sel := exportSelection()
		approved, err := os.ReadFile(filepath.Join(lab.Dir, "approved.csv"))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Remove(ctx, lab.Owner, "r1"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Export(ctx, lab.Owner, sel); !errors.Is(err, c.ErrNotFound) {
			t.Fatalf("removed selection: %v", err)
		}
		// A removed CSV revision may only be restored with the same document and bytes.
		changed := []byte("sample_id,elapsed_s,temp_c,private_note\nS2,10,12.0,LOCAL_ONLY_X\nS3,20,13.0,LOCAL_ONLY_Y\n")
		spec := IndexSpec{
			DocID: "readings", Revision: "r1", Kind: KindData, Content: changed,
			MakeCurrent: true, LocalOnlyColumns: []string{"private_note"}, SamplingIntervalSeconds: 10,
		}
		if _, err := store.Index(ctx, lab.Owner, spec); !errors.Is(err, c.ErrConflict) {
			t.Fatalf("changed CSV identity: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(lab.Dir, "readings.csv"))
		if err != nil {
			t.Fatal(err)
		}
		restore := spec
		restore.Content = raw
		if _, err := store.Index(ctx, lab.Owner, restore); err != nil {
			t.Fatalf("same-bytes restore: %v", err)
		}
		got, err := store.Export(ctx, lab.Owner, sel)
		if err != nil || string(got.Content) != string(approved) {
			t.Fatalf("restored export=%q err=%v", got.Content, err)
		}
		// A new revision with different content is a normal new import; r1 keeps its bytes.
		next := spec
		next.Revision = "r2"
		if _, err := store.Index(ctx, lab.Owner, next); err != nil {
			t.Fatalf("new revision: %v", err)
		}
		got, err = store.Export(ctx, lab.Owner, sel)
		if err != nil || string(got.Content) != string(approved) {
			t.Fatalf("old selection changed after r2: %q err=%v", got.Content, err)
		}

		// Guide citations carry their digest: same-bytes re-import resolves the old
		// citation; changed bytes make the old citation fail instead of reading new text.
		oldHits, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "告警"})
		if err != nil || len(oldHits) == 0 {
			t.Fatalf("before remove: %+v err=%v", oldHits, err)
		}
		oldCit := oldHits[0]
		g2, err := os.ReadFile(filepath.Join(lab.Dir, "guide-v2.md"))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Remove(ctx, lab.Owner, "G2"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "guide", Revision: "G2", Kind: KindGuide, Content: g2, MakeCurrent: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ResolveCitation(ctx, lab.Owner, oldCit); err != nil {
			t.Fatalf("same-bytes guide reimport: %v", err)
		}
		if err := store.Remove(ctx, lab.Owner, "G2"); err != nil {
			t.Fatal(err)
		}
		changedGuide := []byte(string(g2) + "\n补充规则。\n")
		if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "guide", Revision: "G2", Kind: KindGuide, Content: changedGuide, MakeCurrent: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ResolveCitation(ctx, lab.Owner, oldCit); !errors.Is(err, c.ErrConflict) {
			t.Fatalf("changed guide bytes kept old citation: %v", err)
		}
	})
}
