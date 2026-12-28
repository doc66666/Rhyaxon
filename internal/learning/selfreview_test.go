package learning_test

import (
	"bytes"
	"encoding/csv"
	"errors"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	l "github.com/doc66666/Rhyaxon/internal/learning"
)

// A long sentence whose only match is an ASCII word must keep the original
// casing in the excerpt (window search must be case-insensitive).
func TestSelfReviewCaseInsensitiveLongExcerpt(t *testing.T) {
	s, p := reviewStore()
	content := []byte("## 1.1 设备\n" + strings.Repeat("说明", 150) + "GPU 温度记录。")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "handout", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: content}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "gpu"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	h := hits[0]
	if !strings.Contains(h.Excerpt, "GPU") {
		t.Fatalf("excerpt lost the matched ASCII word: %q", h.Excerpt)
	}
	if n := len([]rune(h.Excerpt)); n > 240 {
		t.Fatalf("excerpt length = %d, want <= 240", n)
	}
	if _, err := s.ResolveCitation(t.Context(), p, h); err != nil {
		t.Fatalf("resolve: %v", err)
	}
}

// A long heading that is the only match must still yield resolvable evidence.
func TestSelfReviewLongHeadingEvidence(t *testing.T) {
	s, p := reviewStore()
	long := strings.Repeat("说明", 150) + "校准探头"
	content := []byte("## 1.1 " + long + "\n其他内容。\n")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "handout", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: content}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "校准探头"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	h := hits[0]
	if h.Source != "rev/1.1" || !strings.Contains(h.Excerpt, "校准探头") {
		t.Fatalf("citation = %+v", h)
	}
	if n := len([]rune(h.Excerpt)); n > 240 {
		t.Fatalf("excerpt length = %d, want <= 240", n)
	}
	if _, err := s.ResolveCitation(t.Context(), p, h); err != nil {
		t.Fatalf("resolve: %v", err)
	}
}

// Three identical numeric headings need three stable unique locators, and each
// section must be citable by its own locator.
func TestSelfReviewThreeRepeatedSections(t *testing.T) {
	s, p := reviewStore()
	content := []byte("## 2.1 甲\n苹果。\n## 2.1 乙\n香蕉。\n## 2.1 丙\n橘子。\n")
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
	if got := strings.Join(sections, ","); got != "2.1,2.1#2,2.1#3" {
		t.Fatalf("locators = %q", got)
	}
	want := map[string]string{"苹果": "rev/2.1", "香蕉": "rev/2.1#2", "橘子": "rev/2.1#3"}
	for query, source := range want {
		hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: query})
		if err != nil || len(hits) != 1 || hits[0].Source != source {
			t.Fatalf("%s: hits = %+v, err = %v", query, hits, err)
		}
		if _, err := s.ResolveCitation(t.Context(), p, hits[0]); err != nil {
			t.Fatalf("%s: resolve: %v", query, err)
		}
	}
}

// Manifest callers receive independent slices/maps; edits must not leak back.
func TestSelfReviewManifestIsolation(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, MakeCurrent: true, Content: []byte("sample_id,temp_c\nS3,30.2\nS4,\n")}); err != nil {
		t.Fatal(err)
	}
	m1, err := s.Manifest(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	m1.Current["table"] = "hacked"
	if len(m1.Revisions) > 0 {
		m1.Revisions[0].ID = "hacked"
		m1.Revisions[0].Columns = append(m1.Revisions[0].Columns, "hacked")
		if len(m1.Revisions[0].Columns) > 0 {
			m1.Revisions[0].Columns[0] = "hacked"
		}
	}
	m2, err := s.Manifest(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if m2.Current["table"] != "v1" {
		t.Fatalf("current map was mutated: %+v", m2.Current)
	}
	if len(m2.Revisions) != 1 || m2.Revisions[0].ID != "v1" || len(m2.Revisions[0].Columns) != 2 || m2.Revisions[0].Columns[0] != "sample_id" {
		t.Fatalf("manifest was mutated: %+v", m2.Revisions)
	}
}

// Export must round-trip quoted values (commas, quotes, empty) in multi-column
// selections and remain independent from edits to the Index preview.
func TestSelfReviewExportMultiFieldRoundTrip(t *testing.T) {
	s, p := reviewStore()
	content := []byte("sample_id,note,temp_c\nA,\"x,y\",1.0\nB,\"he said \"\"hi\"\"\",\n")
	rev, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, MakeCurrent: true, Content: content})
	if err != nil {
		t.Fatal(err)
	}
	export := func() []byte {
		out, err := s.Export(t.Context(), p, c.Selection{Collection: "course", Revision: "v1", Rows: []string{"A", "B"}, Columns: []string{"sample_id", "note", "temp_c"}, Purpose: "review", Recipient: "A/peer"})
		if err != nil {
			t.Fatal(err)
		}
		return out.Content
	}
	before := export()
	// Deep edits to the returned preview must not change stored rows or columns.
	rev.Table.Columns[0] = "hacked"
	rev.Table.Rows[0].ID = "hacked"
	rev.Table.Rows[0].Values[0] = "hacked"
	rev.Table.Rows[0].Values[1] = "hacked"
	rev.Table.Rows = rev.Table.Rows[:1]
	after := export()
	if !bytes.Equal(before, after) {
		t.Fatalf("preview edits changed export:\n before %q\n after  %q", before, after)
	}
	rows, err := csv.NewReader(bytes.NewReader(after)).ReadAll()
	if err != nil {
		t.Fatalf("export is not valid CSV: %v\n%q", err, after)
	}
	want := [][]string{
		{"sample_id", "note", "temp_c"},
		{"A", "x,y", "1.0"},
		{"B", `he said "hi"`, ""},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %q, want %q", rows, want)
	}
	for i := range want {
		if strings.Join(rows[i], "\x00") != strings.Join(want[i], "\x00") {
			t.Fatalf("row %d = %q, want %q", i, rows[i], want[i])
		}
	}
}

// Excerpts must be real evidence: heading-only excerpts resolve, while a
// substring that spans the heading/body boundary must be rejected.
func TestSelfReviewExcerptBoundaries(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "handout", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 设备\n温度记录。\n")}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "温度记录"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	base := hits[0]
	heading := base
	heading.Excerpt = "设备"
	if _, err := s.ResolveCitation(t.Context(), p, heading); err != nil {
		t.Fatalf("heading excerpt should resolve: %v", err)
	}
	crossing := base
	crossing.Excerpt = "备\n温"
	if _, err := s.ResolveCitation(t.Context(), p, crossing); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("heading/body boundary excerpt: got %v, want ErrInvalid", err)
	}
}

// Empty-heading documents contribute no citations and no manifest sections.
func TestSelfReviewAllEmptyHeadings(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "handout", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 只有标题\n## 1.2 也是标题\n")}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "标题"})
	if err != nil || len(hits) != 0 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	m, err := s.Manifest(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Revisions) != 1 || len(m.Revisions[0].Sections) != 0 {
		t.Fatalf("manifest = %+v", m.Revisions)
	}
}

// Comparison mode caps at three versions and keeps current-first order.
func TestSelfReviewCompareCapOrder(t *testing.T) {
	s, p := reviewStore()
	for i, revID := range []string{"G1", "G2", "G3", "G4"} {
		_, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: revID, Kind: l.KindGuide, MakeCurrent: i == 3, Content: []byte("## 1.1 规则\n告警规则。\n")})
		if err != nil {
			t.Fatal(err)
		}
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "G4", Compare: []string{"G3", "G2", "G1"}, Text: "告警"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range hits {
		got = append(got, h.Source)
	}
	want := "G4/1.1,G3/1.1,G2/1.1"
	if strings.Join(got, ",") != want {
		t.Fatalf("sources = %v, want %s", got, want)
	}
}

// Every citation returned by Search, across a matrix of document shapes and
// queries, must resolve and carry a non-empty, length-limited excerpt.
func TestSelfReviewAllHitsResolve(t *testing.T) {
	docs := []struct{ name, content string }{
		{"ordinary", "## 2.1 设备\n温度记录。\n"},
		{"repeated", "## 2.1 设备\n温度记录。\n## 2.1 步骤\n校准探头。\n"},
		{"heading_only", "## 1.1 校准探头\n## 1.2 其他\n温度记录。\n"},
		{"long", "## 2.2 步骤\n" + strings.Repeat("说明", 150) + "校准探头。\n"},
		{"crlf", "## 1.1 设备\r\n温度记录。\r\n"},
		{"no_heading", "温度记录 与 校准探头。\n"},
		{"empty_headings", "## 1.1 校准探头\n## 1.2 其他\n"},
		{"long_heading", "## 1.1 " + strings.Repeat("说明", 150) + "校准探头\n其他内容。\n"},
		{"case", "## 1.1 设备\n" + strings.Repeat("说明", 150) + "GPU 温度记录。\n"},
	}
	queries := []string{"温度记录", "校准探头", "说明", "gpu", "不存在的词", "记录", "其他"}
	for _, d := range docs {
		s, p := reviewStore()
		if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "handout", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte(d.content)}); err != nil {
			t.Fatalf("%s: index: %v", d.name, err)
		}
		for _, q := range queries {
			hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: q})
			if err != nil {
				t.Fatalf("%s / %q: search: %v", d.name, q, err)
			}
			for _, h := range hits {
				if h.Excerpt == "" || len([]rune(h.Excerpt)) > 240 {
					t.Fatalf("%s / %q: bad excerpt (%d runes) %q", d.name, q, len([]rune(h.Excerpt)), h.Excerpt)
				}
				res, err := s.ResolveCitation(t.Context(), p, h)
				if err != nil {
					t.Fatalf("%s / %q: %s excerpt %q does not resolve: %v", d.name, q, h.Source, h.Excerpt, err)
				}
				if !strings.Contains(res.Heading, h.Excerpt) && !strings.Contains(res.Text, h.Excerpt) {
					t.Fatalf("%s / %q: excerpt is not in heading or body: %q", d.name, q, h.Excerpt)
				}
			}
		}
	}
}

// Even when a local-only column was not marked at import, the final byte scan
// must refuse to export a value carrying the LOCAL_ONLY_ marker.
func TestSelfReviewExportDefenseWithoutMarking(t *testing.T) {
	s, p := reviewStore()
	content := []byte("sample_id,temp_c,private_note\nS2,30.0,LOCAL_ONLY_02\n")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, MakeCurrent: true, Content: content}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Export(t.Context(), p, c.Selection{Collection: "course", Revision: "v1", Rows: []string{"S2"}, Columns: []string{"sample_id", "private_note"}, Purpose: "review", Recipient: "A/peer"})
	if !errors.Is(err, c.ErrDenied) {
		t.Fatalf("unmarked private column export: got %v, want ErrDenied", err)
	}
}

// Numbers and units are preserved as terms and keep their original casing in
// the excerpt.
func TestSelfReviewNumbersAndUnitsQuery(t *testing.T) {
	s, p := reviewStore()
	content := []byte("## 2.1 触发条件\n每 10 秒采样一次。温度达到 30.0 °C 时告警。\n")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "handout", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: content}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "30.0 °C"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	if !strings.Contains(hits[0].Excerpt, "30.0 °C") {
		t.Fatalf("excerpt lost the unit: %q", hits[0].Excerpt)
	}
	if _, err := s.ResolveCitation(t.Context(), p, hits[0]); err != nil {
		t.Fatalf("resolve: %v", err)
	}
}

// An unconfigured store is disabled rather than panic; every operation returns
// ErrDisabled.
func TestSelfReviewDisabledStore(t *testing.T) {
	s := l.NewStore(l.Config{})
	p := c.Principal{Subject: "A", Node: "A/pc", Audience: "owner", TaskID: "lab"}
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "d", Revision: "r", Kind: l.KindGuide, Content: []byte("x")}); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("Index: %v", err)
	}
	if _, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "x"}); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("Search: %v", err)
	}
	if _, err := s.Export(t.Context(), p, c.Selection{Collection: "course", Revision: "r", Rows: []string{"S1"}, Columns: []string{"x"}, Purpose: "p", Recipient: "r"}); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("Export: %v", err)
	}
	if _, err := l.NewProvider(s).List(t.Context(), p); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("List: %v", err)
	}
}

// The provider rejects malformed search arguments strictly and still returns a
// normal result for valid JSON.
func TestSelfReviewProviderStrictArguments(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 规则\n告警规则。\n")}); err != nil {
		t.Fatal(err)
	}
	provider := l.NewProvider(s)
	req := c.Request{
		ExpiresAt:       time.Now().Add(time.Minute),
		ProtocolVersion: c.Version, MessageID: "m-1", TaskID: p.TaskID, StepID: "s", PlanVersion: 1, AttemptID: "a",
		OperationID: "op-1", From: p.Node, To: p.Node, Provider: "learning", Capability: "learning.search", CapabilityVersion: 1,
	}
	for _, tc := range []struct {
		name string
		args string
		want error
	}{
		{"trailing", `{"collection":"course","current":"rev","text":"告警"} trailing`, c.ErrInvalid},
		{"array", `[]`, c.ErrInvalid},
		{"null", `null`, c.ErrInvalid},
		{"unknown", `{"collection":"course","current":"rev","text":"告警","extra":1}`, c.ErrInvalid},
		{"valid", `{"collection":"course","current":"rev","text":"告警"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := req
			r.Arguments = []byte(tc.args)
			res, err := provider.Invoke(t.Context(), p, r)
			if tc.want == nil {
				if err != nil || len(res.Sources) != 1 {
					t.Fatalf("valid args: res=%+v err=%v", res, err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("args %s: got %v, want %v", tc.args, err, tc.want)
			}
		})
	}
}
