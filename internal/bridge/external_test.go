package bridge_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

func TestExternalBoundary(t *testing.T) {
	l := ct.Load(t)
	p, r := l.Owner, l.Request
	ctx := t.Context()
	var off bridge.External
	if _, err := off.Accept(ctx, p, r); !errors.Is(err, c.ErrDisabled) {
		t.Fatal(err)
	}
	if _, err := off.Lookup(ctx, p, r.Operation()); !errors.Is(err, c.ErrDisabled) {
		t.Fatal(err)
	}
	if _, err := off.Cancel(ctx, p, r.Operation()); !errors.Is(err, c.ErrDisabled) {
		t.Fatal(err)
	}
	var forged c.Principal
	if err := json.Unmarshal([]byte(`{"Subject":"A","Node":"A/workstation","TaskID":"T07","Audience":"owner"}`), &forged); err != nil || forged != (c.Principal{}) {
		t.Fatal("wire-created identity")
	}
	e := ct.NewExecutor(l.Clock)
	a := bridge.NewExternal(r.To, e)
	check := func(p c.Principal, r c.Request, want error) {
		t.Helper()
		if _, err := a.Accept(ctx, p, r); !errors.Is(err, want) {
			t.Fatalf("got %v want %v", err, want)
		}
	}
	check(p, r, c.ErrDenied)
	r.GrantRef = "test-binding-07"
	if err := e.Allow(p, r); err != nil {
		t.Fatal(err)
	}
	check(forged, r, c.ErrDenied)
	wrong := r
	wrong.From = "C"
	check(p, wrong, c.ErrDenied)
	wrong = r
	wrong.To = "C"
	check(p, wrong, c.ErrDenied)
	wrong = r
	wrong.Capability = "shell"
	check(p, wrong, c.ErrUnsupported)
	wrong = r
	wrong.ProtocolVersion++
	check(p, wrong, c.ErrUnsupported)
	wrong = r
	wrong.Artifact = nil
	check(p, wrong, c.ErrInvalid)
	if w, _ := e.Counts(); w != 0 {
		t.Fatal("unexpected execution")
	}
	got, err := a.Accept(ctx, p, r)
	if err != nil || got.Status != c.Committed {
		t.Fatal(got, err)
	}
	got, err = a.Lookup(ctx, p, r.Operation())
	if err != nil || got.Status != c.Committed {
		t.Fatal(got, err)
	}
	got, err = a.Cancel(ctx, p, r.Operation())
	if err != nil || got.Status != c.Committed {
		t.Fatal("cannot undo a committed write")
	}
}
