package learning_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	l "github.com/doc66666/Rhyaxon/internal/learning"
)

type memorySampleSet struct {
	Version      int                `json:"version"`
	AliasVersion int                `json:"aliasVersion"`
	Candidates   []memorySampleCand `json:"candidates"`
	Cases        []memorySampleCase `json:"cases"`
}

type memorySampleCand struct {
	Revision string   `json:"revision"`
	Title    string   `json:"title"`
	Tags     []string `json:"tags"`
	Updated  int64    `json:"updatedUnixNano"`
}

type memorySampleCase struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Text    string   `json:"text"`
	Allowed []string `json:"allowed"`
	Limit   int      `json:"limit"`
	Want    []string `json:"want"`
	MustNot []string `json:"mustNot"`
	First   string   `json:"first"`
	Note    string   `json:"note"`
}

func loadMemorySamples(t *testing.T) (memorySampleSet, map[string]c.MemoryCandidate) {
	t.Helper()
	raw, err := os.ReadFile("testdata/memory_samples.json")
	if err != nil {
		t.Fatalf("read samples: %v", err)
	}
	var set memorySampleSet
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatalf("parse samples: %v", err)
	}
	byRev := make(map[string]c.MemoryCandidate, len(set.Candidates))
	for _, cand := range set.Candidates {
		byRev[cand.Revision] = c.MemoryCandidate{
			Revision:        cand.Revision,
			Title:           cand.Title,
			Tags:            cand.Tags,
			UpdatedUnixNano: cand.Updated,
		}
	}
	return set, byRev
}

func memoryAllowed(t *testing.T, byRev map[string]c.MemoryCandidate, ids []string) []c.MemoryCandidate {
	t.Helper()
	out := make([]c.MemoryCandidate, 0, len(ids))
	for _, id := range ids {
		cand, ok := byRev[id]
		if !ok {
			t.Fatalf("sample refers to unknown candidate %q", id)
		}
		out = append(out, cand)
	}
	return out
}

// TestMemoryRankSamplesS1ToS11 migrates the #9 comparison samples onto the
// v1 contracts. S5/S7 model the host already filtering superseded and
// unauthorized candidates before Rank; the ranker sees only Allowed and must
// never return ids outside it. The host filters themselves are covered by
// internal/bridge/synapse (P4).
func TestMemoryRankSamplesS1ToS11(t *testing.T) {
	set, byRev := loadMemorySamples(t)
	if set.Version != 1 || set.AliasVersion != l.MemoryAliasVersion {
		t.Fatalf("sample version=%d aliasVersion=%d, ranker aliasVersion=%d", set.Version, set.AliasVersion, l.MemoryAliasVersion)
	}
	if len(set.Cases) != 11 {
		t.Fatalf("want 11 cases (S1-S11), got %d", len(set.Cases))
	}
	ranker := l.NewMemoryRanker()
	for _, tc := range set.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			var allowed []c.MemoryCandidate
			if tc.Allowed != nil {
				allowed = memoryAllowed(t, byRev, tc.Allowed)
			}
			got, err := ranker.Rank(t.Context(), c.MemoryQuery{
				Scope: "project/lab-07", Text: tc.Text, Allowed: allowed, Limit: tc.Limit,
			})
			if err != nil {
				t.Fatalf("Rank: %v", err)
			}
			if len(got) > tc.Limit {
				t.Fatalf("returned %d ids, limit %d: %v", len(got), tc.Limit, got)
			}
			allowedIDs := map[string]bool{}
			for _, id := range tc.Allowed {
				allowedIDs[id] = true
			}
			seen := map[string]bool{}
			for _, id := range got {
				if id == "" || !allowedIDs[id] {
					t.Fatalf("returned id %q is not in Allowed", id)
				}
				if seen[id] {
					t.Fatalf("duplicate id %q in result %v", id, got)
				}
				seen[id] = true
			}
			for _, want := range tc.Want {
				if !seen[want] {
					t.Fatalf("missing %q in %v", want, got)
				}
			}
			for _, forbidden := range tc.MustNot {
				if seen[forbidden] {
					t.Fatalf("returned forbidden %q in %v", forbidden, got)
				}
			}
			if tc.First != "" && (len(got) == 0 || got[0] != tc.First) {
				t.Fatalf("first = %v, want %s", got, tc.First)
			}
			if len(tc.Want) == 0 && len(got) != 0 {
				t.Fatalf("want empty result, got %v", got)
			}
		})
	}
}

// flipContext returns context.Canceled after the given number of Err calls so
// the test can trigger cancellation at a specific check inside Rank.
type flipContext struct {
	context.Context
	after int
	calls int
}

func (f *flipContext) Err() error {
	f.calls++
	if f.calls > f.after {
		return context.Canceled
	}
	return nil
}

func TestMemoryRankCancellationAndTimeout(t *testing.T) {
	ranker := l.NewMemoryRanker()
	allowed := make([]c.MemoryCandidate, 0, 80)
	for i := 0; i < 80; i++ {
		allowed = append(allowed, c.MemoryCandidate{
			Revision: fmt.Sprintf("rev-%03d", i), Title: "救援专线预留带宽", Tags: []string{"专线"}, UpdatedUnixNano: int64(i),
		})
	}
	q := c.MemoryQuery{Scope: "project/lab-07", Text: "救援专线预留带宽", Allowed: allowed, Limit: 5}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := ranker.Rank(ctx, q); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("canceled: got=%v err=%v", got, err)
	}
	dctx, dcancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer dcancel()
	if got, err := ranker.Rank(dctx, q); !errors.Is(err, context.DeadlineExceeded) || len(got) != 0 {
		t.Fatalf("expired deadline: got=%v err=%v", got, err)
	}
	// Cancellation during the candidate loop (the periodic check at index 63).
	mid := &flipContext{Context: context.Background(), after: 1}
	if got, err := ranker.Rank(mid, q); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("mid-loop cancel: got=%v err=%v calls=%d", got, err, mid.calls)
	}
	// Cancellation right after the scoring loop (before sorting/returning).
	postLoop := &flipContext{Context: context.Background(), after: 2}
	if got, err := ranker.Rank(postLoop, q); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("post-loop cancel: got=%v err=%v calls=%d", got, err, postLoop.calls)
	}
	// Cancellation after sorting, before the result is returned: still no partial list.
	late := &flipContext{Context: context.Background(), after: 3}
	if got, err := ranker.Rank(late, q); !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Fatalf("late cancel: got=%v err=%v calls=%d", got, err, late.calls)
	}
}

// Ordering: higher score first; equal score -> newer UpdatedUnixNano; equal
// score and time -> Revision ascending. Zero-score candidates never pad output.
func TestMemoryRankOrdering(t *testing.T) {
	ranker := l.NewMemoryRanker()
	allowed := []c.MemoryCandidate{
		{Revision: "rev-b", Title: "救援", Tags: []string{"专线"}, UpdatedUnixNano: 10},
		{Revision: "rev-a", Title: "救援", Tags: []string{"专线"}, UpdatedUnixNano: 10},
		{Revision: "rev-c", Title: "救援", Tags: []string{"专线"}, UpdatedUnixNano: 20},
		{Revision: "rev-d", Title: "救援 救援 救援", Tags: []string{"专线"}, UpdatedUnixNano: 1},
		{Revision: "rev-z", Title: "无关", Tags: []string{"活动"}, UpdatedUnixNano: 999},
	}
	got, err := ranker.Rank(t.Context(), c.MemoryQuery{Scope: "project/p", Text: "救援", Allowed: allowed, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"rev-d", "rev-c", "rev-a", "rev-b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMemoryRankLimitDuplicatesAndInvalidIDs(t *testing.T) {
	ranker := l.NewMemoryRanker()
	cands := []c.MemoryCandidate{
		{Revision: "rev-1", Title: "救援专线预留带宽", UpdatedUnixNano: 3},
		{Revision: "rev-2", Title: "救援专线预留带宽", UpdatedUnixNano: 2},
		{Revision: "rev-3", Title: "救援专线预留带宽", UpdatedUnixNano: 1},
		{Revision: "rev-4", Title: "无关内容", UpdatedUnixNano: 4},
	}
	rank := func(text string, allowed []c.MemoryCandidate, limit int) []string {
		t.Helper()
		got, err := ranker.Rank(t.Context(), c.MemoryQuery{Scope: "project/p", Text: text, Allowed: allowed, Limit: limit})
		if err != nil {
			t.Fatalf("Rank: %v", err)
		}
		return got
	}

	if got := rank("救援专线预留带宽", cands, 2); !reflect.DeepEqual(got, []string{"rev-1", "rev-2"}) {
		t.Fatalf("limit 2: got %v", got)
	}
	// Limit exceeds matches: no padding with an irrelevant candidate.
	if got := rank("救援专线预留带宽", cands, 10); !reflect.DeepEqual(got, []string{"rev-1", "rev-2", "rev-3"}) {
		t.Fatalf("no padding: got %v", got)
	}
	for _, tc := range []struct {
		name    string
		text    string
		allowed []c.MemoryCandidate
		limit   int
	}{
		{"limit 0", "救援专线预留带宽", cands, 0},
		{"negative limit", "救援专线预留带宽", cands, -3},
		{"no candidates", "救援专线预留带宽", nil, 3},
		{"blank text", "   ", cands, 3},
		{"punctuation only", "？！。", cands, 3},
		{"no match", "完全不相关的词", cands, 3},
	} {
		if got := rank(tc.text, tc.allowed, tc.limit); len(got) != 0 {
			t.Fatalf("%s: got %v, want empty success", tc.name, got)
		}
	}

	// Duplicate revisions keep the best-scoring metadata and never repeat.
	dup := []c.MemoryCandidate{cands[0], cands[0], cands[1], {Revision: "rev-1", Title: "无关内容"}, cands[2]}
	if got := rank("救援专线预留带宽", dup, 10); !reflect.DeepEqual(got, []string{"rev-1", "rev-2", "rev-3"}) {
		t.Fatalf("duplicate revisions: got %v", got)
	}
	// A weak first occurrence must not hide a matching duplicate later.
	mixed := []c.MemoryCandidate{
		{Revision: "rev-1", Title: "无关内容", UpdatedUnixNano: 9},
		{Revision: "rev-1", Title: "救援专线预留带宽", UpdatedUnixNano: 1},
		{Revision: "rev-2", Title: "无关内容", UpdatedUnixNano: 8},
	}
	if got := rank("救援专线预留带宽", mixed, 10); !reflect.DeepEqual(got, []string{"rev-1"}) {
		t.Fatalf("weak first duplicate: got %v", got)
	}
	// The stronger duplicate wins ordering against a newer weaker candidate.
	stronger := []c.MemoryCandidate{
		{Revision: "rev-1", Title: "救援", UpdatedUnixNano: 5},
		{Revision: "rev-1", Title: "救援 救援 救援", UpdatedUnixNano: 1},
		{Revision: "rev-2", Title: "救援", UpdatedUnixNano: 10},
	}
	if got := rank("救援", stronger, 10); !reflect.DeepEqual(got, []string{"rev-1", "rev-2"}) {
		t.Fatalf("best duplicate metadata: got %v", got)
	}
	// Limit counts distinct revisions, not duplicate input rows.
	if got := rank("救援专线预留带宽", dup, 1); !reflect.DeepEqual(got, []string{"rev-1"}) {
		t.Fatalf("limit with duplicates: got %v", got)
	}
	// Empty revisions are ignored (never returned as opaque ids).
	withEmpty := append([]c.MemoryCandidate{{Revision: "", Title: "救援专线预留带宽", UpdatedUnixNano: 99}}, cands...)
	if got := rank("救援专线预留带宽", withEmpty, 2); !reflect.DeepEqual(got, []string{"rev-1", "rev-2"}) {
		t.Fatalf("empty revision: got %v", got)
	}
}

func TestMemoryAliasVocabulary(t *testing.T) {
	if l.MemoryAliasVersion != 3 {
		t.Fatalf("alias version = %d, want 3", l.MemoryAliasVersion)
	}
	aliases := l.MemoryAliases()
	want := map[string]string{
		"报警": "告警", "警报": "告警",
		"掉网": "断线", "断网": "断线", "掉线": "断线",
	}
	if len(aliases) != len(want) {
		t.Fatalf("base vocabulary = %v, want exactly %v", aliases, want)
	}
	for k, v := range want {
		if aliases[k] != v {
			t.Fatalf("alias %q = %q, want %q", k, aliases[k], v)
		}
	}
	aliases["报警"] = "篡改"
	if got := l.MemoryAliases()["报警"]; got != "告警" {
		t.Fatalf("MemoryAliases must return a copy, got %q", got)
	}
	// Course-level base aliases apply to query text: 报警 matches 告警.
	ranker := l.NewMemoryRanker()
	allowed := []c.MemoryCandidate{
		{Revision: "rev-alarm", Title: "告警规则", UpdatedUnixNano: 1},
		{Revision: "rev-other", Title: "活动安排", UpdatedUnixNano: 2},
	}
	got, err := ranker.Rank(t.Context(), c.MemoryQuery{Scope: "project/p", Text: "报警", Allowed: allowed, Limit: 5})
	if err != nil || len(got) != 1 || got[0] != "rev-alarm" {
		t.Fatalf("base alias ranking: got %v err %v", got, err)
	}
}

// TestMemoryAliasGeneralWordingOnly locks P4 review 6509136875: business-context
// pairs must not collide in the global table, while general wording still matches.
func TestMemoryAliasGeneralWordingOnly(t *testing.T) {
	ranker := l.NewMemoryRanker()
	rank := func(text, title string) []string {
		t.Helper()
		got, err := ranker.Rank(t.Context(), c.MemoryQuery{
			Scope: "lab", Text: text,
			Allowed: []c.MemoryCandidate{{Revision: "only", Title: title}},
			Limit:   1,
		})
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		return got
	}
	for _, tc := range []struct {
		text, title string
		hit         bool
	}{
		{"普速火车硬卧", "高铁座位", false},
		{"漏报火警", "缺测记录", false},
		{"修改壁纸", "修正读数", false},
		{"掉线了", "断线重连", true},
	} {
		got := rank(tc.text, tc.title)
		if tc.hit && (len(got) != 1 || got[0] != "only") {
			t.Errorf("%q vs %q: got %v, want only", tc.text, tc.title, got)
		}
		if !tc.hit && len(got) != 0 {
			t.Errorf("%q vs %q: got %v, want no match", tc.text, tc.title, got)
		}
	}
}

// TestMemoryProjectTagsCarryBusinessAliases shows the P4-approved channel for
// business-context wording: absent from the global table, supplied as project
// Tags on the candidate. Without Tags the same pair still does not match.
func TestMemoryProjectTagsCarryBusinessAliases(t *testing.T) {
	ranker := l.NewMemoryRanker()
	for _, tc := range []struct {
		text, title string
		tags        []string
	}{
		{"普速火车硬卧", "高铁座位", []string{"火车", "硬卧", "普速"}},
		{"漏报火警", "缺测记录", []string{"漏报", "火警"}},
		{"修改壁纸", "修正读数", []string{"修改", "壁纸"}},
	} {
		rank := func(tags []string) []string {
			t.Helper()
			got, err := ranker.Rank(t.Context(), c.MemoryQuery{
				Scope: "lab", Text: tc.text,
				Allowed: []c.MemoryCandidate{{Revision: "only", Title: tc.title, Tags: tags}},
				Limit:   1,
			})
			if err != nil {
				t.Fatalf("%q: %v", tc.text, err)
			}
			return got
		}
		if got := rank(nil); len(got) != 0 {
			t.Errorf("%q without project Tags: got %v, want no match", tc.text, got)
		}
		if got := rank(tc.tags); len(got) != 1 || got[0] != "only" {
			t.Errorf("%q with project Tags: got %v, want only", tc.text, got)
		}
	}
}

// Project-specific aliases come from the host as redacted Tags; no base-table
// entry is required for them.
func TestMemoryRankTagsForProjectAliases(t *testing.T) {
	ranker := l.NewMemoryRanker()
	allowed := []c.MemoryCandidate{
		{Revision: "rev-proj", Title: "季度报告模板", Tags: []string{"课件别名X"}, UpdatedUnixNano: 1},
		{Revision: "rev-other", Title: "季度报告模板", Tags: []string{"其他"}, UpdatedUnixNano: 2},
	}
	got, err := ranker.Rank(t.Context(), c.MemoryQuery{Scope: "project/p", Text: "课件别名X", Allowed: allowed, Limit: 5})
	if err != nil || len(got) != 1 || got[0] != "rev-proj" {
		t.Fatalf("tag alias: got %v err %v", got, err)
	}
}

// Allowed order and repeated calls must not change the result.
func TestMemoryRankAllowedOrderIndependent(t *testing.T) {
	ranker := l.NewMemoryRanker()
	a := c.MemoryCandidate{Revision: "rev-a", Title: "救援专线", Tags: []string{"带宽"}, UpdatedUnixNano: 10}
	b := c.MemoryCandidate{Revision: "rev-b", Title: "救援专线", Tags: []string{"带宽"}, UpdatedUnixNano: 10}
	d := c.MemoryCandidate{Revision: "rev-c", Title: "救援专线", Tags: []string{"带宽"}, UpdatedUnixNano: 10}
	orders := [][]c.MemoryCandidate{{a, b, d}, {d, a, b}, {b, d, a}}
	for _, allowed := range orders {
		got, err := ranker.Rank(t.Context(), c.MemoryQuery{Scope: "project/p", Text: "救援专线带宽", Allowed: allowed, Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, []string{"rev-a", "rev-b", "rev-c"}) {
			t.Fatalf("allowed order changed result: %v", got)
		}
	}
	again, err := ranker.Rank(t.Context(), c.MemoryQuery{Scope: "project/p", Text: "救援专线带宽", Allowed: orders[0], Limit: 3})
	if err != nil || !reflect.DeepEqual(again, []string{"rev-a", "rev-b", "rev-c"}) {
		t.Fatalf("repeated call changed result: %v err %v", again, err)
	}
}

// Rank must not mutate Allowed or its Tags slices.
func TestMemoryRankDoesNotMutateAllowed(t *testing.T) {
	ranker := l.NewMemoryRanker()
	allowed := []c.MemoryCandidate{
		{Revision: "rev-1", Title: "应急线路", Tags: []string{"保留", "容量"}, UpdatedUnixNano: 1},
		{Revision: "rev-2", Title: "无关", Tags: []string{"其他"}, UpdatedUnixNano: 2},
	}
	before := make([]c.MemoryCandidate, len(allowed))
	for i, cand := range allowed {
		cp := cand
		cp.Tags = append([]string(nil), cand.Tags...)
		before[i] = cp
	}
	got, err := ranker.Rank(t.Context(), c.MemoryQuery{Scope: "project/p", Text: "应急线路保留容量", Allowed: allowed, Limit: 5})
	if err != nil || len(got) != 1 || got[0] != "rev-1" {
		t.Fatalf("got %v err %v", got, err)
	}
	if !reflect.DeepEqual(allowed, before) {
		t.Fatalf("Rank mutated Allowed: %#v", allowed)
	}
}

// Project-specific aliases are carried by candidate Tags; the query using the
// alias terms matches those tags without any base-table entry.
func TestMemoryRankUsesTagsForAliases(t *testing.T) {
	ranker := l.NewMemoryRanker()
	allowed := []c.MemoryCandidate{
		{Revision: "rev-tag", Title: "救援专线预留带宽", Tags: []string{"应急", "线路", "保留", "容量"}, UpdatedUnixNano: 1},
		{Revision: "rev-other", Title: "无关标题", Tags: []string{"活动"}, UpdatedUnixNano: 2},
	}
	got, err := ranker.Rank(t.Context(), c.MemoryQuery{Scope: "project/p", Text: "应急线路保留容量", Allowed: allowed, Limit: 5})
	if err != nil || len(got) != 1 || got[0] != "rev-tag" {
		t.Fatalf("project alias tags: got %v err %v", got, err)
	}
}

// The ranker is stateless; concurrent calls with different queries are safe.
func TestMemoryRankConcurrent(t *testing.T) {
	ranker := l.NewMemoryRanker()
	allowed := []c.MemoryCandidate{
		{Revision: "rev-rail", Title: "救援专线预留带宽", Tags: []string{"专线"}, UpdatedUnixNano: 2},
		{Revision: "rev-blog", Title: "开发博客系统", Tags: []string{"开发"}, UpdatedUnixNano: 1},
	}
	queries := []struct {
		text string
		want string
	}{{"救援专线预留带宽", "rev-rail"}, {"开发博客系统", "rev-blog"}}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			q := queries[i%len(queries)]
			got, err := ranker.Rank(context.Background(), c.MemoryQuery{Scope: "project/p", Text: q.text, Allowed: allowed, Limit: 1})
			if err != nil || len(got) != 1 || got[0] != q.want {
				errs <- fmt.Sprintf("query %q: got %v err %v", q.text, got, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}
