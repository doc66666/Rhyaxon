//go:build mesh

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	emb "github.com/doc66666/Rhyaxon/internal/embedding"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func vectorWait(t *testing.T, label string, s *station, check func(embeddingStatus) bool) {
	t.Helper()
	until := time.Now().Add(45 * time.Second)
	for {
		status := s.vectors.status()
		if check(status) {
			return
		}
		if time.Now().After(until) {
			t.Fatalf("timeout %s, status=%+v inventory=%d", label, status, len(s.vectors.inventory().Items))
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func seedVectorHistory(t *testing.T, s *station, text string) {
	t.Helper()
	n := len(s.vectors.inventory().Items)
	_, err := s.engine.Send(rhyax.Command{Op: "chat", Text: "后台处理 " + text})
	mustPlan(t, err)
	vectorWait(t, "save history", s, func(embeddingStatus) bool { return len(s.vectors.inventory().Items) > n })
}

func TestEmbeddingOwnDeviceIsolation(t *testing.T) {
	owner := freshID("u-") + "/"
	g := enrolledStation(t, owner+freshID("d-"), offline{})
	client := enrolledStation(t, owner+freshID("d-"), offline{})
	deskPair(t, g, client)
	probe := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		var info emb.Description
		return client.vectors.remote(ctx, g.host.Node, emb.Describe, nil, &info)
	}
	if err := probe(); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("paired device should see an inactive encoder: %v", err)
	}
	deskDo(t, g, request{Op: "embedding.revoke", Peer: client.host.Node}, nil)
	if err := probe(); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("desk access must not override an encoder revocation: %v", err)
	}
	deskDo(t, g, request{Op: "embedding.allow", Peer: client.host.Node}, nil)
	deskDo(t, client, request{Op: "embedding.allow", Peer: g.host.Node}, nil)
	if err := probe(); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("provider should be inactive: %v", err)
	}
	deskDo(t, g, request{Op: "embedding.private"}, nil)
	if g.vectors.status().Sharing || !errors.Is(probe(), c.ErrDenied) {
		t.Fatal("private GPU still served peer")
	}
	if g.vectors.permission(client.host.Node) == "" {
		t.Fatal("inbound setting revoked outbound trust")
	}
	deskDo(t, g, request{Op: "embedding.share"}, nil)
	if !g.vectors.status().Sharing || !errors.Is(probe(), c.ErrDisabled) {
		t.Fatal("could not resume sharing")
	}
	if g.vectors.gpu() != nil || client.vectors.gpu() != nil {
		t.Fatal("sharing implicitly launched a model")
	}
	deskDo(t, g, request{Op: "embedding.revoke", Peer: client.host.Node}, nil)
	if err := probe(); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("expected revoked: %v", err)
	}
	if !g.deskIndex().Peers[0].Allowed {
		t.Fatal("independent desk grant was revoked")
	}
}

func TestEmbeddingGPURealMesh(t *testing.T) {
	if os.Getenv("RHYAX_TEST_CUDA") != "1" {
		t.Skip("requires a local CUDA encoder")
	}
	own := freshID("u-") + "/"
	id := func() string { return own + freshID("d-") }
	foreground := make(chan string, 16)
	model := modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "chat" {
			foreground <- in.Context
		}
		return "已记录。", nil
	})
	checkChat := func(node *station, text, want string, semantic bool) {
		t.Helper()
		before := node.vectors.status().Queries
		_, err := node.engine.Send(rhyax.Command{Op: "chat", Text: text})
		mustPlan(t, err)
		select {
		case x := <-foreground:
			_, recalled, ok := strings.Cut(x, "相关任务 · ")
			if !ok || !strings.Contains(recalled, want) {
				t.Fatalf("expected %s from retrieval, got %q", want, recalled)
			}
			if (node.vectors.status().Queries > before) != semantic {
				t.Fatal("incorrect retrieval route")
			}
		case <-time.After(4 * time.Second):
			t.Fatal("foreground stalled")
		}
	}
	network, device := t.TempDir(), id()
	launch := func(addr string) *station { return projectDesktop(t, device, network, addr, t.TempDir(), model) }
	const local = "127.0.0.1:0"
	g := launch(local)
	addr := g.link.(*meshLink).Addr()
	const clients = 4
	var nodes []*station
	for range clients {
		node := projectDesktop(t, id(), t.TempDir(), local, t.TempDir(), model)
		pairForProfile(t, g, node)
		nodes = append(nodes, node)
		deskDo(t, node, request{Op: "embedding.allow", Peer: device}, nil)
	}
	// Signed own-device pairing enables both directions by default.
	deskDo(t, g, request{Op: "embedding.revoke", Peer: nodes[0].host.Node}, nil)
	start := time.Now()
	deskDo(t, g, request{Op: "embedding.start"}, nil)
	vectorWait(t, "CUDA cold start", g, func(s embeddingStatus) bool { return s.Device != "" })
	t.Logf("cold start %s %+v", time.Since(start), g.vectors.gpu().Info())
	var d emb.Description
	if err := nodes[0].vectors.remote(t.Context(), device, emb.Describe, nil, &d); err == nil {
		t.Fatal("unilateral consent accepted")
	}
	for i, node := range nodes {
		deskDo(t, g, request{Op: "embedding.allow", Peer: node.host.Node}, nil)
		seedVectorHistory(t, node, fmt.Sprintf("#rail 高铁车票改签与退票规则 %d", i))
	}
	ready := func(n int) {
		for _, node := range nodes {
			vectorWait(t, "catch up", node, func(s embeddingStatus) bool { return s.Indexed == n && s.Pending == 0 && s.Providers == 1 })
			if node.vectors.gpu() != nil {
				t.Fatal("client started local inference")
			}
		}
	}
	ready(1)
	burst := func(round int, cut bool) {
		provider := g.vectors.gpu()
		before := provider.Info()
		var wg sync.WaitGroup
		var success atomic.Int32
		var mu sync.Mutex
		var elapsed []time.Duration
		gate := make(chan struct{})
		for i, node := range nodes {
			for j := range 3 {
				wg.Go(func() {
					<-gate
					ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
					defer cancel()
					q := emb.Request{Space: emb.Space, Query: true, Texts: []string{emb.QueryText(fmt.Sprintf("火车票如何退改签 %d-%d-%d", round, i, j))}}
					at := time.Now()
					reply, err := node.vectors.encode(ctx, q)
					if err != nil || reply.Verify(q) != nil {
						return
					}
					success.Add(1)
					mu.Lock()
					elapsed = append(elapsed, time.Since(at))
					mu.Unlock()
				})
			}
		}
		close(gate)
		if cut {
			until := time.Now().Add(time.Second)
			for provider.Info().Queue == 0 && success.Load() == 0 && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			mustPlan(t, g.link.Close())
		}
		wg.Wait()
		if cut {
			t.Logf("shutdown during burst: completed=%d interrupted=%d", success.Load(), 3*clients-success.Load())
			if success.Load() == 3*clients || provider.Info().Ready() {
				t.Fatal("missed outage")
			}
			return
		}
		after := provider.Info()
		if success.Load() != 3*clients {
			t.Fatalf("burst %d successes=%d before=%+v after=%+v", round, success.Load(), before, after)
		}
		slices.Sort(elapsed)
		t.Logf("burst %d: %d clients, %d/%d replies, %d GPU batches, median %s max %s", round, clients, success.Load(), 3*clients, after.Batches-before.Batches, elapsed[len(elapsed)/2], elapsed[len(elapsed)-1])
	}
	burst(1, false)
	burst(2, false)
	burst(3, true)
	off := time.Now()
	for _, node := range nodes {
		ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
		_, err := node.vectors.prepare(ctx, "高铁退票")
		cancel()
		if err == nil {
			t.Fatal("unexpected inference without provider")
		}
		seedVectorHistory(t, node, "线路检修与发车时间变更")
		seedVectorHistory(t, node, "#fruit 生鲜日结与库存管理")
	}
	for _, node := range nodes {
		vectorWait(t, "offline backlog", node, func(s embeddingStatus) bool {
			return s.Providers == 0 && s.Indexed == 1 && s.Pending == 2 && s.Fallbacks > 0
		})
	}
	t.Logf("offline after %s: 4 old records preserved, 8 pending, client %+v", time.Since(off), nodes[0].vectors.status())
	for _, node := range nodes {
		checkChat(node, "之前的生鲜日结与库存管理？", "生鲜", false)
	}
	t.Log("4/4 foreground lookups used the original tag index during outage")
	rejoin := time.Now()
	g = launch(addr)
	ready(3)
	t.Logf("automatic reconnect + backfill %s, provider %+v", time.Since(rejoin), g.vectors.gpu().Info())
	if g.vectors.gpu().Info().Inputs != 2*clients {
		t.Fatal("duplicate or incomplete repair")
	}
	for _, node := range nodes {
		inv := node.vectors.inventory()
		ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
		r, err := node.vectors.prepare(ctx, "高铁车票如何退票改签")
		mustPlan(t, err)
		hits, err := r.Rank(ctx, c.MemoryQuery{Scope: inv.Scope, Allowed: inv.Items, Limit: 1})
		cancel()
		mustPlan(t, err)
		if len(hits) != 1 || !slices.ContainsFunc(inv.Items, func(a c.MemoryCandidate) bool { return a.Revision == hits[0] && strings.Contains(a.Title, "高铁") }) {
			t.Fatalf("incorrect recall %v in %+v", hits, inv.Items)
		}
	}
	t.Log("4/4 semantic recalls correct")
	for _, node := range nodes {
		checkChat(node, "高铁车票如何退票改签？", "高铁", true)
	}
	t.Log("4/4 foreground lookups resumed semantic retrieval")
	burst(4, false)
	deskDo(t, g, request{Op: "embedding.revoke", Peer: nodes[0].host.Node}, nil)
	if _, err := nodes[0].vectors.prepare(t.Context(), "火车票"); err == nil {
		t.Fatal("revoked client could still encode")
	}
	if _, err := nodes[1].vectors.prepare(t.Context(), "火车票"); err != nil {
		t.Fatal("other client affected", err)
	}
	t.Log("revoked client denied, unrelated client still served")
}

func TestEmbeddingDeviceRecovery(t *testing.T) {
	if os.Getenv("RHYAX_TEST_CUDA") != "1" {
		t.Skip("requires CUDA")
	}
	own := freshID("u-") + "/"
	g := enrolledStation(t, own+freshID("d-"), offline{})
	client := enrolledStation(t, own+freshID("d-"), offline{})
	pairForProfile(t, g, client)
	var cards []emb.Device
	deskDo(t, g, request{Op: "embedding.devices"}, &cards)
	if len(cards) == 0 {
		t.Fatal("expected NVIDIA card")
	}
	id := cards[0].UUID
	if _, err := g.action(t.Context(), request{Op: "embedding.start", ID: "GPU-absent"}); err == nil {
		t.Fatal("accepted unavailable card")
	}
	deskDo(t, client, request{Op: "embedding.allow", Peer: g.host.Node}, nil)
	deskDo(t, g, request{Op: "embedding.allow", Peer: client.host.Node}, nil)
	deskDo(t, g, request{Op: "embedding.start", ID: id}, nil)
	online := func(s embeddingStatus) bool { return s.Providers == 1 }
	vectorWait(t, "published", client, online)
	initial := g.vectors.gpu()
	if g.vectors.status().Selected != id {
		t.Fatal("lost local device selection")
	}
	// Only the supervisor's visible inventory changes. The paired endpoints
	// and the operating system's driver remain online throughout.
	t.Setenv("CUDA_VISIBLE_DEVICES", "-1")
	vectorWait(t, "withdrawal", client, func(s embeddingStatus) bool { return s.Providers == 0 })
	if initial.Info().Ready() {
		t.Fatal("kept serving after GPU disappeared")
	}
	q := emb.Request{Space: emb.Space, Query: true, Texts: []string{emb.QueryText("采样")}}
	if _, err := client.vectors.encode(t.Context(), q); err == nil {
		t.Fatal("CPU fallback")
	}
	t.Setenv("CUDA_VISIBLE_DEVICES", id)
	start := time.Now()
	vectorWait(t, "automatic recovery", client, online)
	if initial == g.vectors.gpu() {
		t.Fatal("old provider still running")
	}
	if _, err := client.vectors.encode(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	t.Logf("GPU visibility restored, reloaded and served without restarting mesh after %v", time.Since(start))
	deskDo(t, g, request{Op: "embedding.stop"}, nil)
	vectorWait(t, "manual stop", client, func(s embeddingStatus) bool { return s.Providers == 0 })
}
