package workspace

import (
	"maps"
	"strings"
	"testing"
)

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
