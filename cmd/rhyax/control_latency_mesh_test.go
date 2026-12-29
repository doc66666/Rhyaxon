//go:build mesh && netaudit

package main

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

func TestReadOnlyRelayLatencyLab(t *testing.T) {
	gateway, udp := testLightSockets(t)
	defer gateway.Close()
	defer udp.Close()
	backend := testLightAddress(t)
	dir := t.TempDir()
	if err := mesh.InitLighthouse(dir, gateway.Addr().String()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go mesh.ServeLighthouse(ctx, dir, backend, false)
	var linkCount atomic.Int32
	var oneWay atomic.Int64
	forward := func(dst, src net.Conn, client int32) {
		type pkt struct {
			due  time.Time
			data []byte
		}
		ch := make(chan pkt, 100)
		go func() {
			defer close(ch)
			for {
				buf := make([]byte, 32768)
				n, err := src.Read(buf)
				if err != nil {
					return
				}
				delay := int64(25)
				if client == 2 {
					delay = oneWay.Load()
				}
				select {
				case ch <- pkt{time.Now().Add(time.Duration(delay) * time.Millisecond), buf[:n]}:
				case <-ctx.Done():
					return
				}
			}
		}()
		defer dst.Close()
		defer src.Close()
		for p := range ch {
			if d := time.Until(p.due); d > 0 {
				time.Sleep(d)
			}
			if _, err := dst.Write(p.data); err != nil {
				return
			}
		}
	}
	go func() {
		for {
			local, err := gateway.Accept()
			if err != nil {
				return
			}
			remote, e := net.DialTimeout("tcp4", backend, time.Second)
			if e != nil {
				local.Close()
				continue
			}
			id := linkCount.Add(1)
			go forward(remote, local, id)
			go forward(local, remote, id)
		}
	}()
	time.Sleep(150 * time.Millisecond)
	silent, listenErr := net.Listen("tcp6", "[::1]:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}
	defer silent.Close()
	go func() {
		for {
			sock, e := silent.Accept()
			if e != nil {
				return
			}
			go func() { defer sock.Close(); time.Sleep(5 * time.Second) }()
		}
	}()
	oneWay.Store(25)
	start := func(node string) *meshLink {
		s := &station{advertise: silent.Addr().String(), lighthouseFile: filepath.Join(dir, "lighthouse.json"), host: &bridge.Host{Node: node, Owner: "team", Store: streamLog{}}}
		if e := s.connect(t.TempDir(), "127.0.0.1:0"); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { s.link.Close() })
		l := s.link.(*meshLink)
		for d := time.Now().Add(6 * time.Second); !l.WANStatus().Reserved; {
			if time.Now().After(d) {
				t.Fatal("no reservation")
			}
			time.Sleep(20 * time.Millisecond)
		}
		return l
	}
	a, b := start("team/left"), start("team/right")
	pair := func(l *meshLink, op string, v any) any {
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		o, e := l.Pair(op, raw)
		if e != nil {
			t.Fatal(e)
		}
		return o
	}
	pair(a, "complete", pair(b, "accept", pair(a, "invite", nil)))
	t.Log(a.TrustedPeers()[0].Addresses)
	attempt := func(budget int, op string) {
		if op != "probe" {
			name := "directory." + op
			budget = int(a.controlBudget("team/right", name, time.Duration(budget)*time.Millisecond).Milliseconds())
		}
		d := time.Now()
		call, stop := context.WithTimeout(ctx, time.Duration(budget)*time.Millisecond)
		defer stop()
		var err error
		switch op {
		case "sync":
			err = a.refresh(call, "team/right")
		case "pulse":
			err = a.control(call, "team/right", "directory.pulse", nil, nil)
		default:
			err = a.control(call, "team/right", "share.list", bridge.DirectoryFilter{Kind: "heartbeat"}, nil)
		}
		ms := time.Since(d).Milliseconds()
		peer := a.localPeers().Peers[0]
		stats := a.WANStatus()
		t.Logf("endRTT=%d+%d ms op=%s budget=%d elapsed=%d err=%v route=%s tier=%s tcp=%d reserved=%t/%t streams=%d", 50, oneWay.Load()*2, op, budget, ms, err, peer.Route, peer.Tier, linkCount.Load(), stats.Reserved, b.WANStatus().Reserved, stats.RelayStreams)
		t.Logf("backoff=%d", stats.BackoffHits)
		if op != "probe" && (err != nil || !peer.Online) {
			t.Errorf("control request failed or false offline: %s %v", op, err)
		}
		if stats.Connections != 0 || !stats.Reserved || !b.WANStatus().Reserved || linkCount.Load() != 2 {
			t.Fatal("not a stable pure relay")
		}
	}
	for _, delay := range []int64{25, 115, 115, 135, 25} {
		oneWay.Store(delay)
		attempt(4200, "probe")
		attempt(1000, "pulse")
		attempt(1500, "sync")
		attempt(4200, "probe")
	}
}
