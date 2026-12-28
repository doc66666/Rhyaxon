package mesh

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type artifactServeLog struct {
	mu           sync.Mutex
	resumes      []int64
	sentByResume map[int64][]int64
}

func (l *artifactServeLog) recordResume(off int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.resumes = append(l.resumes, off)
	if l.sentByResume == nil {
		l.sentByResume = map[int64][]int64{}
	}
	l.sentByResume[off] = nil
}

func (l *artifactServeLog) recordSend(resume, off int64) {
	l.mu.Lock()
	l.sentByResume[resume] = append(l.sentByResume[resume], off)
	l.mu.Unlock()
}

func (l *artifactServeLog) snapshot() ([]int64, map[int64][]int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	resumes := append([]int64(nil), l.resumes...)
	sent := map[int64][]int64{}
	for k, v := range l.sentByResume {
		sent[k] = append([]int64(nil), v...)
	}
	return resumes, sent
}

type stageTestEnv struct {
	producer   *Node
	consumer   *Node
	data       []byte
	inbox      *bridge.Inbox
	principal  c.Principal
	request    c.Request
	open       c.StreamOpen
	log        artifactServeLog
	revoked    atomic.Bool
	allowCheck func(context.Context) error
	completed  chan struct{}
}

func newStageTestEnv(t *testing.T, data []byte) *stageTestEnv {
	t.Helper()
	env := &stageTestEnv{data: data, completed: make(chan struct{}, 4)}
	env.producer = newTestNode(t, filepath.Join(t.TempDir(), "producer"), "A/workstation", "A", nil, func(cfg *Config) {
		cfg.MuxHandler = func(sess *Session) {
			ctx := context.Background()
			for {
				st, err := sess.Accept(ctx)
				if err != nil {
					return
				}
				go func(st *Stream) {
					open := st.OpenInfo()
					if open.Kind != c.StreamArtifact || open.Artifact == nil {
						st.Reset("unsupported")
						return
					}
					if env.revoked.Load() {
						st.Reset("revoked")
						return
					}
					resume, err := st.ReceiveResume(ctx)
					if err != nil {
						return
					}
					env.log.recordResume(resume)
					off := resume
					for off < int64(len(env.data)) {
						if env.revoked.Load() {
							st.Reset("revoked")
							return
						}
						end := min(off+int64(open.ChunkSize), int64(len(env.data)))
						if err := st.SendArtifactChunk(ctx, c.ArtifactChunk{
							StreamID: open.StreamID, Offset: off, Data: env.data[off:end], Final: end == int64(len(env.data)),
						}); err != nil {
							return
						}
						env.log.recordSend(resume, off)
						off = end
					}
					_ = st.Close()
					env.completed <- struct{}{}
				}(st)
			}
		}
	})
	env.consumer = newTestNode(t, filepath.Join(t.TempDir(), "consumer"), "B/reviewer", "B", nil, nil)
	pairTestNodes(t, env.consumer, env.producer)
	var err error
	env.inbox, err = bridge.OpenInbox(filepath.Join(t.TempDir(), "inbox"), env.consumer.identity.Node)
	if err != nil {
		t.Fatal(err)
	}
	env.allowCheck = func(context.Context) error { return nil }
	expires := time.Now().UTC().Add(time.Minute)
	sum := sha256.Sum256(data)
	artifact := c.Artifact{Ref: "approved-export", Bytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	env.principal = c.Principal{Subject: "A", Node: env.producer.identity.Node, TaskID: "T-stage", Audience: "member"}
	env.request = c.Request{
		ProtocolVersion: c.Version, MessageID: "M-stage-1", TaskID: env.principal.TaskID,
		StepID: "receive", PlanVersion: 1, AttemptID: "attempt-stage-1", OperationID: "op-stage-1",
		From: env.producer.identity.Node, To: env.consumer.identity.Node,
		Provider: "receiver", Capability: "artifact.import", CapabilityVersion: 1,
		Artifact: &artifact, ExpiresAt: expires,
	}
	env.open = c.StreamOpen{
		StreamID: "file-stream-stage-1", Kind: c.StreamArtifact,
		From: env.producer.identity.Node, To: env.consumer.identity.Node,
		TaskID: env.principal.TaskID, AttemptID: env.request.AttemptID, OperationID: env.request.OperationID,
		GrantRef: "share-stage-1", ViewVersion: 1, ExpiresAt: expires,
		Artifact: &artifact, ChunkSize: c.MaxChunkSize,
	}
	return env
}

func (env *stageTestEnv) openPull(t *testing.T, sess *Session, nextOffset int64) (*Stream, func(context.Context, c.ArtifactCursor) (c.ArtifactChunk, error)) {
	t.Helper()
	st, err := sess.OpenStream(context.Background(), env.open)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	if err := st.SendResume(context.Background(), nextOffset); err != nil {
		t.Fatalf("SendResume(%d): %v", nextOffset, err)
	}
	fetch := func(ctx context.Context, cur c.ArtifactCursor) (c.ArtifactChunk, error) {
		if cur.StreamID != env.open.StreamID {
			return c.ArtifactChunk{}, c.ErrInvalid
		}
		frame, err := st.Recv(ctx)
		if err != nil {
			return c.ArtifactChunk{}, err
		}
		if int64(frame.Offset) != cur.NextOffset {
			return c.ArtifactChunk{}, c.ErrInvalid
		}
		return c.ArtifactChunk{StreamID: cur.StreamID, Offset: int64(frame.Offset), Data: frame.Payload, Final: frame.Final}, nil
	}
	return st, fetch
}

func TestStageStreamResumesMuxTransferAfterDisconnectWithoutRepublishing(t *testing.T) {
	data := bytes.Repeat([]byte("resume-payload-"), (int(c.MaxChunkSize)*6+777)/15+1)[:int(c.MaxChunkSize)*6+777]
	env := newStageTestEnv(t, data)
	ctx := context.Background()
	sess := dialMuxTest(t, env.consumer, env.producer)
	_, baseFetch := env.openPull(t, sess, 0)
	fetches := 0
	interruptingFetch := func(ctx context.Context, cur c.ArtifactCursor) (c.ArtifactChunk, error) {
		if fetches > 0 {
			// The receiver already durably checkpointed the first chunk.
			_ = sess.Close()
			return c.ArtifactChunk{}, c.ErrOffline
		}
		fetches++
		return baseFetch(ctx, cur)
	}
	if grant, err := env.inbox.StageStream(ctx, env.principal, env.request, env.open, env.allowCheck, interruptingFetch); !errors.Is(err, c.ErrOffline) || grant != "" {
		t.Fatalf("interrupted StageStream = grant:%q err:%v, want ErrOffline", grant, err)
	}
	op := c.Operation{To: env.consumer.identity.Node, OperationID: env.request.OperationID}
	if _, err := env.inbox.OpenCommitted(ctx, env.principal, op); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("partial transfer was published: %v", err)
	}
	// A new authenticated mux session reopens the same logical stream from the
	// receiver's first missing byte. The original prefix is never requested again.
	sess2 := dialMuxTest(t, env.consumer, env.producer)
	const firstVerified = int64(c.MaxChunkSize)
	_, resumedFetch := env.openPull(t, sess2, firstVerified)
	grant, err := env.inbox.StageStream(ctx, env.principal, env.request, env.open, env.allowCheck, resumedFetch)
	if err != nil || grant == "" {
		t.Fatalf("resumed StageStream = grant:%q err:%v", grant, err)
	}
	env.request.GrantRef = grant
	receipt, err := env.inbox.Accept(ctx, env.principal, env.request)
	if err != nil || receipt.Status != c.Committed || receipt.Operation != op || receipt.TaskID != env.principal.TaskID {
		t.Fatalf("Accept after resumed transfer = %+v err=%v", receipt, err)
	}
	again, err := env.inbox.Accept(ctx, env.principal, env.request)
	if err != nil || again.Status != c.Committed || again.Operation != op {
		t.Fatalf("idempotent Accept = %+v err=%v", again, err)
	}
	lookup, err := env.inbox.Lookup(ctx, env.principal, op)
	if err != nil || lookup.Status != c.Committed || lookup.Operation != op {
		t.Fatalf("Lookup = %+v err=%v", lookup, err)
	}
	f, err := env.inbox.OpenCommitted(ctx, env.principal, op)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("published bytes differ: n=%d want=%d err=%v", len(got), len(data), err)
	}
	select {
	case <-env.completed:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not complete resumed stream")
	}
	resumes, sent := env.log.snapshot()
	if len(resumes) != 2 || resumes[0] != 0 || resumes[1] != firstVerified {
		t.Fatalf("producer resumed at %v, want [0 %d] (no prefix retransmit)", resumes, firstVerified)
	}
	if len(sent[0]) == 0 || sent[0][0] != 0 || sent[0][1] != firstVerified {
		t.Fatalf("first connection chunks = %v", sent[0])
	}
	if len(sent[firstVerified]) == 0 || sent[firstVerified][0] != firstVerified {
		t.Fatalf("resumed connection chunks = %v, want first offset %d", sent[firstVerified], firstVerified)
	}
	for _, off := range sent[firstVerified] {
		if off < firstVerified {
			t.Fatalf("resumed connection retransmitted prefix offset %d", off)
		}
	}
}

func TestStageStreamRejectsResumeAfterRevocation(t *testing.T) {
	data := bytes.Repeat([]byte("revoked-payload-"), (int(c.MaxChunkSize)*2+333)/15+1)[:int(c.MaxChunkSize)*2+333]
	env := newStageTestEnv(t, data)
	ctx := context.Background()
	sess := dialMuxTest(t, env.consumer, env.producer)
	_, baseFetch := env.openPull(t, sess, 0)
	fetches := 0
	interruptingFetch := func(ctx context.Context, cur c.ArtifactCursor) (c.ArtifactChunk, error) {
		if fetches > 0 {
			_ = sess.Close()
			return c.ArtifactChunk{}, c.ErrOffline
		}
		fetches++
		return baseFetch(ctx, cur)
	}
	if _, err := env.inbox.StageStream(ctx, env.principal, env.request, env.open, env.allowCheck, interruptingFetch); !errors.Is(err, c.ErrOffline) {
		t.Fatalf("interrupted StageStream error = %v, want ErrOffline", err)
	}
	// The source revokes the share while disconnected. A reconnected consumer
	// opens the same stream at nextOffset; the producer must refuse before
	// sending any further chunk. The deliberately permissive check callback
	// proves the transport-side enforcement, not just a host cache check.
	env.revoked.Store(true)
	sess2 := dialMuxTest(t, env.consumer, env.producer)
	st, err := sess2.OpenStream(ctx, env.open)
	if err != nil {
		// A fast producer may reset before the open acknowledgement; that is
		// also a valid denial and no bytes were sent.
		var reset *ResetError
		if !errors.Is(err, c.ErrDenied) && !errors.Is(err, c.ErrOffline) && !(errors.As(err, &reset) && reset.Code == "revoked") {
			t.Fatalf("reconnected OpenStream error = %v", err)
		}
	} else {
		if err := st.SendResume(ctx, int64(c.MaxChunkSize)); err == nil {
			_, err = st.Recv(ctx)
			if err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("revoked resumed stream was readable: %v", err)
			}
		}
	}
	resumes, sent := env.log.snapshot()
	if len(resumes) != 1 || resumes[0] != 0 {
		t.Fatalf("producer recorded unauthorized resumes: %v", resumes)
	}
	if len(sent[int64(c.MaxChunkSize)]) != 0 {
		t.Fatalf("producer sent chunks after revocation: %v", sent[int64(c.MaxChunkSize)])
	}
	op := c.Operation{To: env.consumer.identity.Node, OperationID: env.request.OperationID}
	if _, err := env.inbox.OpenCommitted(ctx, env.principal, op); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("revoked partial transfer published: %v", err)
	}
}
