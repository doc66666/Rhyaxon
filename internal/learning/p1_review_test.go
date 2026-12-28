// Offline review cases for doc66666/Rhyaxon PR #15, character1 at 1ba66e0.
// In a separate checkout with internal/learning, place this file in that
// package and run go test -count=1 -run '^TestReviewPR15' -v ./internal/learning.
// The cases use only in-memory synthetic course notes and readings.
package learning_test

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	l "github.com/doc66666/Rhyaxon/internal/learning"
)

func reviewStore() (*l.Store, c.Principal) {
	return l.NewStore(l.Config{ID: "course", Owner: "A"}), c.Principal{Subject: "A", Node: "A/pc", Audience: "owner", TaskID: "lab"}
}

// Any citation returned by Search should resolve on the same unmodified store.
func TestReviewPR15Citation(t *testing.T) {
	for _, example := range []struct{ name, content, query string }{
		{"ordinary", "## 2.1 设备\n温度记录。", "温度记录"},
		{"repeated_section", "## 2.1 设备\n温度记录。\n## 2.1 步骤\n校准探头。", "校准探头"},
		{"heading_only", "## 1.1 校准探头\n## 1.2 其他\n温度记录。", "校准探头"},
		{"long_sentence", "## 2.2 步骤\n" + strings.Repeat("说明", 150) + "校准探头。", "校准探头"},
	} {
		t.Run(example.name, func(t *testing.T) {
			s, p := reviewStore()
			_, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "handout", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte(example.content)})
			if err != nil {
				t.Fatalf("index: %v", err)
			}
			hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: example.query})
			if err == nil && len(hits) == 0 && example.name == "heading_only" {
				return
			}
			if err != nil || len(hits) == 0 {
				t.Fatalf("search: %v, hits=%d", err, len(hits))
			}
			h := hits[0]
			if _, err = s.ResolveCitation(t.Context(), p, h); err != nil {
				t.Errorf("Search returned %q with excerpt %q but ResolveCitation failed: %v", h.Source, h.Excerpt, err)
			}
			if !strings.Contains(h.Excerpt, example.query) {
				t.Errorf("the sole matching phrase is absent from the %d-rune excerpt", len([]rune(h.Excerpt)))
			}
		})
	}
}

func exportTemperatures(t *testing.T, s *l.Store, p c.Principal, ids ...string) []byte {
	t.Helper()
	out, err := s.Export(t.Context(), p, c.Selection{Collection: "course", Revision: "v1", Rows: ids, Columns: []string{"temp_c"}, Purpose: "review", Recipient: "A/peer"})
	if err != nil {
		t.Fatal(err)
	}
	return out.Content
}

func TestReviewPR15CSV(t *testing.T) {
	s, p := reviewStore()
	rev, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, MakeCurrent: true, Content: []byte("sample_id,temp_c\nS3,30.2\nS4,\nS5,31.0\n")})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("round_trip_missing", func(t *testing.T) {
		raw := exportTemperatures(t, s, p, "S3", "S4", "S5")
		rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
		if err != nil || len(rows) != 4 || rows[2][0] != "" {
			t.Errorf("selected 3 samples, CSV round-trip kept %d samples, data=%q, err=%v", len(rows)-1, raw, err)
		}
	})
	t.Run("immutable_revision", func(t *testing.T) {
		before := exportTemperatures(t, s, p, "S3")
		// Edit a local preview of Index's return value, without submitting a new revision.
		rev.Table.Rows[0].Values[1] = "29.9"
		after := exportTemperatures(t, s, p, "S3")
		if !bytes.Equal(before, after) {
			t.Errorf("same pinned revision changed after editing the returned preview: %q -> %q", before, after)
		}
	})
}

// Duplicate numeric headings receive stable unique locators; the second one is
// citable and resolvable, while an existing unique locator stays compatible.
func TestReviewPR15DuplicateLocators(t *testing.T) {
	s, p := reviewStore()
	content := []byte("## 2.1 设备\n温度记录。\n## 2.1 步骤\n校准探头。\n## 2.2 其他\n保存记录。\n")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "handout", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: content}); err != nil {
		t.Fatal(err)
	}
	m, err := s.Manifest(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	var sections []string
	for _, r := range m.Revisions {
		if r.ID == "rev" {
			sections = r.Sections
		}
	}
	if got := strings.Join(sections, ","); got != "2.1,2.1#2,2.2" {
		t.Fatalf("locators = %q, want 2.1,2.1#2,2.2", got)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "校准探头"})
	if err != nil || len(hits) != 1 || hits[0].Source != "rev/2.1#2" {
		t.Fatalf("hits = %+v, err=%v", hits, err)
	}
	if _, err := s.ResolveCitation(t.Context(), p, hits[0]); err != nil {
		t.Fatalf("resolve duplicate locator: %v", err)
	}
	if _, err := s.ResolveCitation(t.Context(), p, c.Citation{Source: "rev/2.1", SHA256: hits[0].SHA256, Excerpt: "温度记录。"}); err != nil {
		t.Fatalf("existing unique locator: %v", err)
	}
}

// A section whose body has no matching term but whose heading does returns the
// heading as resolvable evidence rather than an empty excerpt.
func TestReviewPR15HeadingEvidence(t *testing.T) {
	s, p := reviewStore()
	content := []byte("## 1.1 校准探头\n其他内容。\n## 1.2 无关\n温度记录。\n")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "handout", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: content}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "校准探头"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v, err=%v", hits, err)
	}
	h := hits[0]
	if h.Source != "rev/1.1" || h.Excerpt != "校准探头" {
		t.Fatalf("citation = %+v", h)
	}
	if _, err := s.ResolveCitation(t.Context(), p, h); err != nil {
		t.Fatalf("resolve heading evidence: %v", err)
	}
}
