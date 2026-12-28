package main

import (
	"context"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
)

type windowWire struct {
	link
	pins map[string]string
}

func (w windowWire) ownerEpochs() map[string]string { return w.pins }

func TestWindowRequestRequiresCurrentPairAndLocalSelection(t *testing.T) {
	ctx := context.Background()
	wire := windowWire{pins: map[string]string{"B": "epoch1", "C": "epoch2"}}
	s := &station{host: &bridge.Host{Node: "A"}, link: wire}
	s.desk.state.Allow = map[string]string{"B": "epoch1"}
	req := deskRequest{Action: "window", ID: "first"}
	if _, err := s.serveDesk(ctx, "C", req); err == nil {
		t.Fatal("unapproved device")
	}
	if _, err := s.serveDesk(ctx, "B", req); err != nil {
		t.Fatal(err)
	}
	if len(s.host.List("B")) != 0 {
		t.Fatal("request alone must not publish")
	}
	if _, err := s.serveDesk(ctx, "B", deskRequest{Action: "windowAllow", ID: "first"}); err == nil {
		t.Fatal("remote cannot accept")
	}
	if _, err := s.acceptWindow(ctx, "B", "wrong", true); err == nil {
		t.Fatal("wrong request")
	}
	if _, err := s.acceptWindow(ctx, "B", "first", true); err != nil {
		t.Fatal(err)
	}
	if len(s.host.List("B")) != 1 {
		t.Fatal("no grant")
	}
	if _, err := s.serveDesk(ctx, "B", deskRequest{Action: "windowStop", ID: "old"}); err != nil || len(s.host.List("B")) != 1 {
		t.Fatal("stale stop affected current grant")
	}
	if _, err := s.serveDesk(ctx, "B", deskRequest{Action: "windowStop", ID: "first"}); err != nil || len(s.host.List("B")) != 0 {
		t.Fatal("stop must revoke")
	}
	if _, err := s.serveDesk(ctx, "B", req); err != nil {
		t.Fatal(err)
	}
	wire.pins["B"] = "epoch3"
	if _, err := s.acceptWindow(ctx, "B", "first", true); err == nil {
		t.Fatal("revived after re-pairing")
	}
}
