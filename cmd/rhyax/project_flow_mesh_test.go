//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

type trafficEvent struct {
	MS                         int64
	From, To, Kind, Step, File string
	Bytes, Offered             int
}
type traffic struct {
	mu              sync.Mutex
	start           time.Time
	events          []trafficEvent
	outage          time.Duration
	offline, op     string
	until           time.Time
	lost, recovered int
	sends           map[string]int
	breakRead       bool
	cutTLS, cutOK   bool
	cutOnCommit     string
}
type meteredLink struct {
	link
	self string
	m    *traffic
}

func (m *traffic) attach(s *station) {
	s.link = &meteredLink{s.link, s.host.Node, m}
}

func (m *traffic) record(e trafficEvent) {
	e.MS = time.Since(m.start).Milliseconds()
	m.events = append(m.events, e)
}

func (l *meteredLink) disconnected(to string) bool {
	m := l.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Now().Before(m.until) && (l.self == m.offline || to == m.offline) {
		m.lost++
		return true
	}
	return false
}

// Preserve the production streaming path when recording project traffic.
func (l *meteredLink) OpenArtifact(ctx context.Context, o c.StreamOpen, off int64) (bridge.ArtifactReader, error) {
	if l.disconnected(o.From) {
		return nil, c.ErrOffline
	}
	tr, ok := l.link.(bridge.ArtifactTransport)
	if !ok {
		return nil, c.ErrUnsupported
	}
	reader, err := tr.OpenArtifact(ctx, o, off)
	if err != nil {
		return nil, err
	}
	return &meteredReader{reader, l, o.From}, nil
}

type meteredReader struct {
	bridge.ArtifactReader
	l    *meteredLink
	from string
}

func (r *meteredReader) Next(ctx context.Context) (c.ArtifactChunk, error) {
	if r.l.disconnected(r.from) {
		return c.ArtifactChunk{}, c.ErrOffline
	}
	part, err := r.ArtifactReader.Next(ctx)
	if err == nil {
		r.l.m.mu.Lock()
		r.l.m.record(trafficEvent{Kind: "artifact.stream", From: r.from, To: r.l.self, Bytes: len(part.Data)})
		r.l.m.mu.Unlock()
	}
	return part, err
}

// Partition injection covers both pooled RPC and independent liveness
// probes. Ordinary probes use the real paired TLS connection.
func (l *meteredLink) Directory(ctx context.Context) ([]c.VisiblePeer, error) {
	peers, err := l.link.Directory(ctx)
	for i, p := range peers {
		if l.disconnected(p.Node) {
			peers[i].Online = false
			peers[i].Route = "offline"
		}
	}
	return peers, err
}

func (l *meteredLink) Query(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	if l.disconnected(op.To) {
		return c.Receipt{}, c.ErrOffline
	}
	r, err := l.link.Query(ctx, p, op)
	m := l.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil && op.OperationID == m.cutOnCommit && m.cutOnCommit != "" && r.Status == c.Committed {
		m.cutOnCommit = ""
		m.offline, m.until = op.To, time.Now().Add(12*time.Minute)
		m.record(trafficEvent{Kind: "lost.commit", From: op.To, To: l.self})
		return c.Receipt{}, c.ErrOffline
	}
	if err == nil && op.OperationID == m.op && m.recovered == 0 {
		m.recovered++
		m.record(trafficEvent{Kind: "recover", From: l.self, To: op.To})
	}
	return r, err
}
func (l *meteredLink) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if l.disconnected(r.To) {
		return c.Receipt{}, c.ErrOffline
	}
	m := l.m
	if r.Capability == "project.chunk" {
		m.mu.Lock()
		interrupt := m.breakRead && r.To != "lab/sinan"
		if interrupt {
			m.breakRead = false
		}
		m.mu.Unlock()
		if interrupt {
			return c.Receipt{}, c.ErrOffline
		}
	}
	reply, err := l.link.Send(ctx, p, r)
	if err != nil {
		return reply, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch r.Capability {
	case bridge.ProjectCapability:
		if m.sends == nil {
			m.sends = map[string]int{}
		}
		m.sends[r.OperationID]++
		var w bridge.TextWork
		_ = json.Unmarshal(r.Arguments, &w)
		e := trafficEvent{From: l.self, To: r.To, Step: r.StepID, Kind: "assignment", Bytes: len(r.Arguments)}
		if w.Source != nil {
			e.Kind = "eager"
		}
		if w.Index != nil {
			for _, part := range w.Index.Parts {
				e.Offered += part.Bytes
			}
		}
		m.record(e)
		// Sever both directions at the transport boundary immediately after
		// real admission. This loses the ACK as well as subsequent queries.
		if m.outage > 0 && m.op == "" && reply.Status == c.Accepted {
			m.op, m.offline = r.OperationID, r.To
			if m.cutTLS {
				if base, ok := l.link.(*meshLink); ok {
					base.pool.mu.Lock()
					existing := base.pool.peers[r.To]
					var closeConn func() error
					if existing != nil && existing.session != nil {
						closeConn = existing.session.Close
					}
					base.pool.mu.Unlock()
					if closeConn != nil {
						m.cutOK = closeConn() == nil
					}
				}
			}
			m.until = time.Now().Add(m.outage)
			m.record(trafficEvent{Kind: "disconnect", From: r.To, Step: r.StepID})
			return c.Receipt{}, c.ErrOffline
		}
	case bridge.GuideCapability, "sinan.change":
		m.record(trafficEvent{Kind: r.Capability, From: l.self, To: r.To, Step: r.StepID, Bytes: len(r.Arguments)})
	case "project.goal":
		var goal string
		if reply.Result != nil {
			_ = json.Unmarshal(reply.Result.Data, &goal)
		}
		m.record(trafficEvent{Kind: r.Capability, From: r.To, To: l.self, Bytes: len(goal)})
	case "artifact.chunk", "project.chunk":
		var q bridge.ProjectChunk
		var data []byte
		_ = json.Unmarshal(r.Arguments, &q)
		if reply.Result != nil {
			_ = json.Unmarshal(reply.Result.Data, &data)
		}
		kind := r.Capability
		if q.Have != "" && len(data) == 0 {
			kind = "project.reuse"
		}
		m.record(trafficEvent{Kind: kind, From: r.To, To: l.self, File: q.Path, Bytes: len(data)})
	}
	return reply, err
}

func TestSelectivePeerRead(t *testing.T) {
	for _, mode := range []string{"direct", "fallback", "blocked", "temporary", "temporary-fallback", "temporary-relay"} {
		drop := strings.HasSuffix(mode, "fallback")
		ephemeral := strings.HasPrefix(mode, "temporary")
		blocked := mode == "blocked"
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			var lighthouse string
			if mode == "temporary-relay" {
				addr, dir := testLightAddress(t), t.TempDir()
				mustPlan(t, mesh.InitLighthouse(dir, addr))
				ctx, stop := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- mesh.ServeLighthouse(ctx, dir, addr, false) }()
				t.Cleanup(func() {
					stop()
					if err := <-done; err != nil {
						t.Error(err)
					}
				})
				lighthouse = filepath.Join(dir, "lighthouse.json")
			}
			leader := projectStationPath(t, "sinan", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
				if in.Role == "navigator" {
					return `{"steps":[{"id":"make","node":"lab/one","check":"make"},{"id":"check","node":"lab/two","check":"verify","depends":["make"]}]}`, nil
				}
				if strings.Contains(in.Goal, "workerBlock") && strings.Contains(in.Goal, "missing field") {
					return `{"redo":"make","feedback":"add field"}`, nil
				}
				return `{"answer":"ready"}`, nil
			}), filepath.Join(root, "leader"), nil, lighthouse)
			n := &traffic{start: time.Now(), breakRead: drop}
			var workers []*station
			for _, name := range []string{"one", "two"} {
				var calls atomic.Int32
				h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					i := int(calls.Add(1))
					write := func(p, text string) { replyProjectTool(w, i, "write_file", map[string]string{"path": p, "text": text}) }
					if name == "one" {
						if blocked && i == 4 {
							replyProjectTool(w, i, "read_task", map[string]string{})
							return
						}
						if blocked && i == 5 {
							write("value.cjs", "module.exports=42")
							return
						}
						if blocked && i == 1 {
							write("value.cjs", "module.exports=41")
							return
						}
						switch i {
						case 1:
							write("value.cjs", "module.exports=42")
							return
						case 2:
							write("other.md", strings.Repeat("not needed ", 3000))
							return
						}
					} else {
						switch i {
						case 1, 2:
							if blocked && i == 1 {
								w.Header().Set("Content-Type", "application/json")
								_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"BLOCKED: missing field"}}]}`))
								return
							}
							replyProjectTool(w, i, "read_file", map[string]string{"path": "value.cjs"})
							return
						case 3:
							write("check.test.cjs", "require('node:test')('value',()=>require('node:assert').equal(require('./value.cjs'),42))")
							return
						case 4:
							replyProjectTool(w, i, "run_command", map[string]string{"command": "node --test"})
							return
						}
					}
					replyProjectTool(w, 0, "", nil)
				}))
				t.Cleanup(h.Close)
				m, err := rhyax.NewChatModel(h.URL, "local-test", "fixture")
				mustPlan(t, err)
				var s *station
				if lighthouse != "" {
					s = projectStationPath(t, name, m, filepath.Join(root, name), nil, lighthouse)
				} else {
					s = planNode(t, name, m)
				}
				grantProject(t, leader, s, name)
				workers = append(workers, s)
			}
			if ephemeral {
				for _, s := range workers {
					mustPlan(t, leader.link.refresh(t.Context(), s.host.Node))
				}
			} else {
				pairPlan(t, workers[0], workers[1])
			}
			n.attach(leader)
			for _, s := range workers {
				n.attach(s)
			}
			id, err := leader.startPlan(planInput{Goal: "check", Project: true, Discover: ephemeral, Peers: []string{"lab/one", "lab/two"}})
			mustPlan(t, err)
			v := leader.plans.get(id)
			defer v.cancel()
			select {
			case <-v.done:
			case <-time.After(40 * time.Second):
				t.Fatal("timeout")
			}
			if ephemeral && !drop && v.snapshot().Phase == "completed" {
				checkDependencyPool(t, leader, v, workers[0], workers[1])
			}
			n.mu.Lock()
			defer n.mu.Unlock()
			p := v.snapshot()
			if p.Phase != "completed" || !strings.Contains(p.Partial["check"], "exit 0") {
				t.Fatal(p, n.events)
			}
			reads, goals := 0, 0
			for _, e := range n.events {
				if e.Kind == "project.goal" {
					goals++
				}
				if e.Kind == "eager" {
					t.Fatal(e)
				}
				if e.Kind == "project.chunk" {
					reads++
					if e.File != "value.cjs" || e.To != "lab/two" || e.Bytes != 17 || (e.From == "lab/sinan") != drop {
						t.Fatal(e)
					}
				}
			}
			if reads != 1 || n.breakRead || blocked && (p.Round != 2 || goals != 1) {
				t.Fatal(n.events)
			}
		})
	}
}

func TestDocumentRepair(t *testing.T) {
	for _, extraCode := range []bool{false, true} {
		name := "preserve"
		if extraCode {
			name = "mixed-change"
		}
		t.Run(name, func(t *testing.T) {
			var reviews, docs, work atomic.Int32
			leader := projectStation(t, "sinan", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
				if in.Role == "navigator" {
					return `{"steps":[{"id":"docs","node":"lab/docs","check":"describe"},{"id":"code","node":"lab/code","check":"build","depends":["docs"]}]}`, nil
				}
				if reviews.Add(1) == 1 {
					if !strings.Contains(in.Goal, `"unresolvedExamples":{"README.md":["./index.js","./route.js"]}`) {
						return "", errors.New("missing stale documentation references")
					}
					return `{"redo":"docs","feedback":"correct name","docsOnly":true}`, nil
				}
				if strings.Contains(in.Goal, "unresolvedExamples") || !strings.Contains(in.Goal, "本轮合并后已实际运行") {
					return "", errors.New("stale review evidence")
				}
				return `{"answer":"ok"}`, nil
			}), t.TempDir())
			for _, role := range []string{"docs", "code"} {
				h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					write := func(i int, path, text string) {
						replyProjectTool(w, i, "write_file", map[string]string{"path": path, "text": text})
					}
					if role == "docs" {
						switch docs.Add(1) {
						case 1:
							write(1, "README.md", "require('./index.js'); require('./route.js'); require('./index.js'); require('./ok.test.cjs')")
							return
						case 3:
							write(3, "README.md", "new")
							return
						case 4:
							if extraCode {
								write(4, "extra.cjs", "module.exports=42")
								return
							}
						}
					} else if work.Add(1) == 1 {
						write(1, "ok.test.cjs", "require('node:test')('ok',()=>{})")
						return
					}
					replyProjectTool(w, 0, "", nil)
				}))
				t.Cleanup(h.Close)
				m, err := rhyax.NewChatModel(h.URL, "local-test", "fixture")
				mustPlan(t, err)
				grantProject(t, leader, planNode(t, role, m), role)
			}
			id, err := leader.startPlan(planInput{Project: true, Goal: "correct docs", Peers: []string{"lab/docs", "lab/code"}})
			mustPlan(t, err)
			v := leader.plans.get(id)
			defer v.cancel()
			select {
			case <-v.done:
			case <-time.After(45 * time.Second):
				t.Fatal("timeout")
			}
			p := v.snapshot()
			want := int32(2)
			if extraCode {
				want = 3
			}
			if work.Load() != want || reviews.Load() != 2 || p.Phase != "completed" || len(p.Checks) != 2 || v.files["docs"]["README.md"] != "new" {
				t.Fatal(p, work.Load(), reviews.Load())
			}
		})
	}
}

func TestProjectCachedReadStillChecksCurrentGrant(t *testing.T) {
	a, b := planNode(t, "sinan", offline{}), planNode(t, "worker", offline{})
	pairPlan(t, a, b)
	n := &traffic{start: time.Now()}
	n.attach(b)
	cache := &bridge.ProjectCache{}
	files := map[string]string{"x.js": "first"}
	grant := func(attempt string) *bridge.ProjectIndex {
		reader := bridge.ProjectReader{Peer: b.host.Node, Attempt: attempt, Task: "same-task"}
		token, err := a.host.ExposeProject(reader, files, "goal")
		mustPlan(t, err)
		return &bridge.ProjectIndex{Task: reader.Task, Backup: token, Attempt: attempt, Parts: map[string]bridge.ProjectPart{"x.js": {Bytes: len(files["x.js"]), Digest: projectDigest(files["x.js"])}}}
	}
	read := func(idx *bridge.ProjectIndex) (string, error) {
		return b.pullProject(t.Context(), a.host.Node, idx, "x.js", cache)
	}
	for _, id := range []string{"one", "two"} {
		idx := grant(id)
		text, err := read(idx)
		mustPlan(t, err)
		if text != "first" {
			t.Fatal(text)
		}
		a.host.Revoke(idx.Backup)
		if _, err = read(idx); err == nil {
			t.Fatal("revoked cache hit")
		}
	}
	files = map[string]string{"x.js": "newer"}
	idx := grant("three")
	text, err := read(idx)
	mustPlan(t, err)
	if text != "newer" || len(n.events) != 3 || n.events[1].Kind != "project.reuse" || n.events[2].Bytes != 5 {
		t.Fatal(text, n.events)
	}
	bad := idx.Parts["x.js"]
	bad.Digest = projectDigest("bogus")
	idx.Parts["x.js"] = bad
	if _, err := read(idx); err == nil {
		t.Fatal("bad digest accepted")
	}
}
