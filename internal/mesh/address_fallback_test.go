package mesh

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestStalledAddressLeavesTimeForPairedPeer(t *testing.T) {
	// TCP accepts the connection but never completes a TLS handshake.
	slow, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Close()
	a := newTestNode(t, t.TempDir(), "A/laptop", "A", nil, func(cfg *Config) { cfg.ProbeTimeout = defaultProbeTimeout })
	b := newTestNode(t, t.TempDir(), "A/workstation", "A", nil, func(cfg *Config) {
		cfg.ListenAddr = freeTCPAddr(t)
		cfg.AdvertiseAddresses = []string{slow.Addr().String(), cfg.ListenAddr}
		cfg.MuxHandler = keepSession
	})
	pairTestNodes(t, a, b)
	rec, err := b.AddressRecord(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ApplyAddressRecord(rec); err != nil {
		t.Fatal(err)
	}
	p := c.Principal{Subject: "A", Node: "A/laptop", Audience: "owner", TaskID: "task"}
	result, err := a.Provider().Invoke(t.Context(), p, peersRequest(p, time.Now().Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	var peers []c.VisiblePeer
	if err := json.Unmarshal(result.Data, &peers); err != nil || len(peers) != 1 || !peers[0].Online {
		t.Errorf("expected an online peer, got %s (err=%v)", result.Data, err)
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if _, err := a.DialMux(canceled, b.identity.Node); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled dial: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), defaultProbeTimeout)
	defer cancel()
	sess, err := a.DialMux(ctx, b.identity.Node)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if sess.PeerNode() != b.identity.Node {
		t.Fatal(sess.PeerNode())
	}
}
