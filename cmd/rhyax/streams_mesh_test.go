//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type streamLog struct{ c.FlowStore }

func (streamLog) Snapshot(_ context.Context, _ c.Principal, id string) (c.Snapshot, error) {
	return c.Snapshot{TaskID: id, Seq: 5}, nil
}
func (l streamLog) Flow(ctx context.Context, p c.Principal, id string) (c.Flow, error) {
	snap, err := l.Snapshot(ctx, p, id)
	return c.Flow{Snapshot: snap}, err
}
func (streamLog) After(_ context.Context, _ c.Principal, id string, after uint64) ([]c.Event, error) {
	if after == 5 {
		return nil, nil
	}
	if after != 4 {
		return nil, c.ErrGap
	}
	return []c.Event{{TaskID: id, Seq: 5, State: "running"}}, nil
}

// Observe real TLS RPCs. Interrupt after the first durable chunk and reopen
// the receiver's inbox, without replacing the paired transport with a mock.
type dropChunk struct {
	link
	offsets []int64
}

func (d *dropChunk) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if r.Capability == "artifact.chunk" {
		var offset int64
		if err := json.Unmarshal(r.Arguments, &offset); err != nil {
			return c.Receipt{}, err
		}
		d.offsets = append(d.offsets, offset)
		if len(d.offsets) == 2 {
			return c.Receipt{}, c.ErrOffline
		}
	}
	return d.link.Send(ctx, p, r)
}
func TestMeshStreamResumeAndTaskCursor(t *testing.T) {
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	start := func(dir, node string) *station {
		s := &station{host: &bridge.Host{Node: node, Owner: "team", Store: streamLog{}}}
		must(s.connect(dir, "127.0.0.1:0"))
		t.Cleanup(func() { s.link.Close() })
		return s
	}
	root := t.TempDir()
	a, b := start(t.TempDir(), "team/a"), start(root, "team/b")
	pair := func(s *station, op string, input any) any {
		raw, err := json.Marshal(input)
		must(err)
		out, err := s.link.Pair(op, raw)
		must(err)
		return out
	}
	pair(a, "complete", pair(b, "accept", pair(a, "invite", nil)))
	peers, err := a.link.Directory(ctx)
	must(err)
	if len(peers) != 1 || peers[0].Node != b.host.Node || !peers[0].Online {
		t.Fatal("catalog did not reach paired peer", peers)
	}
	share, err := a.host.Share(ctx, b.host.Node, "task", "T", false, nil)
	must(err)
	req := request{Peer: a.host.Node, Op: "events", Share: share, AfterSeq: 4}
	out, err := b.action(ctx, req)
	must(err)
	page := out.(eventPage)
	if page.Snapshot != nil || len(page.Events) != 1 || page.Cursor.AfterSeq != 5 {
		t.Fatal(page)
	}
	req.AfterSeq = 1
	out, err = b.action(ctx, req)
	must(err)
	if p := out.(eventPage); p.Snapshot == nil || p.Snapshot.Seq != 5 || p.Cursor.AfterSeq != 5 || len(p.Events) != 0 {
		t.Fatal(p)
	}
	req.Share.ViewVersion++
	if _, err = b.action(ctx, req); !errors.Is(err, c.ErrDenied) {
		t.Fatal("wrong view", err)
	}
	a.host.Revoke(share.ID)
	req.Share = share
	if _, err = b.action(ctx, req); !errors.Is(err, c.ErrDenied) {
		t.Fatal("revoked task", err)
	}

	data := bytes.Repeat([]byte("abc"), bridge.ChunkSize/2)
	file, err := a.host.Share(ctx, b.host.Node, "file", "", false, data)
	must(err)
	d := &dropChunk{link: b.link}
	b.link = d
	pull := request{Peer: a.host.Node, Op: "receive", Share: file}
	if _, err = b.action(ctx, pull); !errors.Is(err, c.ErrOffline) {
		t.Fatal("interrupt", err)
	}
	peer, ok := b.link.Identity(a.host.Node)
	if !ok {
		t.Fatal("missing peer")
	}
	peer.TaskID = file.ID
	op := c.Operation{To: b.host.Node, OperationID: file.ID}
	if _, err = b.host.Inbox.OpenCommitted(ctx, peer, op); !errors.Is(err, c.ErrConflict) {
		t.Fatal("partial published", err)
	}
	b.host.Inbox, err = bridge.OpenInbox(filepath.Join(root, "received"), b.host.Node)
	must(err)
	for range 2 {
		out, err = b.action(ctx, pull)
		must(err)
		if result := out.(c.Receipt); result.Operation != op || result.Status != c.Committed {
			t.Fatal(result)
		}
	}
	if !slices.Equal(d.offsets, []int64{0, bridge.ChunkSize, bridge.ChunkSize}) {
		t.Fatal("retransmitted prefix", d.offsets)
	}
	f, err := b.host.Inbox.OpenCommitted(ctx, peer, op)
	must(err)
	defer f.Close()
	got, err := io.ReadAll(f)
	must(err)
	if !bytes.Equal(got, data) {
		t.Fatal("payload changed")
	}
}
