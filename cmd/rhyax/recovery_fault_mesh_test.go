//go:build mesh

package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Inject one lost chunk through the ordinary TLS transport. Test that a
// recovery cannot silently undo a cancellation, revocation or new pairing.
type recoveryFault struct {
	*dropChunk
	epoch   string
	recover func()
	waits   int
}

func (f *recoveryFault) TransferEpoch(string) string { return f.epoch }
func (f *recoveryFault) WaitForPeer(ctx context.Context, _, epoch string) error {
	if epoch != f.epoch || f.waits > 0 {
		return c.ErrDenied
	}
	f.waits++
	f.recover()
	return ctx.Err()
}
func TestRecoveryBoundaries(t *testing.T) {
	for _, mode := range []string{"cancel", "revoke", "replace", "reopen"} {
		t.Run(mode, func(t *testing.T) {
			owner := freshID("u-") + "/"
			a := enrolledStation(t, owner+freshID("d-"), offline{})
			b := enrolledStation(t, owner+freshID("d-"), offline{})
			pairForProfile(t, a, b)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			data := bytes.Repeat([]byte("m"), bridge.ChunkSize+200)
			file, err := a.host.Share(ctx, b.host.Node, "file", "", false, data)
			mustPlan(t, err)
			sender, ok := b.link.Identity(a.host.Node)
			if !ok {
				t.Fatal("pair")
			}
			sender.TaskID = file.ID
			dir := filepath.Join(t.TempDir(), "received")
			b.host.Inbox, err = bridge.OpenInbox(dir, b.host.Node)
			mustPlan(t, err)
			f := &recoveryFault{dropChunk: &dropChunk{link: b.link}, epoch: "first"}
			f.recover = func() {
				switch mode {
				case "cancel":
					stop()
				case "revoke":
					a.host.Revoke(file.ID)
				case "replace":
					f.epoch = "second"
				case "reopen":
					b.host.Inbox, err = bridge.OpenInbox(dir, b.host.Node)
					mustPlan(t, err)
				}
			}
			receipt, err := b.host.Receive(ctx, f, sender, file)
			if f.waits != 1 {
				t.Fatalf("waits=%d err=%v", f.waits, err)
			}
			if mode == "reopen" {
				mustPlan(t, err)
				if receipt.Status != c.Committed || !slices.Equal(f.offsets, []int64{0, bridge.ChunkSize, bridge.ChunkSize}) {
					t.Fatal(receipt.Status, f.offsets)
				}
				return
			}
			expected := c.ErrDenied
			if mode == "cancel" {
				expected = context.Canceled
			}
			if !errors.Is(err, expected) {
				t.Fatal(mode, err)
			}
			op := c.Operation{To: b.host.Node, OperationID: file.ID}
			if file, err := b.host.Inbox.OpenCommitted(t.Context(), sender, op); err == nil {
				file.Close()
				t.Fatal("partial publication")
			}
		})
	}
}
