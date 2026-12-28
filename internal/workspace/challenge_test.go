package workspace

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCheckBatchCancelsAndJoins(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var ran, done atomic.Int32
	both := make(chan struct{})
	want := errors.New("snapshot failed")
	err := CheckBatch(ctx, 6, func(ctx context.Context, i int) error {
		defer done.Add(1)
		if ran.Add(1) == 2 {
			close(both)
		}
		<-both
		if i == 0 {
			return want
		}
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, want) || ran.Load() != 2 || done.Load() != 2 {
		t.Fatal(err, ran.Load(), done.Load())
	}
	cancel()
	if got := CheckBatch(ctx, 2, func(context.Context, int) error { t.Fatal("job started after cancellation"); return nil }); !errors.Is(got, context.Canceled) {
		t.Fatal(got)
	}
}

func TestChallengeDistinguishesGreenSuiteFromEffectiveSuite(t *testing.T) {
	mods := []string{"check", "domain", "ticket"}
	impl := map[string]string{
		"check": `package check
 import "strings"
 func Valid(s string)bool{return strings.HasPrefix(s,"ok-")}
 `,
		"domain": "package domain",
		"ticket": "package ticket",
	}
	weak := `package acceptance
 import ("testing";"project.local/check")
 func TestPositive(t *testing.T){if !check.Valid("ok-1"){t.Fatal("positive")}}
 `
	for _, extra := range []string{"", `func TestNearMiss(t *testing.T){if check.Valid("xok-1"){t.Fatal("infix")}}`} {
		snap, err := Probe(mods, impl, weak+extra)
		if err != nil {
			t.Fatal(err)
		}
		hashes := maps.Clone(snap.Tests)
		v, err := snap.Run(t.Context())
		if err != nil || !v.Passed() {
			t.Fatal(err, v)
		}
		altered := *v
		altered.Digest = "other"
		if _, err := snap.Challenge(t.Context(), &altered); err == nil {
			t.Fatal("accepted evidence from a different snapshot")
		}
		report, err := snap.Challenge(t.Context(), v)
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Killed)+len(report.Survived) != 1 || len(report.Inconclusive) > 0 || report.Truncated || (extra == "") != (len(report.Survived) == 1) {
			t.Fatal("wrong classification", report)
		}
		if !maps.Equal(hashes, snap.Tests) || !strings.Contains(string(snap.src["check/stub.go"]), "HasPrefix") {
			t.Fatal("changed originals")
		}
	}
}

func TestSlicePrefixOnlyChangesMatchingConstantPredicates(t *testing.T) {
	src := `package domain
	const p = "abc"
	func allowed(s, k string) bool {
		return s[:len(p)] == p || "abc" != (s[:len("abc")]) ||
			s[1:len(p)] == p || s[:len("xyz")] == p || s[:len("")] == "" ||
			s[:len(k)] == k || get()[:len(p)] == p || s[:len(p):len(p)] == p
	}
	func shadow(s, p string) bool { return s[:len(p)] == p }
	func renamed(s string, len func(string) int) bool { return s[:len(p)] == p }`
	s := GoSnapshot{names: []string{"domain/file.go"}, src: map[string][]byte{"domain/file.go": []byte(src)}}
	old, _ := s.versionedPlan(0)
	got := s.mutations()
	if len(old) != 0 || len(got) != 2 || !strings.HasPrefix(got[0].replacement, "(func") || !strings.HasPrefix(got[1].replacement, "(!func") {
		t.Fatal(old, got)
	}
	if _, err := s.ReplayChallenge(t.Context(), nil, CurrentProbeVersion+1); err == nil {
		t.Fatal("accepted unknown version")
	}
}

func TestSlicePrefixChallengeUsesRealNegativeCases(t *testing.T) {
	snap, err := Probe([]string{"check", "domain", "ticket"}, map[string]string{
		"check": `package check
		const key = "ok-"
		func Valid(s string) bool { return len(s)>=len(key) && s[:len(key)]==key }
		func Invalid(s string) bool { return len(s)<len("ok-") || s[:len("ok-")]!="ok-" }`,
		"domain": "package domain", "ticket": "package ticket",
	}, `package acceptance
	import ("testing";"project.local/check")
	func TestPositive(t *testing.T) { if !check.Valid("ok-1") || check.Invalid("ok-1"){ t.Fatal() } }
	func TestNearMiss(t *testing.T) { if check.Valid("xok-1"){t.Fatal()} }`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := snap.Run(t.Context())
	if err != nil || !v.Passed() {
		t.Fatal(err, v)
	}
	old, err := snap.ReplayChallenge(t.Context(), v, 0)
	if err != nil || len(old.Killed)+len(old.Survived)+len(old.Inconclusive) != 0 {
		t.Fatal(err, old)
	}
	report, err := snap.Challenge(t.Context(), v)
	if err != nil || report.ProbeVersion != CurrentProbeVersion || len(report.Killed) != 1 || report.DetectedBy[report.Killed[0]] != "TestNearMiss" || len(report.Survived) != 1 || len(report.Inconclusive) > 0 {
		t.Fatal(err, report)
	}
}

func TestIndexedKeyIsChallengedWithInversion(t *testing.T) {
	source := `package domain
	type Job struct{ID,Route int}
	func same(a,b Job)bool{return a.ID==b.ID&&a.Route==b.Route}
	func retry(cache map[int]Job, req Job)bool{
	  if record,ok:=cache[req.ID];ok{return same(record,req)}
	  return false
	}`
	s := GoSnapshot{names: []string{"domain/lib.go"}, src: map[string][]byte{"domain/lib.go": []byte(source)}}
	c := s.mutations()
	if len(c) != 2 || c[0].replacement != "!=" || source[c[0].start:c[0].end] != "==" || c[1].replacement != "true" {
		t.Fatal(c)
	}
}

func TestMutationsAreSinglePredicateChanges(t *testing.T) {
	source := `package domain
 type Row struct{ X,Y int; OriginalCents, PaidCents, RefundedCents int64 }
 func match(a,b Row)bool{return a.X==b.X && (a.Y==b.Y)}
 func changed(a,b Row)bool{return a.X!=b.X || a.Y!=b.Y}
 func refund(r *Row){r.RefundedCents=r.PaidCents}
 `
	s := GoSnapshot{names: []string{"domain/lib.go", SuitePath}, src: map[string][]byte{"domain/lib.go": []byte(source), SuitePath: []byte(source)}}
	candidates := s.mutations()
	if len(candidates) != 5 {
		t.Fatal(candidates)
	}
	got := map[string]int{}
	for _, c := range candidates {
		if c.name != "domain/lib.go" {
			t.Fatal("changed frozen test")
		}
		got[c.replacement]++
	}
	if !maps.Equal(got, map[string]int{"true": 2, "false": 2, "OriginalCents": 1}) {
		t.Fatal(got)
	}
}

func TestOrderingProbeNeedsBothDirectionsAndSameTotalKey(t *testing.T) {
	const source = `package domain
	type Row struct{ Cost, Rank int }
	func prior(x,y Row) bool { if x.Cost != y.Cost { return x.Cost < y.Cost }; return x.Rank < y.Rank }
	func same(a,b Row) bool { return a.Cost == b.Cost && !prior(a,b) && !prior(b,a) }
	func Earlier(a,b Row) bool { return prior(a,b) }
	`
	for _, tc := range []struct{ name, old, new, want string }{
		{"ascending", "", "", ">"},
		{"descending", "x.Cost < y.Cost", "x.Cost > y.Cost", "<"},
		{"symmetric calls only", "return prior(a,b)", "return same(a,b)", "!="},
		{"nan", "Rank int", "Rank float64", "true"},
		{"pointer", "Row)", "*Row)", "true"},
		{"different order", "x.Cost < y.Cost", "x.Rank < y.Rank", "true"},
		{"different guard", "x.Cost != y.Cost", "x.Rank != y.Rank", "true"},
		{"same direction", "prior(b,a)", "prior(a,b)", "true"},
		{"setup", "if x.Cost", "x.Cost++; if x.Cost", "true"},
		{"shadow", "type Row", "type int float64; type Row", "true"},
		{"shared helper", "func Earlier", "func again(a,b Row) bool { return a.Cost == b.Cost && !prior(a,b) && !prior(b,a) }; func Earlier", ">"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.ReplaceAll(source, tc.old, tc.new)
			snap := GoSnapshot{names: []string{"domain/lib.go"}, src: map[string][]byte{"domain/lib.go": []byte(body)}}
			got, replaced := snap.mutationPlan()
			if (len(replaced) > 0) != (tc.want != "true") {
				t.Fatal("historical controls", replaced)
			}
			if len(got) != 1 || got[0].replacement != tc.want {
				t.Fatal(got)
			}
			orig := body[got[0].start:got[0].end]
			if orig != map[string]string{"true": "a.Cost == b.Cost", ">": "<", "<": ">", "!=": "=="}[tc.want] {
				t.Fatal("wrong mutation site", orig)
			}
		})
	}
}

func TestStringPredicatesIdentifyFieldsWithoutDisclosingLiterals(t *testing.T) {
	const src = `package rules
import "strings"
func valid(x struct{ Sender, Receiver string }, name string) bool {
	return strings.HasPrefix(x.Sender,"private-a") || strings.HasPrefix(x.Receiver,"private-b") || strings.HasSuffix(name,"private-c")
}`
	s := GoSnapshot{names: []string{"rules/filter.go"}, src: map[string][]byte{"rules/filter.go": []byte(src)}}
	old, _ := s.versionedPlan(1)
	now := s.mutations()
	if len(old) != 3 || len(now) != 3 {
		t.Fatal(old, now)
	}
	for i, field := range []string{"Sender", "Receiver", "name"} {
		if !strings.HasPrefix(now[i].label, old[i].label) || strings.Contains(old[i].label, field) || !strings.HasSuffix(now[i].label, " "+field) || strings.Contains(now[i].label, "private-") {
			t.Fatal(i, old, now)
		}
		now[i].label = old[i].label
		if old[i] != now[i] {
			t.Fatal("mutation changed")
		}
	}
}

func TestStringPredicateLabelsPreserveConvertedIdentifiers(t *testing.T) {
	const src = `package rules
import "strings"
func valid(r struct{ ID Key }, code Key) bool {
	return strings.HasPrefix(string(r.ID),"private-a") || strings.HasSuffix(string((code)),"private-b") || strings.HasPrefix(normalize(code),"private-c")
}`
	s := GoSnapshot{names: []string{"rules/filter.go"}, src: map[string][]byte{"rules/filter.go": []byte(src)}}
	prev, _ := s.versionedPlan(2)
	now := s.mutations()
	if len(prev) != 3 || len(now) != 3 || prev[2] != now[2] {
		t.Fatal(prev, now)
	}
	for i, field := range []string{"ID", "code"} {
		if strings.Contains(prev[i].label, field) || !strings.HasSuffix(now[i].label, " "+field) || strings.Contains(now[i].label, "private-") {
			t.Fatal(prev, now)
		}
		now[i].label = prev[i].label
		if now[i] != prev[i] {
			t.Fatal("changed the fault", now[i], prev[i])
		}
	}
}
