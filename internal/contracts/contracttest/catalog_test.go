package contracttest_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

func sum(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func TestLearningEvidenceAndExport(t *testing.T) {
	l := ct.Load(t)
	req := l.ReadRequest("learning.search", l.Query)
	provider := &ct.ReadProvider{Item: l.Capability(req.Capability), Owner: l.Owner, Reply: l.SearchResult}
	catalog := ct.ReadCatalog{Provider: provider, Now: func() time.Time { return l.Clock }}
	got, err := catalog.Propose(t.Context(), l.Owner, req)
	if err != nil || got.Pending != nil || got.Result == nil || len(got.Result.Sources) != 2 {
		t.Fatal(got, err)
	}
	for i, s := range got.Result.Sources {
		guide, err := os.ReadFile(filepath.Join(l.Dir, fmt.Sprintf("guide-v%d.md", 2-i)))
		if err != nil {
			t.Fatal(err)
		}
		if s.Source != l.ExpectedSources[i] || sum(guide) != s.SHA256 || s.Excerpt == "" || !bytes.Contains(guide, []byte(s.Excerpt)) {
			t.Fatalf("invalid evidence %+v", s)
		}
	}
	stranger := l.Owner
	stranger.Subject = "stranger"
	denied, err := catalog.Propose(t.Context(), stranger, req)
	if !errors.Is(err, c.ErrDenied) || denied.Result != nil || provider.Calls.Load() != 1 {
		t.Fatal("private evidence leaked")
	}
	a := l.Request.Artifact
	if a.Bytes != int64(len(l.Approved)) || a.SHA256 != sum(l.Approved) || bytes.Contains(l.Approved, []byte("LOCAL_ONLY")) {
		t.Fatal("export must match approved bytes")
	}
}

func TestDeviceViewsAndRevocation(t *testing.T) {
	l := ct.Load(t)
	ctx := t.Context()
	req := l.ReadRequest("device.read", c.DeviceQuery{Device: l.Reading.Device})
	viewer := l.Owner
	viewer.Subject = "member"
	viewer.Audience = "member"
	data, err := json.Marshal(l.Reading)
	if err != nil {
		t.Fatal(err)
	}
	probe := &ct.ReadProvider{Item: l.Capability(req.Capability), Owner: l.Owner, Viewer: viewer, Reply: c.Result{Data: data}}
	catalog := ct.ReadCatalog{Provider: probe, Now: func() time.Time { return l.Clock }}
	got, err := catalog.Propose(ctx, l.Owner, req)
	if err != nil || got.Result == nil {
		t.Fatal(got, err)
	}
	var sample c.Reading
	if err := json.Unmarshal(got.Result.Data, &sample); err != nil || sample.Device != req.Provider || sample.Value == nil || *sample.Value != 29.9 || sample.Source != "simulated" {
		t.Fatal(sample, err)
	}
	if items, err := catalog.List(ctx, viewer); err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	if _, err := catalog.Propose(ctx, viewer, req); !errors.Is(err, c.ErrDenied) {
		t.Fatal("viewer could read")
	}
	if items, err := catalog.List(ctx, c.Principal{}); err != nil || len(items) != 0 {
		t.Fatal("unexpected visibility")
	}
	probe.Item.Online = false
	if _, err := catalog.Propose(ctx, l.Owner, req); !errors.Is(err, c.ErrOffline) {
		t.Fatal(err)
	}
	probe.Item.Online = true
	probe.Revoked.Store(true)
	if _, err := probe.Invoke(ctx, l.Owner, req); !errors.Is(err, c.ErrDenied) {
		t.Fatal("stale invocation")
	}
	if items, _ := catalog.List(ctx, l.Owner); len(items) != 0 || probe.Calls.Load() != 1 {
		t.Fatal("revoked device accessed")
	}
}
