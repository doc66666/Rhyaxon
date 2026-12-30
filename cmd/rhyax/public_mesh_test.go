//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

// A transfer can hold the relay for much longer than a direct upgrade.
func TestLighthousePoolSwitchWithActiveLease(t *testing.T) {
	addr := testLightAddress(t)
	dir := t.TempDir()
	if err := mesh.InitLighthouse(dir, addr); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	stopped := make(chan error, 1)
	go func() { stopped <- mesh.ServeLighthouse(ctx, dir, addr, true) }()
	defer func() {
		cancel()
		if e := <-stopped; e != nil {
			t.Error(e)
		}
	}()
	start := func(name string) *meshLink {
		s := &station{lighthouseFile: filepath.Join(dir, "lighthouse.json"), host: &bridge.Host{Node: name, Owner: "team", Store: streamLog{}}}
		if err := s.connect(t.TempDir(), "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.link.Close() })
		return s.link.(*meshLink)
	}
	a, b := start("team/here"), start("team/there")
	pair := func(l *meshLink, op string, input any) any {
		raw, e := json.Marshal(input)
		if e != nil {
			t.Fatal(e)
		}
		out, e := l.Pair(op, raw)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	pair(a, "complete", pair(b, "accept", pair(a, "invite", nil)))
	wait := func(f func() bool) {
		t.Helper()
		for !f() {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(15 * time.Millisecond):
			}
		}
	}
	wait(func() bool { return a.WANStatus().Observed && b.WANStatus().Observed })
	first, release, err := a.acquire(ctx, "team/there")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if !first.Relayed() {
		t.Fatal("missing initial relay")
	}
	wait(func() bool { return a.HasDirectPath("team/there") })
	second, release2, err := a.acquire(ctx, "team/there")
	if err != nil {
		t.Fatal(err)
	}
	defer release2()
	if second.Relayed() || first.State().Closed {
		t.Fatal("new call missed direct path or old lease interrupted")
	}
	release()
	wait(func() bool { return first.State().Closed })
	if second.State().Closed {
		t.Fatal("old session shutdown closed its replacement")
	}
}

func TestPublicStationReturnFile(t *testing.T) { stationFileCheck(t, "", false, nil) }

func TestLighthouseStationFile(t *testing.T) {
	for _, udp := range []bool{false, true} {
		name := "relay"
		if udp {
			name = "upgrade"
		}
		t.Run(name, func(t *testing.T) {
			addr := testLightAddress(t)
			root := t.TempDir()
			if err := mesh.InitLighthouse(root, addr); err != nil {
				t.Fatal(err)
			}
			start := func() func() {
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() { done <- mesh.ServeLighthouse(ctx, root, addr, udp) }()
				return func() {
					cancel()
					if err := <-done; err != nil {
						t.Error(err)
					}
				}
			}
			stop := start()
			t.Cleanup(func() {
				if stop != nil {
					stop()
				}
			})
			restart := func(resume func()) {
				stop()
				stop = nil
				resume()
				// Longer than the old 150+300ms retry window.
				time.Sleep(850 * time.Millisecond)
				stop = start()
			}
			stationFileCheck(t, filepath.Join(root, "lighthouse.json"), udp, restart)
		})
	}
}

func stationFileCheck(t *testing.T, service string, upgrade bool, restart func(func())) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	start := func(node, udp string) *station {
		if service != "" {
			udp = "0.0.0.0:0"
		}
		s := &station{lighthouseFile: service, udpAddr: udp, host: &bridge.Host{Node: node, Owner: "team", Store: streamLog{}}}
		check(s.connect(t.TempDir(), "127.0.0.1:0"))
		t.Cleanup(func() { _ = s.link.Close() })
		return s
	}
	a, b := start("team/home", "127.0.0.1:0"), start("team/laptop", "0.0.0.0:0")
	pair := func(s *station, op string, input any) any {
		raw, err := json.Marshal(input)
		check(err)
		out, err := s.link.Pair(op, raw)
		check(err)
		return out
	}
	pair(a, "complete", pair(b, "accept", pair(a, "invite", nil)))
	if service != "" {
		deadline := time.Now().Add(5 * time.Second)
		for {
			x, y := a.link.(*meshLink).WANStatus(), b.link.(*meshLink).WANStatus()
			if x.Reserved && y.Reserved && (!upgrade || x.Observed && y.Observed) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("reservation failed")
			}
			time.Sleep(time.Millisecond * 20)
		}
		peers, err := a.link.Directory(ctx)
		check(err)
		if len(peers) != 1 || peers[0].Route != "relay" || a.link.localPeers().Peers[0].Route != "relay" {
			t.Fatal("wrong initial route", peers)
		}
	} else {
		// A passive UI refresh should see a fresh handshake without forcing
		// an additional probe or waiting for the directory refresh interval.
		deadline := time.Now().Add(4 * time.Second)
		for {
			net := a.link.localPeers()
			if len(net.Peers) == 1 && net.Peers[0].Online && net.Peers[0].Connected && net.Peers[0].Route == "direct" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("new path missing from directory")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	transfer := func(src, dst *station, seed byte) {
		data := bytes.Repeat([]byte{seed}, 1<<20)
		file, err := src.host.Share(ctx, dst.host.Node, "file", "", false, data)
		check(err)
		var op c.Operation
		for range 2 {
			out, err := dst.action(ctx, request{Peer: src.host.Node, Op: "receive", Share: file})
			check(err)
			r := out.(c.Receipt)
			if r.Status != c.Committed || op.OperationID != "" && op != r.Operation {
				t.Fatal("wrong receipt")
			}
			op = r.Operation
		}
		p, ok := dst.link.Identity(src.host.Node)
		if !ok {
			t.Fatal("lost pairing")
		}
		p.TaskID = file.ID
		f, err := dst.host.Inbox.OpenCommitted(ctx, p, op)
		check(err)
		defer f.Close()
		got, err := io.ReadAll(f)
		check(err)
		if !bytes.Equal(got, data) {
			t.Fatal("file mismatch")
		}
	}
	if restart != nil && !upgrade {
		// Interrupt a live relayed transfer after the first durable chunk.
		// The original Receive must finish and never read the prefix twice.
		call, stop := context.WithTimeout(ctx, 12*time.Second)
		defer stop()
		file, err := a.host.Share(call, b.host.Node, "file", "", false, bytes.Repeat([]byte{5}, 16*bridge.ChunkSize))
		check(err)
		tap := &pausePull{meshLink: b.link.(*meshLink), paused: make(chan struct{}), proceed: make(chan struct{})}
		peer, _ := b.link.Identity(a.host.Node)
		peer.TaskID = file.ID
		done := make(chan error, 1)
		go func() { _, err := b.host.Receive(call, tap, peer, file); done <- err }()
		select {
		case <-tap.paused:
		case err := <-done:
			t.Fatal("missing checkpoint", err)
		case <-call.Done():
			t.Fatal(call.Err())
		}
		restart(func() { close(tap.proceed) })
		check(<-done)
		if len(tap.offsets) < 2 || tap.offsets[0] != 0 || tap.offsets[1] < bridge.ChunkSize {
			t.Fatal("replayed checkpoint", tap.offsets)
		}
	}
	transfer(a, b, 11)
	transfer(b, a, 29)
	if upgrade {
		until := time.Now().Add(5 * time.Second)
		for !a.link.(*meshLink).HasDirectPath(b.host.Node) || !b.link.(*meshLink).HasDirectPath(a.host.Node) {
			if time.Now().After(until) {
				t.Fatal("no upgrade")
			}
			time.Sleep(15 * time.Millisecond)
		}
		// The receiver initiates a pull. Each sender pool upgrades on its
		// next lease, not when the other endpoint opens a stream. Exercise
		// both directions before observing the pools, without a probe dial.
		transfer(a, b, 51)
		transfer(b, a, 73)
		for _, s := range []*station{a, b} {
			target := s.link.localPeers().Peers[0]
			pool := s.link.(*meshLink).pool
			pool.mu.Lock()
			conn := pool.peers[target.Node]
			direct := conn != nil && conn.session != nil && !conn.session.Relayed() && !conn.session.State().Closed
			pool.mu.Unlock()
			if !direct || target.Route != "direct" {
				t.Fatalf("after bidirectional pulls: node=%s route=%s pooledDirect=%t", s.host.Node, target.Route, direct)
			}
		}
	}
	for _, s := range []*station{a, b} {
		st := s.link.(*meshLink).WANStatus()
		if service != "" {
			if st.RelayStreams == 0 || (st.Connections > 0) != upgrade {
				t.Fatal("unexpected transport")
			}
		} else if st.Connections != 1 || st.Fallbacks != 0 {
			t.Fatal("file did not use the existing path")
		}
	}
}
