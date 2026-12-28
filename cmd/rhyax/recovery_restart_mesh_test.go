//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Use a separate recipient so that no deferred close, cleanup or memory state
// can account for a recovered prefix. The sender remains alive across boots.
type crashAfterChunk struct{ link }

func (d crashAfterChunk) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if r.Capability == "artifact.chunk" {
		var offset int64
		if json.Unmarshal(r.Arguments, &offset) == nil && offset == bridge.ChunkSize {
			os.Exit(43)
		}
	}
	return d.link.Send(ctx, p, r)
}

func TestReceiverCrash(t *testing.T) {
	start := func(dir, node string) *station {
		s := &station{host: &bridge.Host{Node: node, Owner: "team", Store: streamLog{}}}
		mustPlan(t, s.connect(dir, "127.0.0.1:0"))
		return s
	}
	ctx, stop := context.WithTimeout(t.Context(), 25*time.Second)
	defer stop()
	if dir := os.Getenv("RHYAX_TEST_CRASH_RECEIVER"); dir != "" {
		b := start(dir, "team/b")
		defer b.link.Close()
		var offer bridge.Share
		raw, err := os.ReadFile(filepath.Join(dir, "test-offer.json"))
		mustPlan(t, err)
		mustPlan(t, json.Unmarshal(raw, &offer))
		p, _ := b.link.Identity("team/a")
		_, err = b.host.Receive(ctx, crashAfterChunk{b.link}, p, offer)
		t.Fatal("no interruption", err)
	}
	a := start(t.TempDir(), "team/a")
	defer a.link.Close()
	dir := t.TempDir()
	b := start(dir, "team/b")
	pairPlan(t, a, b)
	mustPlan(t, b.link.Close())
	data := bytes.Repeat([]byte("data"), bridge.ChunkSize)
	file, err := a.host.Share(ctx, "team/b", "file", "", false, data)
	mustPlan(t, err)
	raw, err := json.Marshal(file)
	mustPlan(t, err)
	mustPlan(t, os.WriteFile(filepath.Join(dir, "test-offer.json"), raw, 0600))
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReceiverCrash$")
	child.Env = append(os.Environ(), "RHYAX_TEST_CRASH_RECEIVER="+dir)
	out, err := child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 43 {
		t.Fatalf("child exit %v %s", err, out)
	}
	next := start(dir, "team/b")
	defer next.link.Close()
	p, _ := next.link.Identity("team/a")
	p.TaskID = file.ID
	op := c.Operation{To: "team/b", OperationID: file.ID}
	if f, err := next.host.Inbox.OpenCommitted(ctx, p, op); err == nil {
		f.Close()
		t.Fatal("unverified file published")
	}
	var offsets []int64
	receipt, err := next.host.ReceiveProgress(ctx, next.link, p, file, func(n int64) { offsets = append(offsets, n) })
	mustPlan(t, err)
	if receipt.Operation != op || len(offsets) == 0 || offsets[0] != bridge.ChunkSize {
		t.Fatal("resumed at", offsets)
	}
	f, err := next.host.Inbox.OpenCommitted(ctx, p, op)
	mustPlan(t, err)
	defer f.Close()
	got, err := io.ReadAll(f)
	mustPlan(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("body changed")
	}
	t.Logf("receiver exited at checkpoint, original share offsets=%v verified=%d", offsets, len(got))
}
