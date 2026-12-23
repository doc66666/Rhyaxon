//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Terminate TCP, not TLS, in the loopback fixture. Pairing, authentication,
// admission, recovery and all data come from the normal mesh implementation.
type floodGate struct {
	net.Listener
	mu                sync.Mutex
	target            string
	sockets           map[net.Conn]bool
	down              bool
	accepted, dropped int
}

func newFloodGate(t *testing.T) *floodGate {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	mustPlan(t, err)
	g := &floodGate{Listener: ln, sockets: map[net.Conn]bool{}}
	t.Cleanup(func() { _ = ln.Close(); g.cut(true) })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go g.pipe(conn)
		}
	}()
	return g
}
func (g *floodGate) pipe(c net.Conn) {
	defer c.Close()
	g.mu.Lock()
	if g.down {
		g.dropped++
		g.mu.Unlock()
		return
	}
	g.accepted++
	g.sockets[c] = true
	target := g.target
	g.mu.Unlock()
	defer func() { g.mu.Lock(); delete(g.sockets, c); g.mu.Unlock() }()
	dst, err := net.DialTimeout("tcp", target, time.Second)
	if err != nil {
		return
	}
	defer dst.Close()
	go func() { _, _ = io.Copy(dst, c); dst.Close() }()
	_, _ = io.Copy(c, dst)
}
func (g *floodGate) cut(down bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.down = down
	if down {
		for c := range g.sockets {
			g.dropped++
			_ = c.Close()
		}
	}
}
func (g *floodGate) offline() bool { g.mu.Lock(); defer g.mu.Unlock(); return g.down }

type floodAudit struct {
	mu                                                                    sync.Mutex
	start                                                                 time.Time
	reads                                                                 map[string]int
	sent                                                                  map[string]int
	files                                                                 map[string]int
	grants                                                                map[string]int
	assignments                                                           int
	temporary                                                             int
	direct, backup, repeated, reused, brief, offers, output, repeatOutput int
	eager                                                                 int
}

func (a *floodAudit) event(f string, args ...any) {
	fmt.Printf("edge %d %s\n", time.Since(a.start).Milliseconds(), fmt.Sprintf(f, args...))
}

type floodLink struct {
	link
	raw  *meshLink
	gate *floodGate
	id   string
	a    *floodAudit
}

func (l *floodLink) maintain(ctx context.Context) {
	if !l.gate.offline() {
		l.link.maintain(ctx)
	}
}
func (l *floodLink) probeOffline(ctx context.Context, id, pin string) bool {
	return l.raw.probeOffline(ctx, id, pin)
}
func (l *floodLink) Query(ctx context.Context, p c.Principal, o c.Operation) (c.Receipt, error) {
	if l.gate.offline() {
		return c.Receipt{}, c.ErrOffline
	}
	return l.link.Query(ctx, p, o)
}
func (l *floodLink) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if l.gate.offline() {
		return c.Receipt{}, c.ErrOffline
	}
	reply, err := l.link.Send(ctx, p, r)
	a := l.a
	a.mu.Lock()
	defer a.mu.Unlock()
	if r.Capability == "share.list" {
		a.grants[r.To]++
	}
	if err != nil {
		if r.Capability == "project.chunk" {
			a.event("read error %s -> %s %v", r.To, l.id, err)
		}
		return reply, err
	}
	switch r.Capability {
	case bridge.ProjectCapability:
		var w bridge.TextWork
		_ = json.Unmarshal(r.Arguments, &w)
		if w.Source != nil {
			a.eager++
		}
		a.sent[r.OperationID]++
		a.assignments++
		n := 0
		if w.Index != nil {
			for _, part := range w.Index.Parts {
				n += part.Bytes
			}
		}
		a.offers += n
		a.event("assigned %s %s v%d offered=%d metadata=%d", r.StepID, r.To, r.PlanVersion, n, len(r.Arguments))
	case "project.chunk":
		var req bridge.ProjectChunk
		var body []byte
		if reply.Result == nil || json.Unmarshal(reply.Result.Data, &body) != nil || json.Unmarshal(r.Arguments, &req) != nil {
			break
		}
		if len(body) == 0 && req.Have != "" {
			a.reused++
			break
		}
		if r.To == "lab/sinan" {
			a.backup += len(body)
		} else {
			a.direct += len(body)
		}
		key := fmt.Sprintf("%s/%s/%d/%s", l.id, req.Path, req.Offset, projectDigest(string(body)))
		if a.reads[key] > 0 {
			a.repeated += len(body)
		}
		a.reads[key]++
		temporary := ctx.Value(dependencyKey{}) != nil
		if temporary {
			a.temporary += len(body)
		}
		a.event("file %s -> %s %s %dB copy=%d temporary=%t", r.To, l.id, req.Path, len(body), a.reads[key], temporary)
	case "project.goal":
		var goal string
		if reply.Result != nil {
			_ = json.Unmarshal(reply.Result.Data, &goal)
		}
		a.brief += len(goal)
		if goal != "" {
			key := l.id + "/goal/" + projectDigest(goal)
			if a.reads[key] > 0 {
				a.repeated += len(goal)
			}
			a.reads[key]++
		}
		a.event("brief %s %dB", l.id, len(goal))
	}
	return reply, nil
}

type floodReader struct {
	bridge.ArtifactReader
	link   *floodLink
	source string
	body   []byte
}

func (l *floodLink) OpenArtifact(ctx context.Context, o c.StreamOpen, off int64) (bridge.ArtifactReader, error) {
	if l.gate.offline() {
		return nil, c.ErrOffline
	}
	r, err := l.raw.OpenArtifact(ctx, o, off)
	if err != nil {
		return nil, err
	}
	return &floodReader{ArtifactReader: r, link: l, source: o.From}, nil
}
func (r *floodReader) Next(ctx context.Context) (c.ArtifactChunk, error) {
	if r.link.gate.offline() {
		return c.ArtifactChunk{}, c.ErrOffline
	}
	part, err := r.ArtifactReader.Next(ctx)
	if err == nil {
		a := r.link.a
		a.mu.Lock()
		defer a.mu.Unlock()
		a.output += len(part.Data)
		r.body = append(r.body, part.Data...)
		if part.Final {
			var files map[string]string
			if json.Unmarshal(r.body, &files) == nil {
				for path, body := range files {
					k := r.link.id + "/" + path + "/" + projectDigest(body)
					if a.files[k] > 0 {
						a.repeatOutput += len(body)
					}
					a.files[k]++
					a.event("output %s %s %dB copy=%d", r.source, path, len(body), a.files[k])
				}
			}
		}
	}
	return part, err
}
