//go:build linux && mesh && netaudit

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	prng "math/rand"
	"os"
	"path/filepath"
	"strconv"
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

// Attribute data to the session that actually read each chunk. A green
// indicator on the graph does not prove which path a live stream used.
type auditPull struct {
	*meshLink
	direct, relay, peer int
	attempts            []auditAttempt
}
type auditAttempt struct {
	session *mesh.Session
	offset  int64
	before  uint64
}

func (a auditAttempt) switches() uint64 {
	if s, ok := any(a.session).(interface{ PathChanges() uint64 }); ok {
		return s.PathChanges() - a.before
	}
	return 0
}

type auditReader struct {
	bridge.ArtifactReader
	count *int
}

func (r auditReader) Next(ctx context.Context) (c.ArtifactChunk, error) {
	c, err := r.ArtifactReader.Next(ctx)
	if err == nil {
		*r.count += len(c.Data)
	}
	return c, err
}
func (a *auditPull) OpenArtifact(ctx context.Context, o c.StreamOpen, offset int64) (bridge.ArtifactReader, error) {
	r, err := a.meshLink.OpenArtifact(ctx, o, offset)
	if err != nil {
		return nil, err
	}
	m, ok := r.(*meshReader)
	if !ok {
		return r, nil
	}
	attempt := auditAttempt{session: m.session, offset: offset}
	attempt.before = attempt.switches()
	a.attempts = append(a.attempts, attempt)
	n := &a.direct
	if m.session.DeliveryPath() == "peer" {
		n = &a.peer
	}
	if m.session.Relayed() {
		n = &a.relay
	}
	return auditReader{r, n}, nil
}

// Run only through scripts/net-audit.py inside disposable network namespaces.
// Out-of-band files carry invitations, test conditions, grant references and
// expected digests. No application file bytes are transported by the driver.
func TestNetworkAuditNamespace(t *testing.T) {
	role := os.Getenv("AUDIT_ROLE")
	if role == "" {
		t.Skip("requires the isolated network harness")
	}
	if _, err := os.Stat("lab.json"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := func(name string) bool { _, err := os.Stat(name); return err == nil }
	put := func(name string, item any) {
		b, err := json.Marshal(item)
		mustPlan(t, err)
		mustPlan(t, os.WriteFile(name+".new", b, 0600))
		mustPlan(t, os.Rename(name+".new", name))
	}
	read := func(name string) []byte {
		for !ready(name) {
			if ready("stop") {
				t.Fatal("stopped while waiting for ", name)
			}
			time.Sleep(30 * time.Millisecond)
		}
		b, err := os.ReadFile(name)
		mustPlan(t, err)
		return b
	}
	read("net." + role)
	if role == "main" || role == "spare" {
		addr := "198.18.0.1:43001"
		if role == "spare" {
			addr = "198.18.0.1:43002"
		}
		mustPlan(t, os.MkdirAll(role, 0700))
		if !ready(filepath.Join(role, "lighthouse.json")) {
			mustPlan(t, mesh.InitLighthouse(role, addr))
		}
		go func() {
			for !ready("stop") && !ready("stop."+role) {
				time.Sleep(50 * time.Millisecond)
			}
			cancel()
		}()
		mustPlan(t, mesh.ServeLighthouse(ctx, role, addr, true))
		return
	}
	id, err := strconv.Atoi(role)
	mustPlan(t, err)
	name := func(i int) string { return fmt.Sprintf("u-%032x/d-%032x", 1111, i) }
	var edges [][2]int
	mustPlan(t, json.Unmarshal(read("lab.json"), &edges))
	ids := map[string]int{}
	for _, e := range edges {
		for _, n := range e {
			ids[name(n)] = n
		}
	}
	worker, owner := 3, 6
	lab := ready("continuity")
	if ready("move") {
		worker, owner = 1, 2
	}
	var calls atomic.Int32
	engine, err := rhyax.New("", modelFunc(func(work context.Context, in rhyax.Input) (string, error) {
		if id != worker || !strings.Contains(in.Goal, "checksum-lab") {
			return "ok", nil
		}
		calls.Add(1)
		if err := os.WriteFile("task.started", nil, 0600); err != nil {
			return "", err
		}
		for !ready("cut") {
			select {
			case <-work.Done():
				return "", work.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
		time.Sleep(1200 * time.Millisecond)
		fmt.Printf("%d %s worker completed calls=%d\n", time.Now().UnixMilli(), role, calls.Load())
		return "checksum-verified", nil
	}))
	mustPlan(t, err)
	defer engine.Close()
	s := localStation(engine, name(id))
	s.lighthouseFile = "main/lighthouse.json"
	s.lighthouseBackups = []string{"spare/lighthouse.json"}
	s.udpAddr = "0.0.0.0:0"
	mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
	defer s.link.Close()
	var via *routeExperiment
	if ready("routes") {
		via = fixtureRoutes(t, s, id, ids, name)
	}
	pair := func(op string, data []byte) any {
		v, err := s.action(ctx, request{Op: op, Payload: data})
		mustPlan(t, err)
		return v
	}
	for k, e := range edges {
		prefix := fmt.Sprintf("pair.%d.", k)
		if e[0] == id {
			put(prefix+"invite", pair("inviteOwn", nil))
			if e == [2]int{1, 4} {
				read(prefix + "automatic")
				if s.link.(*meshLink).coopPin(name(4)) == "" {
					t.Fatal("missing pair")
				}
			} else {
				pair("complete", read(prefix+"reply"))
			}
		}
		if e[1] == id {
			raw := read(prefix + "invite")
			acc := pair("accept", raw)
			if e == [2]int{1, 4} {
				if !s.link.(*meshLink).returnEnrollment(ctx, raw, acc) {
					t.Fatal("automatic receipt failed")
				}
				fmt.Println("automatic receipt via lighthouse 4 -> 1")
				put(prefix+"automatic", true)
			} else {
				put(prefix+"reply", acc)
			}
		}
	}
	if id == worker {
		grant, err := s.host.AllowPlan(ctx, name(owner), []string{"audit"})
		mustPlan(t, err)
		put("task.grant", grant.ID)
	}
	put("ready."+role, true)
	read("begin")
	log := func(format string, args ...any) {
		fmt.Printf("%d %s %s\n", time.Now().UnixMilli(), role, fmt.Sprintf(format, args...))
	}
	run, stop := context.WithCancel(ctx)
	var group sync.WaitGroup
	group.Go(func() { s.watch(run) })
	defer func() { stop(); group.Wait() }()
	type invitation struct {
		File bridge.Share
		Hash [32]byte
	}
	type job struct {
		From, To, Size int
		Cut            bool
	}
	log("LAN candidates=%d", len(s.link.(*meshLink).LocalQUICCandidates()))
	results := make(chan string, 100)
	if id == owner {
		group.Go(func() {
			for !ready("task.begin") {
				select {
				case <-run.Done():
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
			var grant string
			if json.Unmarshal(read("task.grant"), &grant) != nil {
				t.Error("missing task grant")
				return
			}
			peer := name(worker)
			v := &voyage{station: s, active: map[string]*guideRoute{}, view: planProgress{ID: "test-network-audit", Revision: 1, Phase: "running", State: map[string]string{}, Applied: map[string]uint64{}, Required: map[string]uint64{"read": 1}}, recovery: continuation{Pending: map[string]c.Request{}, Pins: map[string]string{peer: s.link.Pin(peer)}}}
			result, err := s.dispatch(run, v, c.PlanStep{ID: "read", Node: peer}, candidate{Resources: c.Resources{Node: peer}, grant: grant}, bridge.TextWork{Instruction: "checksum-lab", Revision: 1}, c.Request{})
			log("dispatch completed ok=%t err=%v", result == "checksum-verified", err)
			if lab {
				put("task.done", result == "checksum-verified" && err == nil)
			}
			if err != nil || result != "checksum-verified" {
				t.Error("dispatch failure", err)
			}
		})
	}
	// Use the fixture's public ordinals instead of the runtime's peer
	// identifiers. Record each directed observation independently.
	ordinal := map[string]int{}
	for key, n := range ids {
		ordinal[mapKey(key)] = n
	}
	if via != nil && id == 1 {
		group.Go(func() { via.drive(run, t, ready) })
	}
	var nextGraph time.Time
	seq := 0
	last := map[int]string{}
	next := time.Now()
	defer func() {
		if id == worker && lab {
			log("executions %d", calls.Load())
		}
		if id == worker && ready("task.begin") && calls.Load() != 1 {
			t.Errorf("worker runs %d", calls.Load())
		}
	}()
	traced := map[string]bool{}
	for !ready("stop") {
		v := auditView(t, s)
		if time.Now().After(nextGraph) {
			var graph []string
			for _, row := range v.Topology {
				for _, edge := range row.Links {
					if edge.Route != "pending" && edge.Route != "offline" {
						graph = append(graph, fmt.Sprintf("%d-%d", ordinal[row.ID], ordinal[edge.To]))
					}
				}
			}
			log("graph %d %s", len(v.Topology), strings.Join(graph, ","))
			nextGraph = time.Now().Add(time.Second)
		}
		for _, p := range v.Peers {
			peer := ids[p.Node]
			state := fmt.Sprintf("%s online=%t connected=%t", p.Route, p.Online, p.Connected)
			if last[peer] != state {
				log("peer %d %s", peer, state)
				last[peer] = state
			}
		}
		if time.Now().After(next) {
			w := s.link.(*meshLink).WANStatus()
			if lab {
				var fields map[string]uint64
				raw, _ := json.Marshal(w)
				var stats struct{ Migrations, MigrationMisses, PeerPeak, PeerBytes, PeerBusy, PeerCircuits, PeerActive uint64 }
				mustPlan(t, json.Unmarshal(raw, &stats))
				fields = map[string]uint64{"active": stats.PeerActive, "moved": stats.Migrations, "missed": stats.MigrationMisses, "peak": stats.PeerPeak, "bytes": stats.PeerBytes, "busy": stats.PeerBusy, "circuits": stats.PeerCircuits}
				out, _ := json.Marshal(fields)
				log("load %s", out)
			}
			for _, r := range w.ICE.Recent {
				if traced[r.Round] {
					continue
				}
				traced[r.Round] = true
				log("ice peer=%d round=%s lead=%t stage=%s local4=%d local6=%d pairs=%d sent4=%d sent6=%d recv4=%d recv6=%d result=%s quic=%s", ordinal[r.Peer], r.Round, r.Lead, r.Stage, r.Local4, r.Local6, r.Main.Pairs, r.Main.Sent4, r.Main.Sent6, r.Main.Received4, r.Main.Received6, r.Main.State, r.QUIC)
			}
			if r := w.ICE.Last; r != nil && r.NAT.Destinations != "" {
				log("nat observations=%s outcome=%s", r.NAT.Destinations, r.Main.State)
			}
			log("stats paths=%d relayStreams=%d switches=%d ready=%t checks=%d dials=%d rows=%d udp_seen=%t ice_attempt=%d ice_selected=%d ice_verified=%d", w.Connections, w.RelayStreams, w.RelaySwitches, w.Reserved, v.Stats.DirectChecks, v.Stats.Dials, len(v.Topology), w.Observed, w.ICE.Attempts, w.ICE.Selected, w.ICE.Verified)
			next = next.Add(5 * time.Second)
		}
		select {
		case result := <-results:
			log("result %s", result)
			if lab {
				put(strings.Fields(result)[0]+".result", result)
			}
		default:
		}
		key := fmt.Sprintf("job.%03d", seq)
		if ready(key) {
			var j job
			mustPlan(t, json.Unmarshal(read(key), &j))
			if id == j.From {
				data := make([]byte, j.Size)
				if lab {
					_, _ = prng.New(prng.NewSource(int64(seq) + 1000)).Read(data)
				} else {
					_, err := rand.Read(data)
					mustPlan(t, err)
				}
				f, err := s.host.Share(run, name(j.To), "file", "", false, data)
				mustPlan(t, err)
				hash := sha256.Sum256(data)
				log("offer %s bytes=%d sha=%x", key, len(data), hash[:8])
				put(key+".offer", invitation{f, hash})
			}
			if id == j.To {
				if !ready(key + ".offer") {
					time.Sleep(30 * time.Millisecond)
					continue
				}
				var q invitation
				mustPlan(t, json.Unmarshal(read(key+".offer"), &q))
				group.Go(func() {
					start := time.Now()
					call, done := context.WithTimeout(run, 105*time.Second)
					defer done()
					fetch := func(replay bool) error {
						p, ok := s.link.Identity(name(j.From))
						if !ok {
							return fmt.Errorf("pair disappeared")
						}
						p.TaskID = q.File.ID
						var receipt c.Receipt
						tr := &auditPull{meshLink: s.link.(*meshLink)}
						defer func() {
							if lab {
								for _, a := range tr.attempts {
									log("attempt %s offset=%d path=%s moves=%d", key, a.offset, a.session.DeliveryPath(), a.switches())
								}
							}
							log("path %s direct=%d relay=%d replay=%t peer=%d", key, tr.direct, tr.relay, replay, tr.peer)
						}()
						if j.Cut || j.Size == 16<<20 && ready("hold") {
							first, cut := true, false
							var lastOffset int64
							var err error
							receipt, err = s.host.ReceiveProgress(call, tr, p, q.File, func(offset int64) {
								if first || offset > 0 && offset <= lastOffset {
									log("cursor %s replay=%t offset=%d", key, replay, offset)
									first = false
								}
								lastOffset = offset
								if replay || cut || offset <= 0 {
									return
								}
								cut = true
								if !j.Cut {
									log("receiver pause %s offset=%d duration_ms=1200", key, offset)
									time.Sleep(1200 * time.Millisecond)
									return
								}
								log("checkpoint %s offset=%d", key, offset)
								if lab {
									a := tr.attempts[len(tr.attempts)-1]
									dialer := j.From
									if a.session.AuditDialer() {
										dialer = j.To
									}
									put("checkpoint", map[string]any{"dialer": dialer, "path": a.session.DeliveryPath(), "offset": offset})
								} else if err := os.WriteFile("checkpoint", []byte("ok"), 0600); err != nil {
									t.Error(err)
									return
								}
								for !ready("cut") && call.Err() == nil {
									time.Sleep(10 * time.Millisecond)
								}
							})
							if err != nil {
								return err
							}
						} else {
							out, err := s.host.Receive(call, tr, p, q.File)
							if err != nil {
								return err
							}
							receipt = out
						}
						if receipt.Status != c.Committed {
							return fmt.Errorf("incomplete %s", receipt.Status)
						}
						f, err := s.host.Inbox.OpenCommitted(call, p, receipt.Operation)
						if err != nil {
							return err
						}
						defer f.Close()
						digest := sha256.New()
						n, err := io.Copy(digest, f)
						if err != nil {
							return err
						}
						if n != int64(j.Size) || string(digest.Sum(nil)) != string(q.Hash[:]) {
							return fmt.Errorf("wrong body")
						}
						return nil
					}
					log("receive %s from=%d", key, j.From)
					err := fetch(false)
					results <- fmt.Sprintf("%s bytes=%d sha=%x elapsed_ms=%d err=%v", key, j.Size, q.Hash[:8], time.Since(start).Milliseconds(), err)
					if err != nil && j.Cut && !lab {
						for !ready("retry") && run.Err() == nil {
							time.Sleep(50 * time.Millisecond)
						}
						if run.Err() == nil {
							var finish context.CancelFunc
							call, finish = context.WithTimeout(run, 20*time.Second)
							defer finish()
							log("operator-retry %s err=%v", key, fetch(true))
						}
					}
				})
			}
			seq++
		}
		time.Sleep(100 * time.Millisecond)
	}
}
