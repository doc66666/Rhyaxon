package mesh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestSessionRPCAmbiguousWrite(t *testing.T) {
	a, b, fake, lab := pairedEnv(t, nil, func(cfg *Config) {
		cfg.ReplyFault = dropFirstReply(kindSend)
		cfg.MuxHandler = func(s *Session) { s.ServeHost(t.Context(), nil) }
	})
	if err := fake.Allow(lab.Owner, lab.Request); err != nil {
		t.Fatal(err)
	}
	s := dialMuxTest(t, a, b)
	if _, err := s.Send(t.Context(), lab.Owner, lab.Request); !errors.Is(err, c.ErrOffline) {
		t.Fatal("lost response", err)
	}
	got, err := s.Query(t.Context(), lab.Owner, lab.Request.Operation())
	if err != nil || got.Status != c.Committed || got.Operation != lab.Request.Operation() {
		t.Fatal(got, err)
	}
	if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
		t.Fatal(writes, receipts)
	}
	forged := lab.Owner
	forged.Subject = "unknown"
	if _, err := s.Send(t.Context(), forged, lab.Request); !errors.Is(err, c.ErrDenied) {
		t.Fatal("wrong principal", err)
	}
}

type echoMuxExecutor struct{ c.Executor }

func (echoMuxExecutor) Accept(_ context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	return c.Receipt{TaskID: p.TaskID, Operation: r.Operation(), Status: c.Committed, Result: &c.Result{Data: r.Arguments}}, nil
}

func TestSessionRPCFragmentAndCancel(t *testing.T) {
	a := newTestNode(t, t.TempDir(), "A/one", "A", nil, nil)
	b := newTestNode(t, t.TempDir(), "A/two", "A", echoMuxExecutor{}, func(cfg *Config) {
		cfg.MuxHandler = func(s *Session) { s.ServeHost(t.Context(), nil) }
	})
	pairTestNodes(t, a, b)
	s := dialMuxTest(t, a, b)
	p := c.Principal{Node: "A/one", Subject: "A", Audience: "owner", TaskID: "T"}
	r := peersRequest(p, time.Now().Add(time.Minute))
	r.To = "A/two"
	r.Arguments, _ = json.Marshal(strings.Repeat("x", 3*maxMuxPayload+1))
	// Abort after the first half opens. Other requests remain usable.
	o := rpcOpen(wireFrame{RPCID: "orphan", Request: &r}, p.Node, r.To, r.ExpiresAt.UTC())
	half, err := s.OpenStream(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	half.Reset("cancel")
	got, err := s.Send(t.Context(), p, r)
	if err != nil || got.Result == nil || !bytes.Equal(got.Result.Data, r.Arguments) {
		t.Fatal("fragmented RPC mismatch", err)
	}
}
