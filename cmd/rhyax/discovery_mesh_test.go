//go:build mesh

package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/mesh"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Use the actual station pool and directory RPC. Only paired endpoints
// may learn each other's replacement address through the loopback group.
func TestStationDiscoveryAfterPortChange(t *testing.T) {
	var local mesh.LoopbackGroup
	group := ""
	if runtime.GOOS == "windows" && os.Getenv("RHYAX_TEST_MULTICAST") == "1" {
		group = "239.255.42.99:47901"
	} else if runtime.GOOS != "windows" {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		mustPlan(t, err)
		group = fmt.Sprintf("239.255.42.99:%d", c.LocalAddr().(*net.UDPAddr).Port)
		mustPlan(t, c.Close())
	}
	start := func(id, dir string) *station {
		e, err := rhyax.New("", offline{})
		mustPlan(t, err)
		t.Cleanup(e.Close)
		s := localStation(e, id)
		s.discoveryAddr, s.discoveryInterface = group, "127.0.0.1"
		mustPlan(t, s.connect(dir, "127.0.0.1:0"))
		t.Cleanup(func() { s.link.Close() })
		if group == "" {
			mustPlan(t, local.Join(s.link.(*meshLink).Node))
		}
		return s
	}
	dir := t.TempDir()
	a, b := start("lab/listener", t.TempDir()), start("lab/mobile", dir)
	pairPlan(t, a, b)
	pin := a.link.Pin(b.host.Node)
	read := func(ctx context.Context) error {
		var items []bridge.Share
		return a.host.Call(ctx, a.link, b.host.Node, bridge.Share{Task: "directory"}, "share.list", nil, &items)
	}
	mustPlan(t, read(t.Context()))
	old := b.link.(*meshLink).Addr()
	mustPlan(t, b.link.Close())
	next := start(b.host.Node, dir)
	addr := next.link.(*meshLink).Addr()
	if addr == old {
		t.Fatal("port did not change")
	}
	ctx, stop := context.WithTimeout(t.Context(), 16*time.Second)
	defer stop()
	for {
		for _, p := range a.link.(*meshLink).TrustedPeers() {
			if p.Node == b.host.Node && p.AddressSeq > 0 && len(p.Addresses) == 1 && p.Addresses[0] == addr {
				if a.link.Pin(b.host.Node) != pin {
					t.Fatal("pairing changed")
				}
				if err := read(ctx); err == nil {
					t.Log("same paired identity, station share.list recovered after port change")
					return
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}
