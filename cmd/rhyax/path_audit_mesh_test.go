//go:build linux && mesh && netaudit

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

// Use only the isolated loopback and the injected failed path in net-path-lab.py.
// The server checks the new address on the *original* connection, independently
// of the client's path switch return code.
func TestPathAudit(t *testing.T) {
	if os.Getenv("RHYAX_PATH_FIXTURE") != "yes" {
		t.Skip("use net-path-lab.py")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	mustPlan(t, err)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"fixture.invalid"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	mustPlan(t, err)
	leaf, err := x509.ParseCertificate(der)
	mustPlan(t, err)
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	server := &tls.Config{NextProtos: []string{"audit"}, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	client := &tls.Config{NextProtos: server.NextProtos, RootCAs: pool, ServerName: "fixture.invalid"}
	addr := func(n int) *net.UDPAddr { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, byte(n))} }
	ln, err := quic.ListenAddr(addr(1).String(), server, nil)
	mustPlan(t, err)
	defer ln.Close()
	kinds := []string{"reconnect", "switch", "unreachable", "warm"}
	for r := 0; r < 6; r++ {
		for k := range kinds {
			kind := kinds[(k+r)%len(kinds)]
			t.Run(fmt.Sprintf("%s-%d", kind, r), func(t *testing.T) {
				transport := func(n int) *quic.Transport {
					udp, err := net.ListenUDP("udp4", addr(n))
					mustPlan(t, err)
					v := &quic.Transport{Conn: udp}
					t.Cleanup(func() { v.Close(); udp.Close() })
					return v
				}
				sessions := 0
				type pair struct {
					conn, remote *quic.Conn
					stream, in   *quic.Stream
				}
				dial := func(v *quic.Transport) *pair {
					q, err := v.Dial(ctx, ln.Addr(), client, nil)
					mustPlan(t, err)
					t.Cleanup(func() { q.CloseWithError(0, "done") })
					remote, err := ln.Accept(ctx)
					mustPlan(t, err)
					ch, err := q.OpenStreamSync(ctx)
					mustPlan(t, err)
					sessions++
					return &pair{q, remote, ch, nil}
				}
				old := dial(transport(2))
				active := old
				echo := func(seq int) {
					deadline := time.Now().Add(time.Second * 2)
					data := bytes.Repeat([]byte{byte(seq)}, 4096)
					got := make([]byte, len(data))
					mustPlan(t, active.stream.SetDeadline(deadline))
					_, err := active.stream.Write(data)
					mustPlan(t, err)
					if active.in == nil {
						c, done := context.WithDeadline(ctx, deadline)
						defer done()
						active.in, err = active.remote.AcceptStream(c)
						mustPlan(t, err)
					}
					mustPlan(t, active.in.SetDeadline(deadline))
					_, err = io.ReadFull(active.in, got)
					mustPlan(t, err)
					if !bytes.Equal(data, got) {
						t.Fatal("server sequence", seq)
					}
					_, err = active.in.Write(got)
					mustPlan(t, err)
					_, err = io.ReadFull(active.stream, got)
					mustPlan(t, err)
					if !bytes.Equal(data, got) {
						t.Fatal("echo sequence", seq)
					}
					t.Logf("echo seq=%d remote=%v original=%t", seq, active.remote.RemoteAddr(), active == old)
				}
				echo(0)
				nextIP := 3
				if kind == "unreachable" {
					nextIP = 4
				}
				next := transport(nextIP)
				begin := time.Now()
				var warm *pair
				var path *quic.Path
				if kind == "warm" {
					warm = dial(next)
				} else if kind != "reconnect" {
					path, err = old.conn.AddPath(next)
					mustPlan(t, err)
					probe, done := context.WithTimeout(ctx, 500*time.Millisecond)
					err = path.Probe(probe)
					done()
					if kind == "unreachable" {
						if err != context.DeadlineExceeded {
							t.Fatalf("want blocked path, got %v", err)
						}
						nextIP = 2
					} else {
						mustPlan(t, err)
					}
				}
				prep := time.Since(begin)
				echo(1)
				cut := time.Now()
				switch kind {
				case "switch":
					mustPlan(t, path.Switch())
				case "reconnect", "warm":
					mustPlan(t, old.conn.CloseWithError(0, "handover"))
					active = warm
					if active == nil {
						active = dial(next)
					}
				}
				echo(2)
				gap := time.Since(cut)
				for seq := 3; seq < 8; seq++ {
					echo(seq)
				}
				observed := active.remote.RemoteAddr().(*net.UDPAddr).IP
				if !observed.Equal(addr(nextIP).IP) {
					t.Fatal("wrong remote", observed)
				}
				fmt.Printf("handover round=%d kind=%s sessions=%d original=%t remote=%s prep_us=%d gap_us=%d blocks=8\n", r, kind, sessions, active == old, observed, prep.Microseconds(), gap.Microseconds())
			})
		}
	}
}
