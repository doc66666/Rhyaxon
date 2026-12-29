package mesh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// RPCs retain the v1 envelope, dispatcher and receipt semantics. Mux streams
// are unidirectional. The caller opens both directions before sending bytes,
// so a peer without a handler can decline without an ambiguous write.
var ErrNoMuxHandler = errors.New("peer did not accept mux RPC")

func rpcOpen(f wireFrame, from, to string, expires time.Time) c.StreamOpen {
	o := c.StreamOpen{Kind: c.StreamControl, StreamID: "rpc/" + f.RPCID, From: from, To: to, ViewVersion: 1, ExpiresAt: expires}
	if r := f.Request; r != nil {
		o.TaskID, o.OperationID, o.AttemptID, o.GrantRef = r.TaskID, r.OperationID, r.AttemptID, r.GrantRef
		if o.GrantRef == "" {
			o.GrantRef = "directory"
		}
		switch r.Capability {
		case "task.events", "task.snapshot", "sinan.snapshot", "project.chunk", "artifact.chunk", "screen.preview":
			o.Kind = c.StreamEvents
		}
	} else if f.Operation != nil {
		o.TaskID, o.OperationID, o.GrantRef = f.TaskID, f.Operation.OperationID, "receipt"
	}
	return o
}

func reverseRPC(o c.StreamOpen) c.StreamOpen {
	o.From, o.To = o.To, o.From
	o.StreamID = "reply/" + strings.TrimPrefix(o.StreamID, "rpc/")
	return o
}

func sendEnvelope(ctx context.Context, st *Stream, b []byte) error {
	for len(b) > 0 {
		n := min(len(b), maxMuxPayload)
		if err := st.Send(ctx, b[:n]); err != nil {
			st.Reset("send")
			return err
		}
		b = b[n:]
	}
	return st.Close()
}

func receiveEnvelope(ctx context.Context, st *Stream) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	for {
		f, err := st.Recv(ctx)
		if errors.Is(err, io.EOF) {
			return &buf, nil
		}
		if err != nil {
			return nil, err
		}
		if len(f.Payload) == 0 || buf.Len()+len(f.Payload) > maxFrameBytes+4 {
			return nil, ErrProtocol
		}
		buf.Write(f.Payload)
	}
}

func (s *Session) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if r.From != p.Node || r.TaskID != p.TaskID || r.To != s.peer.Node {
		return c.Receipt{}, c.ErrDenied
	}
	if r.ProtocolVersion != c.Version {
		return c.Receipt{}, c.ErrUnsupported
	}
	if r.MessageID == "" || r.OperationID == "" {
		return c.Receipt{}, c.ErrInvalid
	}
	return s.exchange(ctx, p, wireFrame{Kind: kindSend, Request: &r})
}
func (s *Session) Query(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	if op.To != s.peer.Node || op.OperationID == "" {
		return c.Receipt{}, c.ErrInvalid
	}
	return s.exchange(ctx, p, wireFrame{Kind: kindQuery, TaskID: p.TaskID, Operation: &op})
}

func (s *Session) exchange(parent context.Context, p c.Principal, f wireFrame) (c.Receipt, error) {
	var zero c.Receipt
	if err := s.node.checkLocal(p, true); err != nil {
		return zero, err
	}
	release, err := s.Reserve()
	if err != nil {
		return zero, err
	}
	defer release()
	id, err := newRPCID()
	if err != nil {
		return zero, err
	}
	f.Version, f.RPCID = c.Version, id
	var buf bytes.Buffer
	if err = writeFrame(&buf, f); err != nil {
		return zero, err
	}
	ctx, cancel := context.WithTimeout(parent, s.node.cfg.RPCTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	o := rpcOpen(f, s.localNode, s.peer.Node, deadline.UTC())
	out, err := s.OpenStream(ctx, o)
	if errors.Is(err, c.ErrDisabled) {
		return zero, ErrNoMuxHandler
	}
	if err != nil {
		return zero, err
	}
	defer out.Close()
	in, err := s.OpenStream(ctx, reverseRPC(o))
	if err != nil {
		return zero, err
	}
	defer in.Close()
	if err = sendEnvelope(ctx, out, buf.Bytes()); err != nil {
		return zero, err
	}
	raw, err := receiveEnvelope(ctx, in)
	if err != nil {
		if parent.Err() != nil {
			return zero, parent.Err()
		}
		if errors.Is(err, ErrProtocol) {
			return zero, err
		}
		return zero, fmt.Errorf("%w: missing RPC receipt: %v", c.ErrOffline, err)
	}
	reply, err := readReply(raw)
	if err != nil || raw.Len() != 0 || reply.Version != c.Version || reply.RPCID != id {
		return zero, ErrProtocol
	}
	if !reply.OK {
		if reply.Error == "" {
			return zero, ErrProtocol
		}
		return zero, errorFromCode(reply.Error)
	}
	if reply.Receipt == nil || reply.Receipt.TaskID != p.TaskID || reply.Receipt.Operation != (c.Operation{To: s.peer.Node, OperationID: o.OperationID}) {
		return zero, ErrProtocol
	}
	return *reply.Receipt, nil
}

// ServeHost pairs request and reply streams only within this authenticated
// session. No executor call occurs until both halves and the envelope agree.
func (s *Session) ServeHost(parent context.Context, artifact func(context.Context, *Stream)) {
	ctx, cancel := context.WithCancel(parent)
	var jobs sync.WaitGroup
	defer jobs.Wait()
	defer cancel()
	var mu sync.Mutex
	waiting := map[string]chan *Stream{}
	for {
		st, err := s.Accept(ctx)
		if err != nil {
			return
		}
		o := st.OpenInfo()
		if o.Kind == c.StreamArtifact && o.From == s.localNode && artifact != nil {
			jobs.Go(func() { defer st.Close(); artifact(ctx, st) })
			continue
		}
		if o.Kind != c.StreamControl && o.Kind != c.StreamEvents {
			st.Reset("unsupported")
			continue
		}
		if o.From == s.localNode {
			mu.Lock()
			ready := waiting[o.StreamID]
			if ready != nil {
				ready <- st
				delete(waiting, o.StreamID)
			}
			mu.Unlock()
			if ready == nil {
				st.Reset("unpaired")
			}
			continue
		}
		if !strings.HasPrefix(o.StreamID, "rpc/") {
			st.Reset("unsupported")
			continue
		}
		key := reverseRPC(o).StreamID
		ready := make(chan *Stream, 1)
		mu.Lock()
		if waiting[key] != nil {
			mu.Unlock()
			st.Reset("conflict")
			continue
		}
		waiting[key] = ready
		mu.Unlock()
		jobs.Go(func() {
			defer st.Close()
			call, stop := context.WithDeadline(ctx, minDeadline(o.ExpiresAt, time.Now().Add(s.node.cfg.RPCTimeout)))
			defer stop()
			select {
			case out := <-ready:
				s.serveRPC(call, st, out)
			case <-st.Done():
			case <-call.Done():
			}
			mu.Lock()
			if waiting[key] == ready {
				delete(waiting, key)
			}
			mu.Unlock()
			select {
			case late := <-ready:
				late.Reset("expired")
			default:
			}
		})
	}
}

func minDeadline(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (s *Session) serveRPC(ctx context.Context, in, out *Stream) {
	defer out.Close()
	o := in.OpenInfo()
	if reverseRPC(o) != out.OpenInfo() {
		out.Reset("mismatch")
		return
	}
	buf, err := receiveEnvelope(ctx, in)
	if err != nil {
		out.Reset("request")
		return
	}
	f, err := readFrame(buf)
	if err != nil || buf.Len() != 0 || (f.Kind != kindSend && f.Kind != kindQuery) || rpcOpen(f, s.peer.Node, s.localNode, o.ExpiresAt) != o || ctx.Err() != nil {
		out.Reset("invalid")
		return
	}
	var reply wireReply
	if s.readOnly && (f.Kind != kindSend || f.Request == nil || f.Request.Provider != "host" || f.Request.Capability != "project.chunk" ||
		f.Request.GrantRef == "" || s.node.cfg.ProjectReader == nil ||
		!s.node.AllowsProjectEdge(s.peer.Node, s.peer.PublicKey) ||
		s.node.cfg.ProjectReader(s.peer.PublicKey, f.Request.GrantRef) != s.peer.Node) {
		reply = wireReply{Version: uint32(c.Version), RPCID: f.RPCID, Error: errorCode(c.ErrDenied)}
	} else {
		reply = s.node.dispatch(ctx, s.peer, f)
	}
	if s.node.cfg.ReplyFault != nil && s.node.cfg.ReplyFault(f.Kind) != nil {
		out.Reset("unknown")
		return
	}
	var b bytes.Buffer
	if writeReply(&b, reply) != nil {
		out.Reset("reply")
		return
	}
	_ = sendEnvelope(ctx, out, b.Bytes())
}

// SendInteractive lets a short exchange use a measured faster relay without
// moving the mux or interrupting other streams. Pick once before dispatch.
// Keep the exact pinned epoch and never replay a submitted request.
func (s *Session) SendInteractive(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if s.readOnly || s.server || r.To != s.peer.Node || r.From != p.Node || r.TaskID != p.TaskID || r.ProtocolVersion != c.Version || r.MessageID == "" || r.OperationID == "" {
		return s.Send(ctx, p, r)
	}
	w := s.node.publicNet()
	if w == nil || len(w.lights) == 0 {
		return s.Send(ctx, p, r)
	}
	if w.fasterRelay(s.peer) > 0 {
		if err := s.node.checkLocal(p, true); err != nil {
			return c.Receipt{}, err
		}
		target, err := s.node.target(r.To)
		if err != nil || !samePair(target, s.peer) {
			return c.Receipt{}, c.ErrDenied
		}
		id, err := newRPCID()
		if err != nil {
			return c.Receipt{}, err
		}
		reply, err := s.node.rpc(ctx, target, wireFrame{Version: uint32(c.Version), RPCID: id, Kind: kindSend, Request: &r}, 1)
		if err != nil {
			return c.Receipt{}, err
		}
		if reply.Receipt == nil {
			return c.Receipt{}, ErrProtocol
		}
		return *reply.Receipt, nil
	}
	start := time.Now()
	out, err := s.Send(ctx, p, r)
	if err == nil {
		s.node.observePath(s.peer, s.conn, time.Since(start))
	}
	return out, err
}
