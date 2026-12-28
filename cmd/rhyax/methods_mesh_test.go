//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestMethodSharingLifecycle(t *testing.T) { methodScenario(t, false) }
func TestMethodRemoteCUDA(t *testing.T) {
	if os.Getenv("RHYAX_TEST_CUDA") != "1" {
		t.Skip("opt-in real CUDA")
	}
	methodScenario(t, true)
}

func methodScenario(t *testing.T, cuda bool) {
	ctx := t.Context()
	owner := freshID("u-") + "/"
	a := enrolledStation(t, owner+freshID("d-"), offline{})
	bID := owner + freshID("d-")
	dir := t.TempDir()
	input := make(chan string, 16)
	openB := func() *station {
		e, err := rhyax.New("", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
			if in.Role == "chat" {
				input <- in.WorkMethods
			}
			return "好的。", nil
		}))
		mustPlan(t, err)
		n := localStation(e, bID)
		mustPlan(t, n.connect(dir, "127.0.0.1:0"))
		return n
	}
	b := openB()
	closeB := func() { _ = b.link.Close(); b.engine.Close() }
	defer func() {
		if b != nil {
			closeB()
		}
	}()
	c := enrolledStation(t, owner+freshID("d-"), offline{})
	pairForProfile(t, a, b)
	pairForProfile(t, a, c)
	body := "先列出缺测和异常点，再附原始数据的行号。"
	call := func(n *station, r request) any {
		t.Helper()
		v, err := n.action(ctx, r)
		if err != nil {
			t.Fatalf("%s: %v", r.Op, err)
		}
		return v
	}
	denied := func(n *station, r request) {
		t.Helper()
		if _, err := n.action(ctx, r); err == nil {
			t.Fatal("unexpected access", r.Op)
		}
	}
	method := func(peer string) request {
		raw, _ := json.Marshal(map[string]any{"title": "实验报告复核", "body": body, "tags": []string{"实验报告", "数据复查"}, "peers": []string{peer}})
		return request{Op: "methods.publish", Payload: raw}
	}
	denied(a, method(owner+freshID("d-")))
	call(a, method(bID))
	mustPlan(t, b.link.refresh(ctx, a.host.Node))
	mustPlan(t, c.link.refresh(ctx, a.host.Node))
	if len(c.deskIndex().Methods) != 0 {
		t.Fatal("not selected")
	}
	cards := b.deskIndex().Methods
	if len(cards) != 1 {
		t.Fatal("missing authorized header", len(cards))
	}
	raw, _ := json.Marshal(b.deskIndex())
	if strings.Contains(string(raw), body) {
		t.Fatal("body in index")
	}
	header := cards[0]
	req := func(op string) request {
		raw, _ := json.Marshal(map[string]string{"version": header.Version})
		return request{Op: "methods." + op, Peer: a.host.Node, ID: header.ID, Payload: raw}
	}
	denied(c, req("preview"))
	denied(b, req("adopt"))
	preview := call(b, req("preview")).(map[string]string)
	if preview["body"] != body {
		t.Fatal("preview")
	}
	// Late replies from before publication must not reset the user's preview.
	b.link.(*meshLink).syncMethods(ctx, a.host.Node, 0)
	if len(b.deskIndex().Methods) != 1 {
		t.Fatal("late empty directory erased publication")
	}
	chat := func(goal string, want bool) {
		t.Helper()
		_, err := b.engine.Send(rhyax.Command{Op: "chat", Text: goal})
		mustPlan(t, err)
		select {
		case got := <-input:
			if strings.Contains(got, body) != want {
				t.Fatalf("goal %q work method mismatch: %q", goal, got)
			}
		case <-time.After(6 * time.Second):
			t.Fatal("no chat")
		}
	}
	chat("实验报告怎么写？", false)
	call(b, req("adopt"))
	mustPlan(t, a.link.refresh(ctx, bID))
	if !slices.Contains(a.deskIndex().Methods[0].AdoptedBy, bID) {
		t.Fatal("missing acknowledgement")
	}
	chat("请告诉我实验报告应该如何复核", true)
	chat("如何制作法式面包", false)
	if cuda {
		gpu := enrolledStation(t, owner+freshID("d-"), offline{})
		pairForProfile(t, gpu, b)
		call(gpu, request{Op: "embedding.allow", Peer: bID})
		call(gpu, request{Op: "embedding.start"})
		call(b, request{Op: "embedding.allow", Peer: gpu.host.Node})
		vectorWait(t, "GPU online", b, func(s embeddingStatus) bool { return s.Providers == 1 && !s.GPU })
		before := b.vectors.status().Queries
		chat("如何复核实验报告？", true)
		if b.vectors.status().Queries <= before || b.vectors.gpu() != nil {
			t.Fatal("no remote semantic match")
		}
		if len(gpu.deskIndex().Methods) != 0 {
			t.Fatal("GPU permission granted memory access")
		}
		t.Logf("GPU inputs=%d, recipient local GPU disabled", gpu.vectors.gpu().Info().Inputs)
		call(b, request{Op: "embedding.revoke", Peer: gpu.host.Node})
		chat("实验报告怎么写？", true)
		call(gpu, request{Op: "embedding.stop"})
	}
	if b.deskIndex().Methods[0].Uses == 0 {
		t.Fatal("usage not recorded")
	}
	closeB()
	b = nil
	call(a, req("forget"))
	b = openB()
	chat("实验报告需要哪些内容", true)
	mustPlan(t, b.link.refresh(ctx, a.host.Node))
	chat("怎样复核实验报告？", false)
	denied(b, req("preview"))
	if len(b.deskIndex().Methods) != 0 {
		t.Fatal("revocation left knowledge")
	}
	t.Log("index only -> reviewed -> adopted -> relevant chat -> offline copy -> resync revoked")
}
