package main

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestOwnerSubnetNotice(t *testing.T) {
	link := func(k string) *noticeLink {
		l, err := listenNotices("127.0.0.1:0", strings.Repeat(k, 64))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.close)
		return l
	}
	a, b, c := link("a"), link("a"), link("b")
	a.peers[b.conn.LocalAddr().(*net.UDPAddr).AddrPort()] = true
	b.peers[a.conn.LocalAddr().(*net.UDPAddr).AddrPort()] = true
	c.peers[b.conn.LocalAddr().(*net.UDPAddr).AddrPort()] = true
	b.peers[c.conn.LocalAddr().(*net.UDPAddr).AddrPort()] = true
	arrived := make(chan string, 4)
	send := make(chan rhyax.SubnetNotice, 1)
	wrong := make(chan rhyax.SubnetNotice, 1)
	ignore := func(string, int64) {}
	b.start(nil, func(source string, p int64) { arrived <- fmt.Sprintf("%s %d", source, p) })
	a.start(send, ignore)
	c.start(wrong, ignore)
	wrong <- rhyax.SubnetNotice{Tool: "notify_subnet", Percent: 100}
	send <- rhyax.SubnetNotice{Tool: "notify_subnet", Percent: 75, Text: "local only"}
	select {
	case got := <-arrived:
		if got != a.conn.LocalAddr().String()+" 75" {
			t.Fatal(got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing peer notice")
	}
	select {
	case msg := <-arrived:
		t.Fatal(msg)
	case <-time.After(60 * time.Millisecond):
	}
}
