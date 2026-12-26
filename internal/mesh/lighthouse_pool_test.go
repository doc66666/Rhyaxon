package mesh

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	yamux "github.com/libp2p/go-yamux/v5"
)

// The control reply can queue behind the client's own file on the shared
// TCP connection. Reproduce that queue without slowing other tests or hosts.
func TestLighthousePoolDelayedRenewal(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	client, err := yamux.Client(a, lightMux(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := yamux.Server(b, lightMux(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	w := &publicNet{node: &Node{}}
	l := &lightClient{w: w, link: client, routes: map[string]pathObservation{"worker": {at: time.Now()}}}
	w.lights = []*lightClient{l, {}}
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); l.renew(ctx, client) }()
	defer func() { cancel(); <-done }()
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	st, err := server.AcceptStream()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var op [1]byte
	if _, err = io.ReadFull(st, op[:]); err != nil || op[0] != lightRenew {
		t.Fatal("no renewal", err)
	}
	// Model a verified relay read while the renewal response is queued.
	time.Sleep(time.Second)
	w.mu.Lock()
	l.routes["worker"] = pathObservation{at: time.Now()}
	w.mu.Unlock()
	time.Sleep(1250 * time.Millisecond)
	if _, err = st.Write([]byte{lightOK}); err != nil {
		t.Fatal("delayed renewal disrupted an active transfer", err)
	}
	lightAwait(t, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.stats.Renewals == 1 && w.stats.LateRenewals == 1 && !client.IsClosed()
	})
}

func multiLightNode(t *testing.T, name string, files ...string) *Node {
	t.Helper()
	return newTestNode(t, t.TempDir(), name, "A", nil, func(cfg *Config) {
		cfg.LighthouseFile = files[0]
		cfg.LighthouseBackups = files[1:]
		cfg.MuxHandler = soakMuxHandler
		cfg.RPCTimeout = 3 * time.Second
	})
}

func awaitLights(t *testing.T, n *Node, count int) {
	t.Helper()
	lightAwait(t, func() bool {
		s := n.WANStatus()
		total := 0
		for _, l := range s.Lighthouses {
			if l.Reserved {
				total++
			}
		}
		return total == count && s.Reserved == (count > 0)
	})
}

func TestLighthousePoolCommonBackupAndRevocation(t *testing.T) {
	_, x, _ := startLight(t, false)
	_, y, _ := startLight(t, false)
	_, shared, _ := startLight(t, false)
	a, b := multiLightNode(t, "A/a", x, shared), multiLightNode(t, "A/b", y, shared)
	pairTestNodes(t, a, b)
	awaitLights(t, a, 2)
	awaitLights(t, b, 2)
	m := dialMuxTest(t, a, b)
	if !m.Relayed() || a.WANStatus().Lighthouses[1].RelayStreams != 1 {
		t.Fatal("did not find common service")
	}
	if err := soakHeartbeat(t.Context(), m, a.identity.Node, b.identity.Node, 1); err != nil {
		t.Fatal(err)
	}
	if err := b.RevokePeer(a.identity.Node); err != nil {
		t.Fatal(err)
	}
	lightAwait(t, func() bool { return m.State().Closed })
	if a.probe(t.Context(), a.TrustedPeers()[0]) {
		t.Fatal("backup admitted revoked peer")
	}
}

func TestLighthousePoolAutoSwitchAndStickyRecovery(t *testing.T) {
	_, primary, cut := startLight(t, false)
	_, backup, cutBackup := startLight(t, false)
	a, b := multiLightNode(t, "A/a", primary, backup), multiLightNode(t, "A/b", primary, backup)
	pairTestNodes(t, a, b)
	awaitLights(t, a, 2)
	awaitLights(t, b, 2)
	peer := a.TrustedPeers()[0]
	if !a.probe(t.Context(), peer) {
		t.Fatal("initial relay")
	}
	initial := a.WANStatus().Lighthouses[0].RelayStreams
	if initial != 1 {
		t.Fatal("initial preference")
	}
	cut()
	// No application request during the outage. The transport rechecks
	// recent peers on the other reservation by itself.
	lightAwait(t, func() bool { return a.WANStatus().RelaySwitches == 1 && a.relayRoute(peer) })
	awaitLights(t, a, 1)
	awaitLights(t, b, 1)
	cfg, err := readLight(primary)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- ServeLighthouse(ctx, filepath.Dir(primary), cfg.Address, false) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	awaitLights(t, a, 2)
	awaitLights(t, b, 2)
	if !a.probe(t.Context(), peer) || a.WANStatus().Lighthouses[0].RelayStreams != initial {
		t.Fatal("healthy backup displaced by recovery")
	}
	cutBackup()
	lightAwait(t, func() bool { return a.WANStatus().RelaySwitches == 2 && a.relayRoute(peer) })
	if !a.probe(t.Context(), peer) || a.WANStatus().Lighthouses[0].RelayStreams <= initial {
		t.Fatal("could not switch back")
	}
	stop()
	awaitLights(t, a, 0)
	deadline, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
	defer cancel()
	if _, err = a.openPeerStream(deadline, peer, streamRPC); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wrong all-offline result: %v", err)
	}
}

func TestLighthousePoolAlternateUDPObservation(t *testing.T) {
	_, tcp, _ := startLight(t, false)
	_, udp, _ := startLight(t, true)
	a, b := multiLightNode(t, "A/a", tcp, udp), multiLightNode(t, "A/b", tcp, udp)
	pairTestNodes(t, a, b)
	awaitLights(t, a, 2)
	awaitLights(t, b, 2)
	lightAwait(t, func() bool { return a.WANStatus().Observed && b.WANStatus().Observed })
	m := dialMuxTest(t, a, b)
	if !m.Relayed() {
		t.Fatal("expected initial TCP relay")
	}
	lightAwait(t, func() bool { return a.HasDirectPath(b.identity.Node) && b.HasDirectPath(a.identity.Node) })
	s := a.WANStatus()
	if s.Lighthouses[0].RelayStreams != 1 || s.Lighthouses[1].RelayStreams != 0 || s.SyncAttempts == 0 {
		t.Fatal("mirrored payload", s.Lighthouses)
	}
	if dialMuxTest(t, a, b).Relayed() {
		t.Fatal("no direct upgrade")
	}
}

func TestLighthousePoolDuplicateConfiguration(t *testing.T) {
	h, file, _ := startLight(t, false)
	n, err := NewNode(Config{Dir: t.TempDir(), ListenAddr: "127.0.0.1:0", Node: "A/a", Subject: "A", LighthouseFile: file, LighthouseBackups: []string{file}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err = n.Start(); !errors.Is(err, c.ErrInvalid) {
		t.Fatal("duplicate endpoint", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.members) != 0 {
		t.Fatal("partially started duplicate registration")
	}
}
