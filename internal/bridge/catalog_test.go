package bridge_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

func readFixture(t *testing.T) (bridge.ReadGrant, *ct.ReadProvider, c.Request) {
	l := ct.Load(t)
	r := l.ReadRequest("device.read", c.DeviceQuery{Device: l.Reading.Device})
	r.ExpiresAt = time.Now().Add(time.Minute)
	raw, _ := json.Marshal(l.Reading)
	probe := &ct.ReadProvider{Item: l.Capability(r.Capability), Owner: l.Owner, Reply: c.Result{Data: raw}}
	g := bridge.ReadGrant{Principal: l.Owner, Provider: r.Provider, Capability: r.Capability, Version: 1, ExpiresAt: r.ExpiresAt}
	return g, probe, r
}

func TestReadCatalogRejectsSensitiveResults(t *testing.T) {
	g, p, r := readFixture(t)
	var d bridge.ReadCatalog
	revoke, err := d.Mount(g, p)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	dummy := strings.Repeat("x", 32)
	for _, result := range []c.Result{
		{Summary: "Bearer " + dummy},
		{Sources: []c.Citation{{Excerpt: "Bearer " + dummy}}},
		{Data: json.RawMessage(`{"client_secret":"` + dummy + `"}`)},
	} {
		p.Reply = result
		got, err := d.Propose(t.Context(), g.Principal, r)
		if !errors.Is(err, c.ErrDenied) || got != (c.Proposal{}) {
			t.Fatal("sensitive result returned", err)
		}
	}
}

func TestReadCatalogGrants(t *testing.T) {
	g, probe, r := readFixture(t)
	ctx := t.Context()
	var d bridge.ReadCatalog
	deny := func(p c.Principal, r c.Request, reason error) {
		t.Helper()
		got, err := d.Propose(ctx, p, r)
		if !errors.Is(err, reason) || got != (c.Proposal{}) {
			t.Fatalf("want empty failure %v, got %+v %v", reason, got, err)
		}
	}
	deny(g.Principal, r, c.ErrDenied)
	revoke, err := d.Mount(g, probe)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	if _, err := d.Mount(g, probe); !errors.Is(err, c.ErrConflict) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		edit func(*c.Request)
		want error
	}{
		{func(r *c.Request) { r.ExpiresAt = time.Now().Add(-time.Minute) }, c.ErrDenied},
		{func(r *c.Request) { r.ExpiresAt = time.Time{} }, c.ErrDenied},
		{func(r *c.Request) { r.OperationID = "" }, c.ErrInvalid},
		{func(r *c.Request) { r.StepID = "" }, c.ErrInvalid},
		{func(r *c.Request) { r.PlanVersion = 0 }, c.ErrInvalid},
		{func(r *c.Request) { r.To = "elsewhere" }, c.ErrDenied},
		{func(r *c.Request) { r.TaskID = "other" }, c.ErrDenied},
		{func(r *c.Request) { r.Arguments = json.RawMessage("null") }, c.ErrInvalid},
		{func(r *c.Request) { r.Artifact = &c.Artifact{} }, c.ErrInvalid},
		{func(r *c.Request) { r.ProtocolVersion++ }, c.ErrUnsupported},
		{func(r *c.Request) { r.CapabilityVersion++ }, c.ErrDenied},
	} {
		q := r
		tc.edit(&q)
		deny(g.Principal, q, tc.want)
	}
	viewer := g
	viewer.Principal.Subject = "member"
	viewer.Principal.Audience = "member"
	viewer.ViewOnly = true
	probe.Viewer = viewer.Principal
	deny(viewer.Principal, r, c.ErrDenied)
	if items, err := d.List(ctx, viewer.Principal); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	unview, err := d.Mount(viewer, probe)
	if err != nil {
		t.Fatal(err)
	}
	defer unview()
	if items, err := d.List(ctx, viewer.Principal); err != nil || len(items) != 1 || !items[0].ViewOnly || items[0].ExpiresAt == nil || !items[0].ExpiresAt.Equal(g.ExpiresAt) {
		t.Fatal(items, err)
	}
	deny(viewer.Principal, r, c.ErrDenied)
	probe.Item.ViewOnly = true
	deny(g.Principal, r, c.ErrDenied)
	probe.Item.ViewOnly = false
	probe.Item.Online = false
	deny(g.Principal, r, c.ErrOffline)
	probe.Item.Online = true
	probe.Item.Kind = "write"
	deny(g.Principal, r, c.ErrDenied)
	probe.Item.Kind = "read"
	expired := time.Now().Add(-time.Minute)
	probe.Item.ExpiresAt = &expired
	deny(g.Principal, r, c.ErrDenied)
	if items, _ := d.List(ctx, g.Principal); len(items) != 0 {
		t.Fatal(items)
	}
	probe.Item.ExpiresAt = nil
	if probe.Calls.Load() != 0 {
		t.Fatal("disallowed read reached driver")
	}
	result, err := d.Propose(ctx, g.Principal, r)
	if err != nil || result.Result == nil || result.Pending != nil || probe.Calls.Load() != 1 {
		t.Fatal(result, err)
	}
	revoke()
	deny(g.Principal, r, c.ErrDenied)
}

type heldProvider struct {
	*ct.ReadProvider
	entered   chan struct{}
	release   chan struct{}
	cancelled atomic.Bool
}

func (p *heldProvider) Invoke(ctx context.Context, _ c.Principal, _ c.Request) (c.Result, error) {
	close(p.entered)
	select {
	case <-ctx.Done():
		p.cancelled.Store(true)
	case <-p.release:
	}
	// Simulate a late success, even after cancellation.
	return c.Result{Summary: "stale"}, nil
}

func TestReadCatalogRevokeDuringCall(t *testing.T) {
	for _, which := range []string{"host", "provider", "caller"} {
		t.Run(which, func(t *testing.T) {
			g, probe, r := readFixture(t)
			var d bridge.ReadCatalog
			p := &heldProvider{ReadProvider: probe, entered: make(chan struct{}), release: make(chan struct{})}
			revoke, err := d.Mount(g, p)
			if err != nil {
				t.Fatal(err)
			}
			defer revoke()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				got, err := d.Propose(ctx, g.Principal, r)
				if got != (c.Proposal{}) {
					err = errors.New("returned stale result")
				}
				done <- err
			}()
			select {
			case <-ctx.Done():
				t.Fatal("no invocation")
			case <-p.entered:
			}
			want := c.ErrDenied
			switch which {
			case "host":
				revoke()
				restore, err := d.Mount(g, probe)
				if err != nil {
					t.Fatal(err)
				}
				defer restore()
				revoke()
				if _, err := d.Propose(ctx, g.Principal, r); err != nil {
					t.Fatal("stale removal affected new provider", err)
				}
			case "provider":
				probe.Revoked.Store(true)
				close(p.release)
			case "caller":
				cancel()
				want = context.Canceled
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) {
					t.Fatal(err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("stalled while revoking")
			}
			if which == "host" && !p.cancelled.Load() {
				t.Fatal("driver not interrupted")
			}
		})
	}
}
