package learning_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	l "github.com/doc66666/Rhyaxon/internal/learning"
)

func round3Request(p c.Principal) c.Request {
	return c.Request{
		ExpiresAt:       time.Now().Add(time.Minute),
		ProtocolVersion: c.Version, MessageID: "m", TaskID: p.TaskID, StepID: "s", PlanVersion: 1, AttemptID: "a",
		OperationID: "op", From: p.Node, To: p.Node, Provider: "learning", Capability: "learning.search", CapabilityVersion: 1,
		Arguments: []byte(`{"collection":"course","current":"rev","text":"告警"}`),
	}
}

// Every store/provider operation must return the context error, not data, when
// the caller's context is already cancelled.
func TestRound3ContextCancellation(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 规则\n告警规则。\n")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, MakeCurrent: true, Content: []byte("sample_id,temp_c\nS2,30.0\n")}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := s.Index(ctx, p, l.IndexSpec{DocID: "x", Revision: "x1", Kind: l.KindGuide, Content: []byte("x")}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Index: %v", err)
	}
	if _, err := s.Search(ctx, p, c.SearchQuery{Collection: "course", Current: "rev", Text: "告警"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Search: %v", err)
	}
	if err := s.SetCurrent(ctx, p, "guide", "rev"); !errors.Is(err, context.Canceled) {
		t.Fatalf("SetCurrent: %v", err)
	}
	if err := s.Remove(ctx, p, "rev"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := s.Manifest(ctx, p); !errors.Is(err, context.Canceled) {
		t.Fatalf("Manifest: %v", err)
	}
	if _, err := s.ResolveCitation(ctx, p, c.Citation{Source: "rev/1.1", SHA256: strings.Repeat("0", 64), Excerpt: "告警"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ResolveCitation: %v", err)
	}
	if _, err := s.Export(ctx, p, c.Selection{Collection: "course", Revision: "v1", Rows: []string{"S2"}, Columns: []string{"sample_id"}, Purpose: "p", Recipient: "r"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Export: %v", err)
	}
	provider := l.NewProvider(s)
	if _, err := provider.List(ctx, p); !errors.Is(err, context.Canceled) {
		t.Fatalf("Provider.List: %v", err)
	}
	if _, err := provider.Invoke(ctx, p, round3Request(p)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Provider.Invoke: %v", err)
	}
}

func TestRound3ProviderNilAndRouting(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 规则\n告警规则。\n")}); err != nil {
		t.Fatal(err)
	}
	var nilProvider *l.Provider
	nilProvider = l.NewProvider(nil)
	if _, err := nilProvider.List(t.Context(), p); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("nil provider List: %v", err)
	}
	if _, err := nilProvider.Invoke(t.Context(), p, round3Request(p)); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("nil provider Invoke: %v", err)
	}

	provider := l.NewProvider(s)
	for _, tc := range []struct {
		name string
		edit func(*c.Request)
	}{
		{"to", func(r *c.Request) { r.To = "A/other" }},
		{"from", func(r *c.Request) { r.From = "A/other" }},
		{"task", func(r *c.Request) { r.TaskID = "other" }},
	} {
		r := round3Request(p)
		tc.edit(&r)
		if _, err := provider.Invoke(t.Context(), p, r); !errors.Is(err, c.ErrDenied) {
			t.Fatalf("%s: got %v, want ErrDenied", tc.name, err)
		}
	}
	good := round3Request(p)
	res, err := provider.Invoke(t.Context(), p, good)
	if err != nil || len(res.Sources) != 1 {
		t.Fatalf("valid request: res=%+v err=%v", res, err)
	}
}

func TestRound3SearchValidationAndPunctuation(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 规则\n告警规则。\n")}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []c.SearchQuery{
		{Collection: "course", Current: "rev", Text: "   "},
		{Collection: "course", Current: "  ", Text: "告警"},
		{Collection: "other", Current: "rev", Text: "告警"},
		{Collection: "", Current: "rev", Text: "告警"},
	} {
		if _, err := s.Search(t.Context(), p, q); !errors.Is(err, c.ErrInvalid) {
			t.Fatalf("query %+v: got %v, want ErrInvalid", q, err)
		}
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "？！。"})
	if err != nil || len(hits) != 0 {
		t.Fatalf("punctuation-only query should be an empty success: %+v %v", hits, err)
	}
	if _, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "v1", Text: "告警"}); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("current pointing at a data revision: %v", err)
	}
}

// Comparison queries dedupe, skip missing/non-guide/evidence-free revisions and
// still return the matching historical version when the current one has none.
func TestRound3CompareDedupeAndSkips(t *testing.T) {
	s, p := reviewStore()
	index := func(rev string, current bool, content string) {
		t.Helper()
		if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: rev, Kind: l.KindGuide, MakeCurrent: current, Content: []byte(content)}); err != nil {
			t.Fatal(err)
		}
	}
	index("G2", false, "## 1.1 规则\n无关内容。\n")
	index("G3", false, "## 1.1 规则\n告警规则。\n")
	index("G4", true, "## 1.1 规则\n告警规则。\n")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, MakeCurrent: true, Content: []byte("sample_id,temp_c\nS2,30.0\n")}); err != nil {
		t.Fatal(err)
	}

	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "G4", Compare: []string{"G4", "G4", "G3", "missing", "v1", "G2"}, Text: "告警"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range hits {
		got = append(got, h.Source)
	}
	if strings.Join(got, ",") != "G4/1.1,G3/1.1" {
		t.Fatalf("sources = %v, want G4/1.1,G3/1.1", got)
	}

	// Current has no lexical evidence; comparison still cites the historical match.
	index("G5", true, "## 1.1 规则\n其他内容。\n")
	hits, err = s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "G5", Compare: []string{"G3"}, Text: "告警"})
	if err != nil || len(hits) != 1 || hits[0].Source != "G3/1.1" {
		t.Fatalf("current-no-evidence compare: %+v %v", hits, err)
	}
}

// Normal queries rank by score, break ties by source location and cap at three.
func TestRound3NormalTieAndCap(t *testing.T) {
	s, p := reviewStore()
	content := []byte("## 1.1 甲\n告警一。\n## 1.2 乙\n告警二。\n## 1.3 丙\n告警三。\n## 1.4 丁\n告警四。\n## 1.5 戊\n告警五。\n")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: content}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "告警"})
	if err != nil || len(hits) != 3 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	want := "rev/1.1,rev/1.2,rev/1.3"
	var got []string
	for _, h := range hits {
		got = append(got, h.Source)
	}
	if strings.Join(got, ",") != want {
		t.Fatalf("tie order = %v, want %s", got, want)
	}
}

func TestRound3KindInferenceFromFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	s, p := reviewStore()
	for _, tc := range []struct{ name, file, content string }{
		{"md", "guide.md", "## 2.1 设备\n温度记录。\n"},
		{"txt", "notes.txt", "温度记录。"},
		{"upper", "GUIDE.MD", "温度记录。"},
		{"csv", "data.csv", "sample_id,temp_c\nS2,30.0\n"},
	} {
		rev := "r-" + tc.name
		_, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "doc-" + tc.name, Revision: rev, Path: write(tc.file, tc.content), MakeCurrent: true})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
	bad := write("bad.json", "{}")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "bad", Revision: "bad", Path: bad, MakeCurrent: true}); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("json inference: %v", err)
	}
	m, err := s.Manifest(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]l.Kind{}
	sources := map[string]string{}
	for _, r := range m.Revisions {
		kinds[r.ID] = r.Kind
		sources[r.ID] = r.Source
	}
	if kinds["r-md"] != l.KindGuide || kinds["r-txt"] != l.KindGuide || kinds["r-upper"] != l.KindGuide || kinds["r-csv"] != l.KindData {
		t.Fatalf("kinds = %v", kinds)
	}
	if sources["r-md"] != "guide.md" || strings.Contains(sources["r-md"], dir) {
		t.Fatalf("source should be a base name only: %q", sources["r-md"])
	}
}

func TestRound3CSVVariantParsingAndFallbackIDs(t *testing.T) {
	s, p := reviewStore()
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"empty", ""},
		{"header_only", "sample_id,temp_c\n"},
		{"empty_header_name", "sample_id,,temp_c\nS1,1,2\n"},
		{"ragged", "sample_id,temp_c\nS1,1,2\n"},
		{"duplicate_rows", "sample_id,temp_c\nS1,1\nS1,2\n"},
	} {
		if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "d-" + tc.name, Revision: "r-" + tc.name, Kind: l.KindData, Content: []byte(tc.content), MakeCurrent: true}); !errors.Is(err, c.ErrInvalid) {
			t.Fatalf("%s: got %v, want ErrInvalid", tc.name, err)
		}
	}

	// BOM + CRLF header, and empty first-column values fall back to row-N IDs.
	content := "\ufeffsample_id,temp_c\r\n,29.5\r\n,30.0\r\n"
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, Content: []byte(content), MakeCurrent: true}); err != nil {
		t.Fatal(err)
	}
	out, err := s.Export(t.Context(), p, c.Selection{Collection: "course", Revision: "v1", Rows: []string{"row-2"}, Columns: []string{"sample_id", "temp_c"}, Purpose: "p", Recipient: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if string(out.Content) != "sample_id,temp_c\n,30.0\n" {
		t.Fatalf("row-2 export = %q", out.Content)
	}
}

func TestRound3ExportEdgeCases(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, MakeCurrent: true, Content: []byte("sample_id,temp_c,note\nS2,30.0,a\nS3,30.2,b\nS4,,c\n")}); err != nil {
		t.Fatal(err)
	}
	// Empty middle field in a multi-column selection survives a CSV round trip.
	out, err := s.Export(t.Context(), p, c.Selection{Collection: "course", Revision: "v1", Rows: []string{"S2", "S3", "S4"}, Columns: []string{"sample_id", "temp_c"}, Purpose: "p", Recipient: "r"})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(out.Content)).ReadAll()
	if err != nil || len(rows) != 4 || len(rows[3]) != 2 || rows[3][0] != "S4" || rows[3][1] != "" {
		t.Fatalf("multi-column round trip: rows=%q err=%v", rows, err)
	}
	// Column order follows the selection.
	out, err = s.Export(t.Context(), p, c.Selection{Collection: "course", Revision: "v1", Rows: []string{"S2"}, Columns: []string{"temp_c", "sample_id"}, Purpose: "p", Recipient: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if string(out.Content) != "temp_c,sample_id\n30.0,S2\n" {
		t.Fatalf("column order export = %q", out.Content)
	}
	// Whitespace-only recipient is invalid.
	if _, err := s.Export(t.Context(), p, c.Selection{Collection: "course", Revision: "v1", Rows: []string{"S2"}, Columns: []string{"sample_id"}, Purpose: "p", Recipient: "   "}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("whitespace recipient: %v", err)
	}
}

func TestRound3ResolveEdgeCases(t *testing.T) {
	s, p := reviewStore()
	rev, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 设备\n温度记录。\n")})
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, MakeCurrent: true, Content: []byte("sample_id,temp_c\nS2,30.0\n")})
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"rev/", "/1.1", "rev/1.1/extra", "rev/9.9"} {
		want := c.ErrInvalid
		if source == "rev/1.1/extra" || source == "rev/9.9" {
			want = c.ErrNotFound
		}
		if _, err := s.ResolveCitation(t.Context(), p, c.Citation{Source: source, SHA256: rev.SHA256, Excerpt: "温度记录。"}); !errors.Is(err, want) {
			t.Fatalf("source %q: got %v, want %v", source, err, want)
		}
	}
	if _, err := s.ResolveCitation(t.Context(), p, c.Citation{Source: "v1/1.1", SHA256: data.SHA256, Excerpt: "S2"}); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("data revision citation: %v", err)
	}
	if _, err := s.ResolveCitation(t.Context(), p, c.Citation{Source: "rev/1.1", SHA256: rev.SHA256, Excerpt: " "}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("whitespace excerpt: %v", err)
	}
}

func TestRound3IndexValidationExtra(t *testing.T) {
	s, p := reviewStore()
	cases := []struct {
		name string
		spec l.IndexSpec
		want error
	}{
		{"no_source", l.IndexSpec{DocID: "x", Revision: "x1"}, c.ErrInvalid},
		{"negative_interval", l.IndexSpec{DocID: "x", Revision: "x2", Kind: l.KindGuide, Content: []byte("x"), SamplingIntervalSeconds: -1}, c.ErrInvalid},
		{"blank_doc", l.IndexSpec{DocID: " ", Revision: "x3", Kind: l.KindGuide, Content: []byte("x")}, c.ErrInvalid},
		{"blank_rev", l.IndexSpec{DocID: "x", Revision: " ", Kind: l.KindGuide, Content: []byte("x")}, c.ErrInvalid},
	}
	for _, tc := range cases {
		if _, err := s.Index(t.Context(), p, tc.spec); !errors.Is(err, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
	// Whitespace-only local-only column names are ignored; a real one is still
	// marked and refused on export.
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "table", Revision: "v1", Kind: l.KindData, MakeCurrent: true, Content: []byte("sample_id,temp_c,note\nS2,30.0,LOCAL_ONLY_1\n"), LocalOnlyColumns: []string{" ", "note"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Export(t.Context(), p, c.Selection{Collection: "course", Revision: "v1", Rows: []string{"S2"}, Columns: []string{"note"}, Purpose: "p", Recipient: "r"}); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("marked local-only column: %v", err)
	}
	// Content plus Path keeps the base name as provenance without reading the path.
	dir := t.TempDir()
	path := filepath.Join(dir, "synthetic.md")
	if err := os.WriteFile(path, []byte("## 1.1 规则\n告警。\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "g1", Kind: l.KindGuide, Content: []byte("## 1.1 规则\n告警。\n"), Path: path, MakeCurrent: true}); err != nil {
		t.Fatal(err)
	}
	m, err := s.Manifest(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range m.Revisions {
		if r.ID == "g1" {
			found = true
			if r.Source != "synthetic.md" {
				t.Fatalf("source = %q", r.Source)
			}
		}
	}
	if !found {
		t.Fatal("g1 missing from manifest")
	}
}

// Re-using a revision ID after removal must not make old citations resolve to
// new bytes: the old digest is rejected as a conflict while new citations work.
func TestRound3RemoveThenReindex(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 规则\n告警规则。\n")}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "告警"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v err=%v", hits, err)
	}
	old := hits[0]
	if err := s.Remove(t.Context(), p, "rev"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveCitation(t.Context(), p, old); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("removed citation: %v", err)
	}
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 规则\n告警规则（新版）。\n")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveCitation(t.Context(), p, old); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("old digest after re-import: got %v, want ErrConflict", err)
	}
	fresh, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "告警"})
	if err != nil || len(fresh) != 1 {
		t.Fatalf("fresh hits = %+v err=%v", fresh, err)
	}
	if fresh[0].SHA256 == old.SHA256 {
		t.Fatal("new revision should have a new digest")
	}
	if _, err := s.ResolveCitation(t.Context(), p, fresh[0]); err != nil {
		t.Fatalf("fresh citation: %v", err)
	}
}

func TestRound3CollectionAndState(t *testing.T) {
	s, p := reviewStore()
	if got := s.Collection(); got != "course" {
		t.Fatalf("Collection() = %q", got)
	}
	for _, rev := range []string{"G1", "G2", "G3"} {
		if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: rev, Kind: l.KindGuide, MakeCurrent: rev == "G3", Content: []byte("## 1.1 规则\n告警" + rev + "。\n")}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetCurrent(t.Context(), p, "guide", "G1"); err != nil {
		t.Fatal(err)
	}
	m, err := s.Manifest(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Current["guide"] != "G1" {
		t.Fatalf("current = %q", m.Current["guide"])
	}
	states := map[string]l.State{}
	for _, r := range m.Revisions {
		states[r.ID] = r.State
	}
	if states["G1"] != l.StateCurrent || states["G2"] != l.StateArchived || states["G3"] != l.StateArchived {
		t.Fatalf("states = %v", states)
	}
}

// Normal queries with different scores rank the higher-scoring section first.
func TestRound3NormalScoresOrder(t *testing.T) {
	s, p := reviewStore()
	content := []byte("## 1.1 低\n告警。\n## 1.2 高\n告警告警告警。\n")
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: content}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(t.Context(), p, c.SearchQuery{Collection: "course", Current: "rev", Text: "告警"})
	if err != nil || len(hits) != 2 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	if hits[0].Source != "rev/1.2" || hits[1].Source != "rev/1.1" {
		t.Fatalf("order = %s, %s", hits[0].Source, hits[1].Source)
	}
}

// SetCurrent rejects a principal other than the collection owner.
func TestRound3SetCurrentAuthorization(t *testing.T) {
	s, p := reviewStore()
	if _, err := s.Index(t.Context(), p, l.IndexSpec{DocID: "guide", Revision: "rev", Kind: l.KindGuide, MakeCurrent: true, Content: []byte("## 1.1 规则\n告警。\n")}); err != nil {
		t.Fatal(err)
	}
	other := c.Principal{Subject: "other", Node: "A/pc", TaskID: "lab", Audience: "owner"}
	if err := s.SetCurrent(t.Context(), other, "guide", "rev"); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("stranger SetCurrent: got %v, want ErrDenied", err)
	}
}
