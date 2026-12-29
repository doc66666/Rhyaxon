//go:build mesh

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	jitter "math/rand/v2"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Each observation destination has its own port mapping for each client.
// Only datagrams from the exact original destination may come back through
// that mapping. No production discovery, dialing, RPC or file code is mocked.
type strictHub struct {
	public   netip.AddrPort
	file     string
	stop     func()
	silent   atomic.Bool
	mu       sync.Mutex
	mappings map[netip.AddrPort]netip.AddrPort
	dropped  map[netip.AddrPort]int
}

func (h *strictHub) forwardUDP(ctx context.Context, front *net.UDPConn, target netip.AddrPort) {
	routes := map[netip.AddrPort]*net.UDPConn{}
	var wg sync.WaitGroup
	defer func() {
		for _, s := range routes {
			_ = s.Close()
		}
		wg.Wait()
	}()
	buf := make([]byte, 65536)
	for {
		n, client, err := front.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		sock := routes[client]
		if sock == nil {
			sock, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				return
			}
			routes[client] = sock
			h.mu.Lock()
			h.mappings[client] = sock.LocalAddr().(*net.UDPAddr).AddrPort()
			h.mu.Unlock()
			wg.Go(func() {
				packet := make([]byte, 65536)
				for ctx.Err() == nil {
					m, addr, e := sock.ReadFromUDPAddrPort(packet)
					if e != nil {
						return
					}
					h.mu.Lock()
					public := h.public == client
					h.mu.Unlock()
					if addr != target && !public {
						h.mu.Lock()
						h.dropped[client]++
						h.mu.Unlock()
						continue
					}
					_, _ = front.WriteToUDPAddrPort(packet[:m], client)
				}
			})
		}
		_, _ = sock.WriteToUDPAddrPort(buf[:n], target)
	}
}

func (h *strictHub) mappingSnapshot() (map[netip.AddrPort]netip.AddrPort, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[netip.AddrPort]netip.AddrPort{}
	for k, v := range h.mappings {
		out[k] = v
	}
	return out, len(h.dropped)
}

// Windows may hand out hundreds of consecutive ephemeral TCP ports in a
// UDP exclusion range (and vice versa). Try independent loopback pairs.
func testLightSockets(t *testing.T) (net.Listener, *net.UDPConn) {
	t.Helper()
	var failure error
	for range 24 {
		tcp, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 20000 + jitter.IntN(27000)})
		if err != nil {
			failure = err
			continue
		}
		udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: tcp.Addr().(*net.TCPAddr).Port})
		if err == nil {
			return tcp, udp
		}
		failure = err
		_ = tcp.Close()
	}
	t.Fatal(failure)
	return nil, nil
}

func testLightAddress(t *testing.T) string {
	t.Helper()
	tcp, udp := testLightSockets(t)
	addr := tcp.Addr().String()
	_ = tcp.Close()
	_ = udp.Close()
	return addr
}

func newStrictHub(t *testing.T) *strictHub {
	t.Helper()
	gateway, front := testLightSockets(t)
	backend := netip.MustParseAddrPort(testLightAddress(t))
	dir := t.TempDir()
	mustPlan(t, mesh.InitLighthouse(dir, gateway.Addr().String()))
	h := &strictHub{file: filepath.Join(dir, "lighthouse.json"), mappings: map[netip.AddrPort]netip.AddrPort{}, dropped: map[netip.AddrPort]int{}}
	service, kill := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- mesh.ServeLighthouse(service, dir, backend.String(), true) }()
	clients, shutdown := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	workers.Go(func() { h.forwardUDP(clients, front, backend) })
	workers.Go(func() {
		for {
			local, err := gateway.Accept()
			if err != nil {
				return
			}
			workers.Go(func() {
				defer local.Close()
				remote, err := net.DialTimeout("tcp4", backend.String(), time.Second)
				if err != nil {
					return
				}
				defer remote.Close()
				stop := context.AfterFunc(clients, func() { _ = local.Close(); _ = remote.Close() })
				defer stop()
				workers.Go(func() { _, _ = io.Copy(remote, local); _ = remote.Close() })
				_, _ = io.Copy(local, remote)
				// Optional half-open client connection: the actual service is dead
				// but the clients receive neither a FIN nor a reset.
				if h.silent.Load() {
					<-clients.Done()
				}
			})
		}
	})
	h.stop = sync.OnceFunc(func() {
		_ = gateway.Close()
		_ = front.Close()
		kill()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(4 * time.Second):
			t.Error("lighthouse did not exit")
		}
	})
	t.Cleanup(func() { shutdown(); h.stop(); workers.Wait() })
	return h
}

func strictStation(t *testing.T, id string, model rhyax.Model, primary, backup *strictHub) *station {
	t.Helper()
	engine, err := rhyax.New("", model)
	mustPlan(t, err)
	t.Cleanup(engine.Close)
	s := localStation(engine, "lab/"+id)
	s.lighthouseFile = primary.file
	s.lighthouseBackups = []string{backup.file}
	mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
	t.Cleanup(func() { _ = s.link.Close() })
	return s
}

func waitStrict(t *testing.T, ctx context.Context, condition func() bool) {
	t.Helper()
	for !condition() {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(15 * time.Millisecond):
		}
	}
}

// Observe the scheduler at the transport boundary. Requests and replies
// pass through the same meshLink as the application.
type failoverAudit struct {
	link
	sent           atomic.Int32
	receiptQueries atomic.Int32
}

func (a *failoverAudit) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if r.Capability == bridge.PlanCapability {
		a.sent.Add(1)
	}
	return a.link.Send(ctx, p, r)
}
func (a *failoverAudit) Query(ctx context.Context, p c.Principal, o c.Operation) (c.Receipt, error) {
	if strings.HasPrefix(o.OperationID, bridge.PlanPrefix) {
		a.receiptQueries.Add(1)
	}
	return a.link.Query(ctx, p, o)
}

func TestLighthouseStrictNATFailover(t *testing.T) {
	for _, silent := range []bool{false, true} {
		name := "disconnect"
		if silent {
			name = "silent"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 28*time.Second)
			defer cancel()
			primary, backup := newStrictHub(t), newStrictHub(t)
			started, finish := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			a := strictStation(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
				if in.Role == "navigator" {
					return `{"steps":[{"id":"sum","node":"lab/worker","check":"sum invoice"}]}`, nil
				}
				if !strings.Contains(in.Goal, "total 407") {
					return "", errors.New("missing worker result")
				}
				return `{"answer":"total 407"}`, nil
			}), primary, backup)
			b := strictStation(t, "worker", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
				if calls.Add(1) != 1 {
					return "", errors.New("duplicate work")
				}
				close(started)
				select {
				case <-finish:
					return "total 407", nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}), primary, backup)
			grantPlan(t, a, b, "accounting")
			left, right := a.link.(*meshLink), b.link.(*meshLink)
			waitStrict(t, ctx, func() bool {
				for _, peer := range []*meshLink{left, right} {
					st := peer.WANStatus()
					if len(st.Lighthouses) != 2 || !st.Lighthouses[0].Observed || !st.Lighthouses[1].Observed {
						return false
					}
				}
				return true
			})
			x, _ := primary.mappingSnapshot()
			y, _ := backup.mappingSnapshot()
			if len(x) != 2 || len(y) != 2 {
				t.Fatal("missing NAT mapping")
			}
			for client, port := range x {
				if !y[client].IsValid() || y[client] == port {
					t.Fatal("mapping reused across destinations")
				}
			}
			// Trigger a real rendezvous. Both endpoints must attempt QUIC to the
			// other's observed address before the outage is injected.
			_, err := left.Directory(ctx)
			mustPlan(t, err)
			waitStrict(t, ctx, func() bool {
				_, rejected := primary.mappingSnapshot()
				return rejected == 2 && left.WANStatus().DialTimeouts > 0 && right.WANStatus().DialTimeouts > 0
			})
			for _, peer := range []*meshLink{left, right} {
				s := peer.WANStatus()
				if s.Connections != 0 || s.SyncSuccess != 0 || s.SyncAttempts == 0 || s.Lighthouses[0].RelayStreams == 0 || s.Lighthouses[1].RelayStreams != 0 {
					t.Fatalf("expected only primary relay: %+v", s.Lighthouses)
				}
			}
			oldReverse, err := right.session(ctx, a.host.Node)
			mustPlan(t, err)
			if !oldReverse.Relayed() {
				t.Fatal("reverse path bypassed relay")
			}
			audit := &failoverAudit{link: a.link}
			a.link = audit
			payload, _ := json.Marshal(planInput{Goal: "Sum invoices 202 and 205", Peers: []string{b.host.Node}})
			_, err = a.action(ctx, request{Op: "plan", Payload: payload})
			mustPlan(t, err)
			plan := a.plans.items[0]
			defer plan.cancel()
			select {
			case <-started:
			case <-plan.done:
				t.Fatal("plan stopped before handoff", plan.snapshot().Phase)
			case <-ctx.Done():
				t.Fatal("task not started")
			}
			data := make([]byte, 32*bridge.ChunkSize+17)
			_, err = rand.Read(data)
			mustPlan(t, err)
			file, err := b.host.Share(ctx, a.host.Node, "file", "", false, data)
			mustPlan(t, err)
			tap := &pausePull{meshLink: left, paused: make(chan struct{}), proceed: make(chan struct{})}
			who, ok := left.Identity(b.host.Node)
			if !ok {
				t.Fatal("unpaired")
			}
			who.TaskID = file.ID
			type result struct {
				receipt c.Receipt
				err     error
			}
			completed := make(chan result, 1)
			go func() { rec, err := a.host.Receive(ctx, tap, who, file); completed <- result{rec, err} }()
			select {
			case <-tap.paused:
			case early := <-completed:
				t.Fatal("no checkpoint", early.err)
			case <-ctx.Done():
				t.Fatal("transfer stalled")
			}
			before := time.Now()
			primary.silent.Store(silent)
			primary.stop()
			// In the black-hole case the worker completes before either
			// side knows that the old circuit is lost.
			if silent {
				close(finish)
			}
			close(tap.proceed)
			waitStrict(t, ctx, func() bool {
				s := left.WANStatus()
				return s.Lighthouses[1].RelayStreams > 0 && s.RelaySwitches > 0 && right.WANStatus().RelaySwitches > 0
			})
			switchTime := time.Since(before)
			reverse, err := right.session(ctx, a.host.Node)
			mustPlan(t, err)
			if reverse == oldReverse || !reverse.Relayed() {
				t.Fatal("reverse call retained the dead relay")
			}
			if !silent {
				close(finish)
			}
			select {
			case <-plan.done:
			case <-ctx.Done():
				t.Fatal("plan did not finish")
			}
			view := plan.snapshot()
			if audit.sent.Load() != 1 || audit.receiptQueries.Load() == 0 || len(view.Takeovers) != 0 {
				t.Fatalf("dispatches=%d queries=%d takeovers=%d", audit.sent.Load(), audit.receiptQueries.Load(), len(view.Takeovers))
			}
			if calls.Load() != 1 || view.Phase != "completed" || view.Answer != "total 407" {
				t.Fatalf("phase=%s calls=%d answer=%q", view.Phase, calls.Load(), view.Answer)
			}
			var received result
			select {
			case received = <-completed:
			case <-ctx.Done():
				t.Fatal("transfer did not resume")
			}
			mustPlan(t, received.err)
			if received.receipt.Status != c.Committed || len(tap.offsets) < 2 || tap.offsets[0] != 0 || tap.offsets[1] < bridge.ChunkSize {
				t.Fatal("bad checkpoint", tap.offsets, received.receipt.Status)
			}
			for i := 1; i < len(tap.offsets); i++ {
				if tap.offsets[i] < tap.offsets[i-1] {
					t.Fatal("rewound checkpoint", tap.offsets)
				}
			}
			f, err := a.host.Inbox.OpenCommitted(ctx, who, received.receipt.Operation)
			mustPlan(t, err)
			defer f.Close()
			got, err := io.ReadAll(f)
			mustPlan(t, err)
			if !bytes.Equal(got, data) {
				t.Fatal("incorrect contents after failover")
			}
			// Node-local health checks are asynchronous. Require both
			// registrations to expire within the loss detection window.
			check, stop := context.WithDeadline(ctx, before.Add(7*time.Second))
			defer stop()
			waitStrict(t, check, func() bool {
				return !left.WANStatus().Lighthouses[0].Reserved && !right.WANStatus().Lighthouses[0].Reserved
			})
			for _, peer := range []*meshLink{left, right} {
				stats := peer.WANStatus()
				if stats.Connections != 0 || stats.SyncSuccess != 0 || stats.Lighthouses[0].Reserved || stats.Lighthouses[1].RelayStreams == 0 || stats.RelaySwitches != 1 {
					t.Fatalf("route %+v switches %d", stats.Lighthouses, stats.RelaySwitches)
				}
			}
			t.Logf("strict endpoints=2 relay=1->2 failover=%v dispatch=%d calls=%d queries=%d completed=%s file=%d verified offsets=%v", switchTime.Round(time.Millisecond), audit.sent.Load(), calls.Load(), audit.receiptQueries.Load(), view.Answer, len(got), tap.offsets)
		})
	}
}
