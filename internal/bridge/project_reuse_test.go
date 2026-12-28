package bridge

import (
	"context"
	"slices"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestProjectReuseScope(t *testing.T) {
	v := &live{Share: Share{Project: true, Kind: "plan", Peer: "boss", Expires: time.Now().Add(time.Minute)}, bound: "a", cache: &ProjectCache{},
		workers: map[string]TextWorker{"build": {Start: func(context.Context, string, TextWork, func(string, *Share, error)) error { return nil }}},
		turns:   map[string]*turn{"one": {step: "build", receipt: c.Receipt{Status: c.Committed}}}}
	h := &Host{live: map[string]*live{"token": v}}
	v.cache.Remember("test.js", "old")
	v.cache.Remember("test.js", "updated")
	if h.List("boss")[0].Reuse != nil || h.listShares("boss", "b")[0].Reuse != nil || len(h.listShares("peer", "a")) != 0 || h.listShares("", "a")[0].Reuse != nil {
		t.Fatal("reuse outside grant")
	}
	r := h.listShares("boss", "a")[0].Reuse
	if r == nil || !slices.Equal(r.Steps, []string{"build"}) || !slices.Equal(r.Files, []string{ProjectCacheKey("test.js", "updated")}) {
		t.Fatal(r)
	}
	v.turns["one"].receipt.Status = c.Cancelled
	if len(h.listShares("boss", "a")[0].Reuse.Steps) != 0 {
		t.Fatal("cancelled lane")
	}
}
