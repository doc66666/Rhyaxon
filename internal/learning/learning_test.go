package learning

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

func strangerOf(lab ct.Lab) c.Principal {
	p := lab.Owner
	p.Subject = "stranger"
	return p
}

// fixtureStore imports the synthetic lab materials: G1 (archived), G2 (current)
// and the readings CSV with its local-only column.
func fixtureStore(t *testing.T) (*Store, ct.Lab) {
	t.Helper()
	lab := ct.Load(t)
	store := NewStore(Config{ID: "lab-07", Owner: "A"})
	ctx := context.Background()
	index := func(spec IndexSpec) {
		t.Helper()
		if _, err := store.Index(ctx, lab.Owner, spec); err != nil {
			t.Fatalf("index %s: %v", spec.Revision, err)
		}
	}
	index(IndexSpec{DocID: "guide", Revision: "G1", Path: filepath.Join(lab.Dir, "guide-v1.md")})
	index(IndexSpec{DocID: "guide", Revision: "G2", Path: filepath.Join(lab.Dir, "guide-v2.md"), MakeCurrent: true})
	index(IndexSpec{DocID: "readings", Revision: "r1", Path: filepath.Join(lab.Dir, "readings.csv"), MakeCurrent: true, LocalOnlyColumns: []string{"private_note"}, SamplingIntervalSeconds: 10})
	return store, lab
}

type countingProvider struct {
	inner c.Provider
	calls int
}

func (p *countingProvider) List(ctx context.Context, who c.Principal) ([]c.Capability, error) {
	return p.inner.List(ctx, who)
}

func (p *countingProvider) Invoke(ctx context.Context, who c.Principal, r c.Request) (c.Result, error) {
	p.calls++
	return p.inner.Invoke(ctx, who, r)
}

// TestSearchEvidenceViaCatalog mirrors TestLearningEvidenceAndExport while
// keeping ReadCatalog and replacing the fake ReadProvider with the real module.
func TestSearchEvidenceViaCatalog(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	req := lab.ReadRequest("learning.search", lab.Query)
	req.ExpiresAt = time.Now().Add(time.Minute)
	provider := &countingProvider{inner: NewProvider(store)}
	catalog := ct.ReadCatalog{Provider: provider}

	got, err := catalog.Propose(ctx, lab.Owner, req)
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	if got.Pending != nil || got.Result == nil {
		t.Fatalf("expected a read result: %+v", got)
	}
	if len(got.Result.Sources) != 2 {
		t.Fatalf("want 2 sources, got %d: %+v", len(got.Result.Sources), got.Result.Sources)
	}
	for i, src := range got.Result.Sources {
		if src.Source != lab.ExpectedSources[i] {
			t.Fatalf("source[%d]=%q want %q", i, src.Source, lab.ExpectedSources[i])
		}
		guidePath := filepath.Join(lab.Dir, fmt.Sprintf("guide-v%d.md", 2-i))
		guide, err := os.ReadFile(guidePath)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(guide)
		if src.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("source[%d] digest does not cover the full guide bytes", i)
		}
		if src.Excerpt == "" || !bytes.Contains(guide, []byte(src.Excerpt)) {
			t.Fatalf("source[%d] excerpt is not contained in the guide: %q", i, src.Excerpt)
		}
		if src != lab.SearchResult.Sources[i] {
			t.Fatalf("source[%d] differs from fixture:\n got %+v\nwant %+v", i, src, lab.SearchResult.Sources[i])
		}
	}
	if provider.calls != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.calls)
	}

	stranger := strangerOf(lab)
	denied, err := catalog.Propose(ctx, stranger, req)
	if !errors.Is(err, c.ErrDenied) || denied.Result != nil || denied.Pending != nil {
		t.Fatalf("private evidence leaked: %+v %v", denied, err)
	}
	if provider.calls != 1 {
		t.Fatalf("provider was invoked for an unauthorized subject: calls=%d", provider.calls)
	}
}

func TestProviderAccessAndErrors(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	provider := NewProvider(store)

	items, err := provider.List(ctx, lab.Owner)
	if err != nil || len(items) != 1 {
		t.Fatalf("owner list: %+v %v", items, err)
	}
	item := items[0]
	if item.Name != CapabilityName || item.Provider != ProviderName || item.Version != 1 || item.Kind != "read" || item.Scope != "project" || !item.Online {
		t.Fatalf("unexpected capability: %+v", item)
	}
	if items, err := provider.List(ctx, c.Principal{}); err != nil || len(items) != 0 {
		t.Fatalf("empty principal: %+v %v", items, err)
	}
	if items, err := provider.List(ctx, strangerOf(lab)); err != nil || len(items) != 0 {
		t.Fatalf("stranger list: %+v %v", items, err)
	}
	member := lab.Owner
	member.Audience = "member"
	if items, err := provider.List(ctx, member); err != nil || len(items) != 0 {
		t.Fatalf("member view should not list owner-only search: %+v %v", items, err)
	}

	req := lab.ReadRequest("learning.search", lab.Query)
	req.ExpiresAt = time.Now().Add(time.Minute)
	for _, deadline := range []time.Time{{}, time.Now().Add(-time.Minute)} {
		expired := req
		expired.ExpiresAt = deadline
		res, err := provider.Invoke(ctx, lab.Owner, expired)
		if !errors.Is(err, c.ErrDenied) || !reflect.DeepEqual(res, c.Result{}) {
			t.Fatal("expired read returned data", err)
		}
	}
	if _, err := provider.Invoke(ctx, strangerOf(lab), req); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("stranger invoke: %v", err)
	}
	bad := req
	bad.CapabilityVersion = 2
	if _, err := provider.Invoke(ctx, lab.Owner, bad); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("capability version: %v", err)
	}
	bad = req
	bad.ProtocolVersion = 2
	if _, err := provider.Invoke(ctx, lab.Owner, bad); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("protocol version: %v", err)
	}
	bad = req
	bad.Provider = "other"
	if _, err := provider.Invoke(ctx, lab.Owner, bad); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("provider name: %v", err)
	}
	bad = req
	bad.From = "B/reviewer"
	if _, err := provider.Invoke(ctx, lab.Owner, bad); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("forged From: %v", err)
	}
	bad = req
	bad.TaskID = "T99"
	if _, err := provider.Invoke(ctx, lab.Owner, bad); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("forged TaskID: %v", err)
	}
	bad = req
	bad.Arguments = nil
	if _, err := provider.Invoke(ctx, lab.Owner, bad); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("missing arguments: %v", err)
	}
	bad = req
	bad.Arguments = []byte(`{"collection":`)
	if _, err := provider.Invoke(ctx, lab.Owner, bad); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("malformed arguments: %v", err)
	}
	bad = req
	bad.Arguments = []byte(`{"collection":"lab-07","current":"G2","text":"告警","extra":1}`)
	if _, err := provider.Invoke(ctx, lab.Owner, bad); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("unknown argument field: %v", err)
	}

	args, err := json.Marshal(c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "今天天气怎么样"})
	if err != nil {
		t.Fatal(err)
	}
	zero := req
	zero.Arguments = args
	res, err := provider.Invoke(ctx, lab.Owner, zero)
	if err != nil || len(res.Sources) != 0 {
		t.Fatalf("zero-hit query must be an empty success: %+v %v", res, err)
	}
}

func TestImportOrderDoesNotChangeActiveVersion(t *testing.T) {
	lab := ct.Load(t)
	ctx := context.Background()
	variants := []struct {
		name  string
		order []string
	}{
		{"G1-then-G2", []string{"G1", "G2"}},
		{"G2-then-G1", []string{"G2", "G1"}},
	}
	manifests := make([]Manifest, 0, len(variants))
	results := make([][]c.Citation, 0, len(variants))
	for _, v := range variants {
		store := NewStore(Config{ID: "lab-07", Owner: "A"})
		for _, revID := range v.order {
			file := "guide-v1.md"
			if revID == "G2" {
				file = "guide-v2.md"
			}
			if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "guide", Revision: revID, Path: filepath.Join(lab.Dir, file), MakeCurrent: revID == "G2"}); err != nil {
				t.Fatalf("%s index %s: %v", v.name, revID, err)
			}
		}
		m, err := store.Manifest(ctx, lab.Owner)
		if err != nil {
			t.Fatal(err)
		}
		if m.Current["guide"] != "G2" {
			t.Fatalf("%s: active version = %q, want G2 (explicit user choice, not import order)", v.name, m.Current["guide"])
		}
		states := map[string]State{}
		for _, rev := range m.Revisions {
			states[rev.ID] = rev.State
		}
		if states["G2"] != StateCurrent || states["G1"] != StateArchived {
			t.Fatalf("%s: states = %v", v.name, states)
		}
		got, err := store.Search(ctx, lab.Owner, lab.Query)
		if err != nil {
			t.Fatal(err)
		}
		manifests = append(manifests, m)
		results = append(results, got)
	}
	if !reflect.DeepEqual(manifests[0], manifests[1]) {
		t.Fatalf("manifest depends on import order:\n%+v\n%+v", manifests[0], manifests[1])
	}
	if !reflect.DeepEqual(results[0], results[1]) {
		t.Fatalf("search depends on import order:\n%+v\n%+v", results[0], results[1])
	}
	if len(results[0]) != 2 || results[0][0].Source != "G2/2.1" || results[0][1].Source != "G1/2.1" {
		t.Fatalf("unexpected result: %+v", results[0])
	}
}

func TestRevokeGuideLeavesOnlyCurrent(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	if err := store.Remove(ctx, lab.Owner, "G1"); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(ctx, strangerOf(lab), "G2"); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("stranger remove: %v", err)
	}
	got, err := store.Search(ctx, lab.Owner, lab.Query)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Source != "G2/2.1" {
		t.Fatalf("after revoking G1 only G2 should be cited: %+v", got)
	}
	if _, err := store.ResolveCitation(ctx, lab.Owner, lab.SearchResult.Sources[1]); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("revoked citation should be NotFound: %v", err)
	}
	m, err := store.Manifest(ctx, lab.Owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, rev := range m.Revisions {
		if rev.ID == "G1" {
			t.Fatalf("G1 is still in the manifest after removal")
		}
	}
}

func TestMissingCurrentGuideReportsGap(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	if err := store.Remove(ctx, lab.Owner, "G2"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Search(ctx, lab.Owner, lab.Query); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("missing current guide: want ErrNotFound, got %v", err)
	}
	// G1 still exists, but it must not silently replace the removed current
	// guide. Only an explicit user selection may make it active.
	if err := store.SetCurrent(ctx, lab.Owner, "guide", "G1"); err != nil {
		t.Fatal(err)
	}
	got, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G1", Text: "告警"})
	if err != nil || len(got) != 1 || got[0].Source != "G1/2.1" {
		t.Fatalf("explicit G1 selection: %+v %v", got, err)
	}
}

func TestNormalSearchAndZeroHit(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	cases := []struct {
		text string
		want []string
	}{
		{"缺测怎么处理", []string{"G2/2.1"}},
		{"实验记录要写什么", []string{"G2/2.2"}},
		{"触发条件是什么", []string{"G2/2.1"}},
		{"今天天气怎么样", nil},
	}
	for _, tc := range cases {
		got, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: tc.text})
		if err != nil {
			t.Fatalf("%q: %v", tc.text, err)
		}
		sources := make([]string, 0, len(got))
		for _, src := range got {
			sources = append(sources, src.Source)
		}
		if strings.Join(sources, ",") != strings.Join(tc.want, ",") {
			t.Fatalf("%q: got %v want %v", tc.text, sources, tc.want)
		}
	}
	// A normal query searches only the selected current revision, not G1.
	got, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "告警"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Source != "G2/2.1" {
		t.Fatalf("normal query must only cite the current revision: %+v", got)
	}
}

func TestCitationResolutionRechecks(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	src := lab.SearchResult.Sources[0]

	res, err := store.ResolveCitation(ctx, lab.Owner, src)
	if err != nil {
		t.Fatal(err)
	}
	if res.Revision != "G2" || res.Location != "2.1" || res.Heading != "触发条件" || !res.Current || res.State != StateCurrent {
		t.Fatalf("resolved citation: %+v", res)
	}
	if res.Excerpt == "" || !strings.Contains(res.Text, res.Excerpt) {
		t.Fatalf("resolved excerpt not in section text: %+v", res)
	}

	bad := src
	bad.Excerpt = "伪造摘录"
	if _, err := store.ResolveCitation(ctx, lab.Owner, bad); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("tampered excerpt: %v", err)
	}

	bad = src
	bad.SHA256 = strings.Repeat("0", 64)
	if _, err := store.ResolveCitation(ctx, lab.Owner, bad); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("tampered digest: %v", err)
	}

	bad = src
	bad.Source = "G2"
	if _, err := store.ResolveCitation(ctx, lab.Owner, bad); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("malformed source: %v", err)
	}

	bad = src
	bad.Source = "G2/9.9"
	if _, err := store.ResolveCitation(ctx, lab.Owner, bad); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("unknown section: %v", err)
	}

	if _, err := store.ResolveCitation(ctx, strangerOf(lab), src); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("stranger resolve: %v", err)
	}
}

func TestReplaceGuideArchivesOldCitation(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	replacement := []byte("# 物联网实验 07 · 现行讲义\n\n## 2.1 触发条件\n\n每 10 秒采样一次。两个相邻采样点均达到或超过 30.0 °C，在第二个点触发告警。\n")
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "guide", Revision: "G3", Kind: KindGuide, Content: replacement, MakeCurrent: true}); err != nil {
		t.Fatal(err)
	}

	old, err := store.ResolveCitation(ctx, lab.Owner, lab.SearchResult.Sources[0])
	if err != nil {
		t.Fatal(err)
	}
	if old.Current || old.State != StateArchived {
		t.Fatalf("old citation should resolve as an archived version: %+v", old)
	}

	got, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G3", Text: "告警"})
	if err != nil || len(got) != 1 || got[0].Source != "G3/2.1" {
		t.Fatalf("new active revision: %+v %v", got, err)
	}
	if got[0].SHA256 == lab.SearchResult.Sources[0].SHA256 {
		t.Fatalf("digest should change with the replacement revision")
	}

	gotOld, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "告警"})
	if err != nil || len(gotOld) != 1 || gotOld[0].Source != "G2/2.1" {
		t.Fatalf("archived revision remains addressable explicitly: %+v %v", gotOld, err)
	}
}

func TestIndexValidation(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	before, err := store.Manifest(ctx, lab.Owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "guide", Revision: "G2", Path: filepath.Join(lab.Dir, "guide-v2.md")}); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("duplicate revision: %v", err)
	}
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "guide", Revision: "x/y", Path: filepath.Join(lab.Dir, "guide-v2.md")}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("revision with slash: %v", err)
	}
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "x", Revision: "x1", Path: filepath.Join(lab.Dir, "does-not-exist.md")}); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "x", Revision: "x2", Content: []byte{0xff, 0xfe}, Kind: KindGuide}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("invalid UTF-8: %v", err)
	}
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "x", Revision: "x3", Content: []byte("hi"), Kind: Kind("video")}); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("unknown kind: %v", err)
	}
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "d", Revision: "d1", Content: []byte("a,b\n1\n"), Kind: KindData}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("ragged CSV: %v", err)
	}
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "d", Revision: "d2", Content: []byte("a,a\n1,2\n"), Kind: KindData}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("duplicate header: %v", err)
	}
	if _, err := store.Index(ctx, lab.Owner, IndexSpec{DocID: "d", Revision: "d3", Content: []byte("a,b\n1,2\n"), Kind: KindData, LocalOnlyColumns: []string{"c"}}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("unknown local-only column: %v", err)
	}
	if _, err := store.Index(ctx, strangerOf(lab), IndexSpec{DocID: "x", Revision: "x4", Content: []byte("hi"), Kind: KindGuide}); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("stranger index: %v", err)
	}
	if err := store.Remove(ctx, lab.Owner, "missing"); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("missing remove: %v", err)
	}
	if err := store.SetCurrent(ctx, lab.Owner, "guide", "missing"); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("missing current: %v", err)
	}
	if err := store.SetCurrent(ctx, lab.Owner, "other-doc", "G1"); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("wrong document current: %v", err)
	}
	after, err := store.Manifest(ctx, lab.Owner)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed imports changed the manifest:\nbefore=%+v\nafter=%+v", before, after)
	}
}

func TestManifestRecordsProvenanceAndHidesPaths(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := context.Background()
	m, err := store.Manifest(ctx, lab.Owner)
	if err != nil {
		t.Fatal(err)
	}
	if m.Collection != "lab-07" || m.Owner != "A" {
		t.Fatalf("manifest header: %+v", m)
	}
	if m.Current["guide"] != "G2" || m.Current["readings"] != "r1" {
		t.Fatalf("current map: %+v", m.Current)
	}
	if len(m.Revisions) != 3 {
		t.Fatalf("revisions: %+v", m.Revisions)
	}
	if m.Revisions[0].ID != "G1" || m.Revisions[1].ID != "G2" || m.Revisions[2].ID != "r1" {
		t.Fatalf("manifest order should be deterministic: %+v", m.Revisions)
	}
	g2 := m.Revisions[1]
	if g2.State != StateCurrent || g2.Kind != KindGuide || g2.Source != "guide-v2.md" || g2.Bytes != 462 || g2.SHA256 != lab.SearchResult.Sources[0].SHA256 {
		t.Fatalf("G2 info: %+v", g2)
	}
	if !reflect.DeepEqual(g2.Sections, []string{"2.1", "2.2"}) {
		t.Fatalf("G2 sections: %+v", g2.Sections)
	}
	r1 := m.Revisions[2]
	if r1.Kind != KindData || r1.Rows != 6 || r1.SamplingIntervalSeconds != 10 {
		t.Fatalf("r1 info: %+v", r1)
	}
	if !reflect.DeepEqual(r1.Columns, []string{"sample_id", "elapsed_s", "temp_c", "private_note"}) {
		t.Fatalf("r1 columns: %+v", r1.Columns)
	}
	if !reflect.DeepEqual(r1.LocalOnlyColumns, []string{"private_note"}) {
		t.Fatalf("r1 local-only columns: %+v", r1.LocalOnlyColumns)
	}
	blob := fmt.Sprintf("%+v", m)
	if strings.Contains(blob, lab.Dir) || strings.Contains(blob, "D:\\") {
		t.Fatalf("manifest leaked a full path: %s", blob)
	}
	if _, err := store.Manifest(ctx, strangerOf(lab)); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("stranger manifest: %v", err)
	}
}

func TestTokenizeKeepsNumbersUnitsAndSynonyms(t *testing.T) {
	counts := tokenize("每 10 秒采样一次，30.0 °C，报警")
	for _, term := range []string{"10", "30.0", "°c", "告警", "采样"} {
		if counts[term] == 0 {
			t.Fatalf("tokenizer dropped %q: %v", term, counts)
		}
	}
	if counts["报警"] != 0 {
		t.Fatalf("synonym was not normalised: %v", counts)
	}
	if got := tokenize("缺测"); !reflect.DeepEqual(got, map[string]int{"缺测": 1}) {
		t.Fatalf("bigram tokenization: %v", got)
	}
	if got := tokenize("测"); !reflect.DeepEqual(got, map[string]int{"测": 1}) {
		t.Fatalf("single-character tokenization: %v", got)
	}
}
