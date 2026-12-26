package learning

import (
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// TestSearchPassageCurrentAndCompare covers SearchQuery.Passage on the real
// lab guides: the current and comparison queries return the unique matching
// line (so the 10s/missing clause stays visible) instead of a single sentence.
func TestSearchPassageCurrentAndCompare(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := t.Context()

	narrow, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "触发条件"})
	if err != nil || len(narrow) != 1 || narrow[0].Source != "G2/2.1" {
		t.Fatalf("narrow=%+v err=%v", narrow, err)
	}
	if !strings.Contains(narrow[0].Excerpt, "在第二个点触发告警") || strings.Contains(narrow[0].Excerpt, "缺测") {
		t.Fatalf("narrow excerpt should stay at the trigger sentence: %q", narrow[0].Excerpt)
	}
	passage, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "触发条件", Passage: true})
	if err != nil || len(passage) != 1 || passage[0].Source != "G2/2.1" {
		t.Fatalf("passage=%+v err=%v", passage, err)
	}
	full := passage[0].Excerpt
	for _, want := range []string{"每 10 秒采样一次", "达到或超过 30.0", "缺测或时间间隔大于 10 秒时中断连续计数"} {
		if !strings.Contains(full, want) {
			t.Fatalf("passage excerpt missing %q: %q", want, full)
		}
	}
	if len([]rune(full)) > maxExcerptRunes {
		t.Fatalf("passage excerpt too long: %d %q", len([]rune(full)), full)
	}
	if _, err := store.ResolveCitation(ctx, lab.Owner, passage[0]); err != nil {
		t.Fatalf("resolve passage: %v", err)
	}

	// Comparison queries honour Passage for both versions.
	cmp, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Compare: []string{"G1"}, Text: "触发条件", Passage: true})
	if err != nil || len(cmp) != 2 || cmp[0].Source != "G2/2.1" || cmp[1].Source != "G1/2.1" {
		t.Fatalf("compare passage=%+v err=%v", cmp, err)
	}
	if !strings.Contains(cmp[0].Excerpt, "缺测或时间间隔大于 10 秒时中断连续计数") || !strings.Contains(cmp[1].Excerpt, "缺测中断连续计数") {
		t.Fatalf("compare passages lost the missing clause: %q / %q", cmp[0].Excerpt, cmp[1].Excerpt)
	}
	for _, cit := range cmp {
		if _, err := store.ResolveCitation(ctx, lab.Owner, cit); err != nil {
			t.Fatalf("resolve %s: %v", cit.Source, err)
		}
	}
	cmpNarrow, err := store.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Compare: []string{"G1"}, Text: "触发条件"})
	if err != nil || len(cmpNarrow) != 2 {
		t.Fatalf("compare narrow=%+v err=%v", cmpNarrow, err)
	}
	if strings.Contains(cmpNarrow[1].Excerpt, "缺测") {
		t.Fatalf("compare without Passage should stay narrow: %q", cmpNarrow[1].Excerpt)
	}
}

// TestSearchPassageThroughProvider checks the optional passage argument through
// learning.search and the provider schema advertised to the host.
func TestSearchPassageThroughProvider(t *testing.T) {
	store, lab := fixtureStore(t)
	ctx := t.Context()
	provider := NewProvider(store)

	caps, err := provider.List(ctx, lab.Owner)
	if err != nil || len(caps) != 1 || !strings.Contains(string(caps[0].InputSchema), `"passage"`) {
		t.Fatalf("caps=%+v err=%v", caps, err)
	}
	invoke := func(args map[string]any) ([]c.Citation, error) {
		t.Helper()
		req := lab.ReadRequest("learning.search", args)
		req.ExpiresAt = time.Now().Add(time.Minute)
		res, err := provider.Invoke(ctx, lab.Owner, req)
		if err != nil {
			return nil, err
		}
		return res.Sources, nil
	}
	args := map[string]any{"collection": "lab-07", "current": "G2", "text": "触发条件", "passage": true}
	got, err := invoke(args)
	if err != nil || len(got) != 1 || !strings.Contains(got[0].Excerpt, "缺测或时间间隔大于 10 秒时中断连续计数") {
		t.Fatalf("provider passage=%+v err=%v", got, err)
	}
	delete(args, "passage")
	got, err = invoke(args)
	if err != nil || len(got) != 1 || strings.Contains(got[0].Excerpt, "缺测") {
		t.Fatalf("provider narrow=%+v err=%v", got, err)
	}
	bad := map[string]any{"collection": "lab-07", "current": "G2", "text": "触发条件", "passage": "yes"}
	if _, err := invoke(bad); err == nil {
		t.Fatal("non-boolean passage accepted")
	}
	// The strict decoder still rejects unknown fields.
	raw := map[string]any{"collection": "lab-07", "current": "G2", "text": "触发条件", "extra": 1}
	if _, err := invoke(raw); err == nil {
		t.Fatal("unknown argument accepted")
	}
}
