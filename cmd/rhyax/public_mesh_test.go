//go:build mesh

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestPublicStationReturnFile(t *testing.T) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	start := func(node, udp string) *station {
		s := &station{udpAddr: udp, host: &bridge.Host{Node: node, Owner: "team", Store: streamLog{}}}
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
	transfer(a, b, 11)
	transfer(b, a, 29)
	for _, s := range []*station{a, b} {
		st := s.link.(*meshLink).WANStatus()
		if st.Connections != 1 || st.Fallbacks != 0 {
			t.Fatal("file did not use the existing path")
		}
	}
}
