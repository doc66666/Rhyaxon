// Temporary overlay for PR #17. Reuse the real simulator process from
// probe_test.go until that package lands on the integration branch.
package devices_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/learning"
)

func TestP4JointHandoff(t *testing.T) {
	s := start(t)
	s.clock = time.Now()
	s.req.ExpiresAt = s.clock.Add(time.Minute)
	var d bridge.ReadCatalog
	p := s.lab.Owner
	ctx := t.Context()
	store := learning.NewStore(learning.Config{ID: "lab-07", Owner: p.Subject})
	for _, rev := range []string{"1", "2"} {
		_, err := store.Index(ctx, p, learning.IndexSpec{DocID: "guide", Revision: "G" + rev, Path: filepath.Join(s.lab.Dir, "guide-v"+rev+".md"), MakeCurrent: rev == "2"})
		if err != nil {
			t.Fatal(err)
		}
	}
	q := s.lab.ReadRequest("learning.search", s.lab.Query)
	q.ExpiresAt = s.req.ExpiresAt
	revokeGuide, err := d.Mount(bridge.ReadGrant{Principal: p, Provider: q.Provider, Capability: q.Capability, Version: 1}, learning.NewProvider(store))
	if err != nil {
		t.Fatal(err)
	}
	defer revokeGuide()
	revoke, err := d.Mount(bridge.ReadGrant{Principal: p, Provider: s.req.Provider, Capability: "device.read", Version: 1}, s.probe)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	items, err := d.List(ctx, p)
	if err != nil || len(items) != 2 {
		t.Fatal(err, items)
	}
	result, err := d.Propose(ctx, p, q)
	if err != nil || result.Result == nil || len(result.Result.Sources) != 2 {
		t.Fatal(err, result)
	}
	for i, want := range s.lab.ExpectedSources {
		if result.Result.Sources[i].Source != want {
			t.Fatal(result.Result.Sources)
		}
	}
	t.Log(result.Result.Sources[0].Source, result.Result.Sources[1].Source)
	expired := s.req
	expired.ExpiresAt = time.Now().Add(-time.Minute)
	if _, err := d.Propose(ctx, p, expired); !errors.Is(err, c.ErrDenied) || s.calls(t) != 0 {
		t.Fatal(err)
	}
	res, err := d.Propose(ctx, p, s.req)
	if err != nil || res.Result == nil {
		t.Fatal(err)
	}
	var sample c.Reading
	if json.Unmarshal(res.Result.Data, &sample) != nil || sample.SampleID != "S3" || sample.Value == nil || *sample.Value != 29.9 || sample.Revision != 2 || s.calls(t) != 1 {
		t.Fatal(sample)
	}
	t.Log(sample.SampleID, *sample.Value, sample.Unit, sample.Revision)
	s.write(t, "mode", "pause-list")
	done := make(chan error, 1)
	go func() { req := s.req; req.OperationID += "-2"; _, err := d.Propose(ctx, p, req); done <- err }()
	until := time.Now().Add(4 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(s.cmd.Dir, "listed")); err == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("discovery timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}
	revoke()
	s.write(t, "resume", "yes")
	if err := <-done; !errors.Is(err, c.ErrDenied) || s.calls(t) != 1 {
		t.Fatalf("err=%v, count=%d", err, s.calls(t))
	}
	q.OperationID += "-2"
	if got, err := d.Propose(ctx, p, q); err != nil || got.Result == nil || len(got.Result.Sources) != 2 {
		t.Fatal(got, err)
	}
	t.Log("mid-discovery revoke: no extra reads; learning still available")
}
