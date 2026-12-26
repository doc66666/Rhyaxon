package mesh

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestLighthouseProjectRelayOnly(t *testing.T) {
	_, first, stop := startLight(t, false)
	_, backup, _ := startLight(t, false)
	reader := multiLightNode(t, "A/reader", first, backup)
	stranger := multiLightNode(t, "A/other", first)
	var revoked atomic.Bool
	source := newTestNode(t, t.TempDir(), "A/source", "A", echoMuxExecutor{}, func(cfg *Config) {
		cfg.LighthouseFile = first
		cfg.LighthouseBackups = []string{backup}
		cfg.ProjectReader = func(key []byte, ticket string) string {
			if !revoked.Load() && bytes.Equal(key, reader.identity.PublicKey) && (ticket == "" || ticket == "allowed") {
				return reader.identity.Node
			}
			return ""
		}
		cfg.MuxHandler = func(s *Session) { t.Error("entered ordinary handler"); _ = s.Close() }
	})
	awaitLights(t, reader, 2)
	awaitLights(t, source, 2)
	awaitLights(t, stranger, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	// A valid lighthouse membership alone never authorizes this circuit.
	target := source.identity.Node
	key := source.identity.PublicKey
	if _, err := stranger.DialProjectMux(ctx, target, key, nil); !errors.Is(err, c.ErrDenied) {
		t.Fatal("unexpected reader", err)
	}
	if _, err := reader.DialMux(ctx, target); !errors.Is(err, c.ErrDenied) {
		t.Fatal("unpaired regular session", err)
	}
	if _, err := reader.DialProjectMux(ctx, "B/foreign", key, nil); !errors.Is(err, c.ErrDenied) {
		t.Fatal("cross-user relay", err)
	}
	if _, err := reader.DialProjectMux(ctx, target, key, []string{stranger.Addr()}); !errors.Is(err, c.ErrDenied) {
		t.Fatal("wrong pinned key fell through to relay", err)
	}
	if source.WANStatus().RelayStreams != 0 {
		t.Fatal("unauthorized relay established")
	}
	// Closed loopback listener mimics an old TCP candidate. The second
	// handshake after losing the primary has no inbound address at all.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	open := func(addrs ...string) *Session {
		s, err := reader.DialProjectMux(ctx, target, key, addrs)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if !s.Relayed() || !s.State().ReadOnly {
			t.Fatal("missing restricted relay")
		}
		return s
	}
	p := c.Principal{Node: reader.identity.Node, Subject: "A", Audience: "owner", TaskID: "project"}
	r := peersRequest(p, time.Now().Add(time.Minute))
	r.To, r.Provider, r.GrantRef, r.Capability = target, "host", "allowed", "project.chunk"
	s := open(addr)
	check := func(s *Session) {
		if _, err := s.Send(ctx, p, r); err != nil {
			t.Fatal(err)
		}
		bad := r
		bad.Provider = "other"
		if _, err := s.Send(ctx, p, bad); !errors.Is(err, c.ErrDenied) {
			t.Fatal("wrong provider", err)
		}
		bad = r
		bad.GrantRef = "another-ticket"
		if _, err := s.Send(ctx, p, bad); !errors.Is(err, c.ErrDenied) {
			t.Fatal("wrong ticket", err)
		}
		bad = r
		bad.Capability = "share.list"
		if _, err := s.Send(ctx, p, bad); !errors.Is(err, c.ErrDenied) {
			t.Fatal("directory access", err)
		}
		if _, err := s.Query(ctx, p, r.Operation()); !errors.Is(err, c.ErrDenied) {
			t.Fatal("receipt access", err)
		}
	}
	check(s)
	if reader.WANStatus().Lighthouses[0].RelayStreams != 1 {
		t.Fatal("not on first service")
	}
	stop()
	awaitLights(t, reader, 1)
	awaitLights(t, source, 1)
	s = open()
	check(s)
	for _, n := range []*Node{reader, source} {
		w := n.WANStatus()
		if w.Lighthouses[1].RelayStreams != 1 || w.SyncAttempts != 0 || len(w.relays) != 0 || len(n.TrustedPeers()) != 0 {
			t.Fatal("leaked route, punch or trust", w)
		}
	}
	revoked.Store(true)
	if _, err := s.Send(ctx, p, r); !errors.Is(err, c.ErrDenied) {
		t.Fatal("cached session after revocation", err)
	}
	if _, err := reader.DialProjectMux(ctx, target, key, nil); !errors.Is(err, c.ErrDenied) {
		t.Fatal("reopened after revocation", err)
	}
}
