package mesh

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Observe the production path selector and independently time an available
// relay on the same paired nodes. No business operation is submitted.
func TestPathRecoveryLab(t *testing.T) {
	if os.Getenv("RHY_PATH_LAB") == "" {
		t.Skip("opt-in delayed socket lab")
	}
	_, file, _ := startLight(t, false)
	cfg, err := readLight(file)
	if err != nil {
		t.Fatal(err)
	}
	origin := cfg.Address
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var congestion atomic.Int64
	go func() {
		for {
			left, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				right, e := net.Dial("tcp4", origin)
				defer left.Close()
				if e != nil {
					return
				}
				defer right.Close()
				go func() { io.Copy(left, right); left.Close() }()
				buf := make([]byte, 32768)
				for {
					n, e := left.Read(buf)
					if e != nil {
						return
					}
					time.Sleep(time.Duration(congestion.Load()))
					if _, e = right.Write(buf[:n]); e != nil {
						return
					}
				}
			}()
		}
	}()
	cfg.Address = ln.Addr().String()
	file = filepath.Join(t.TempDir(), "light.json")
	if err := writeJSONAtomic(file, cfg, 0600); err != nil {
		t.Fatal(err)
	}
	a := lightNode(t, "A/left", file)
	calls := &countInteractive{}
	b := newTestNode(t, t.TempDir(), "A/right", "A", calls, func(cfg *Config) {
		cfg.LighthouseFile = file
		cfg.MuxHandler = func(s *Session) { s.ServeHost(t.Context(), nil) }
	})
	pairTestNodes(t, a, b)
	lightAwait(t, func() bool { return a.WANStatus().Reserved && b.WANStatus().Reserved })
	peer := a.TrustedPeers()[0]
	w := a.publicNet()
	proxy := policySocket(t)
	left, right := policyAddress(a), policyAddress(b)
	var delay atomic.Int64
	var wg sync.WaitGroup
	wg.Go(func() {
		buf := make([]byte, 4096)
		for {
			n, src, err := proxy.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			dst := right
			if src == right {
				dst = left
			} else if src != left {
				continue
			}
			packet := append([]byte(nil), buf[:n]...)
			d := time.Duration(delay.Load())
			wg.Go(func() { time.Sleep(d); _, _ = proxy.WriteToUDPAddrPort(packet, dst) })
		}
	})
	t.Cleanup(func() { _ = proxy.Close(); wg.Wait() })

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err := w.dial(ctx, peer, proxy.LocalAddr().(*net.UDPAddr).AddrPort()); err != nil {
		t.Fatal(err)
	}

	if os.Getenv("RHY_MUX_LAB") != "" {
		s := dialMuxTest(t, a, b)
		defer s.Close()
		p := c.Principal{Node: "A/left", Subject: "A", Audience: "owner", TaskID: "collaboration"}
		for i := 0; i < 72; i++ {
			delay.Store(int64(39 * time.Millisecond))
			if i >= 50 {
				delay.Store(int64(4 * time.Millisecond))
			}
			congestion.Store(int64(2 * time.Millisecond))
			if i >= 24 && i < 34 {
				congestion.Store(int64(32 * time.Millisecond))
			}
			r := peersRequest(p, time.Now().Add(time.Minute))
			r.To = "A/right"
			r.OperationID = fmt.Sprint("op", i)
			r.MessageID = fmt.Sprint("m", i)
			r.Capability = "collab.control"
			r.Arguments = []byte(fmt.Sprint(i))
			start := time.Now()
			out, err := s.SendInteractive(t.Context(), p, r)
			if err != nil || out.Result == nil || string(out.Result.Data) != fmt.Sprint(i) || calls.count.Load() != int32(i+1) {
				t.Fatalf("message %d calls %d err %v", i, calls.count.Load(), err)
			}
			t.Logf("i=%d us=%d", i, time.Since(start).Microseconds())
		}
		stats := a.WANStatus()
		t.Logf("calls=%d pairs=%d promotions=%d rollbacks=%d relayed=%d", calls.count.Load(), stats.PathTrials, stats.PathPromotions, stats.PathRollbacks, stats.InteractiveRelays)
		if stats.InteractiveRelays == 0 || stats.PathRollbacks == 0 {
			t.Fatal("did not exercise both paths")
		}
		return
	}
	// Complete both strategies on identical phases. An independent run
	// may reverse the order without retaining any routing observations.
	order := []bool{false, true}
	if os.Getenv("RHY_REVERSE") != "" {
		order = []bool{true, false}
	}
	for _, adaptive := range order {
		w.forgetPreference(peer)
		step := 0
		for _, phase := range []struct {
			name       string
			n          int
			half       []int
			congestion int
		}{
			{"clear", 16, []int{5, 3, 6, 4}, 2},
			{"spikes", 18, []int{4, 5, 38, 5, 4, 4}, 2},
			{"oscillate", 24, []int{14, 19, 13, 21}, 2},
			{"slow", 32, []int{36, 40, 42, 36}, 2},
			{"relay_congested", 20, []int{36, 38, 35}, 30},
			{"slow_again", 32, []int{38, 39, 36}, 2},
			{"clear_again", 40, []int{5, 3, 4}, 2},
		} {
			congestion.Store(int64(time.Duration(phase.congestion) * time.Millisecond))
			via := 0
			for i := 0; i < phase.n; i++ {
				delay.Store(int64(time.Duration(phase.half[i%len(phase.half)]) * time.Millisecond))
				id, _ := newRPCID()
				call, stop := context.WithTimeout(t.Context(), 3*time.Second)
				start := time.Now()
				conn, err := a.openPeerStream(call, peer, streamRPC)
				if err != nil {
					stop()
					t.Fatal(err)
				}
				end, _ := call.Deadline()
				_ = conn.SetDeadline(end)
				if err = writeFrame(conn, wireFrame{Version: uint32(c.Version), RPCID: id, Kind: kindPing}); err != nil {
					stop()
					t.Fatal(err)
				}
				r, err := readReply(conn)
				elapsed := time.Since(start)
				if err != nil || r.RPCID != id || !r.OK {
					stop()
					t.Fatal("bad ping", err)
				}
				if adaptive {
					a.observePath(peer, conn, elapsed)
				}
				path := (&Session{conn: conn}).DeliveryPath()
				if path == "relay" {
					via++
				}
				conn.Close()
				stop()
				if adaptive {
					w.mu.Lock()
					if q := w.trials[peer.Node]; q != nil && !q.busy && i%5 == 0 {
						t.Logf("gap=%v wins=%d quiet=%d via=%v", q.trend, q.wins, q.quiet, q.via)
					}
					w.mu.Unlock()
				}
				t.Logf("adaptive=%t step=%d phase=%s route=%s us=%d", adaptive, step, phase.name, path, elapsed.Microseconds())
				step++
			}
			if adaptive {
				if (phase.name == "slow" || phase.name == "slow_again") && via == 0 {
					t.Errorf("missed %s", phase.name)
				}
				if phase.name == "relay_congested" && via > phase.n/2 {
					t.Errorf("late rollback %d", via)
				}
				w.mu.Lock()
				if q := w.trials[peer.Node]; q != nil {
					t.Logf("phase=%s pairs=%d direct=%v relay=%v", phase.name, q.pairs, q.direct, q.relay)
				}
				w.mu.Unlock()
			}
		}
	}
}

func TestPathHysteresis(t *testing.T) {
	var q pathTrial
	now := time.Now()
	observe := func(a, b int) {
		now = now.Add(time.Second)
		q.compare(time.Duration(a)*time.Millisecond, time.Duration(b)*time.Millisecond, now)
	}
	for range 100 {
		observe(90, 25)
		observe(23, 25)
		if q.via {
			t.Fatal("spike")
		}
	}
	observe(88, 28)
	observe(92, 27)
	if !q.via {
		t.Fatal("no promotion")
	}
	observe(80, 121)
	observe(83, 121)
	if q.via {
		t.Fatal("no rollback")
	}
	now = now.Add(time.Minute)
	observe(85, 20)
	observe(80, 20)
	if !q.via {
		t.Fatal("stale bias")
	}
}

type countInteractive struct {
	echoMuxExecutor
	count atomic.Int32
}

func (x *countInteractive) Accept(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	x.count.Add(1)
	return x.echoMuxExecutor.Accept(ctx, p, r)
}
