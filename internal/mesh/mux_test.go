package mesh

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func muxArtifactOpen(streamID, from, to, task, op string, data []byte, expires time.Time) c.StreamOpen {
	sum := sha256.Sum256(data)
	return c.StreamOpen{
		StreamID: streamID, Kind: c.StreamArtifact, From: from, To: to,
		TaskID: task, AttemptID: "attempt-1", OperationID: op, GrantRef: "grant-1",
		ExpiresAt: expires, ViewVersion: 1,
		Artifact:  &c.Artifact{Ref: "artifact-ref", Bytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:])},
		ChunkSize: c.MaxChunkSize,
	}
}

func muxControlOpen(streamID, from, to, task string, expires time.Time) c.StreamOpen {
	return c.StreamOpen{
		StreamID: streamID, Kind: c.StreamControl, From: from, To: to,
		TaskID: task, GrantRef: "grant-1", ExpiresAt: expires, ViewVersion: 1,
	}
}

func dialMuxTest(t *testing.T, local, remote *Node) *Session {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sess, err := local.DialMux(ctx, remote.identity.Node)
	if err != nil {
		t.Fatalf("DialMux: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func TestMuxArtifactTransferOrderingAndFlowControl(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), (c.MaxChunkSize*4+12345)/16+1)[:c.MaxChunkSize*4+12345]
	done := make(chan error, 1)
	worker := newTestNode(t, filepath.Join(t.TempDir(), "worker"), "A/workstation", "A", nil, func(cfg *Config) {
		cfg.MuxHandler = func(sess *Session) {
			ctx := context.Background()
			for {
				st, err := sess.Accept(ctx)
				if err != nil {
					return
				}
				go func(st *Stream) {
					defer st.Close()
					off, err := st.ReceiveResume(ctx)
					if err != nil {
						done <- err
						return
					}
					for off < int64(len(payload)) {
						end := min(int64(len(payload)), off+int64(c.MaxChunkSize))
						err := st.SendArtifactChunk(ctx, c.ArtifactChunk{
							StreamID: st.OpenInfo().StreamID, Offset: off, Data: payload[off:end], Final: end == int64(len(payload)),
						})
						if err != nil {
							done <- err
							return
						}
						off = end
					}
					done <- nil
				}(st)
			}
		}
	})
	coordinator := newTestNode(t, filepath.Join(t.TempDir(), "coordinator"), "A/laptop", "A", nil, nil)
	pairTestNodes(t, coordinator, worker)
	sess := dialMuxTest(t, coordinator, worker)
	expires := time.Now().Add(time.Minute).UTC()
	open := muxArtifactOpen("artifact-flow", worker.identity.Node, coordinator.identity.Node, "T-flow", "op-flow", payload, expires)
	st, err := sess.OpenStream(context.Background(), open)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	if err := st.SendArtifactChunk(context.Background(), c.ArtifactChunk{StreamID: open.StreamID, Offset: 0}); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("consumer SendArtifactChunk error = %v, want ErrDenied", err)
	}
	if err := st.SendResume(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SendResume(context.Background(), 0); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("duplicate resume error = %v, want ErrConflict", err)
	}
	var got []byte
	var frames int
	for {
		frame, err := st.Recv(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("Recv at frame %d: %v", frames, err)
		}
		if frame.Offset != uint64(len(got)) {
			t.Fatalf("frame offset = %d, want %d", frame.Offset, len(got))
		}
		got = append(got, frame.Payload...)
		frames++
	}
	if !bytes.Equal(got, payload) || frames != 5 {
		t.Fatalf("received %d bytes in %d frames, payload match=%v", len(got), frames, bytes.Equal(got, payload))
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("producer: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish")
	}
}

func TestMuxControlRemainsResponsiveWhileArtifactWindowIsFull(t *testing.T) {
	payload := bytes.Repeat([]byte("z"), c.MaxChunkSize*8)
	expires := time.Now().Add(time.Minute).UTC()
	fourSent := make(chan struct{})
	received := make(chan string, 1)
	var worker, coordinator *Node
	worker = newTestNode(t, filepath.Join(t.TempDir(), "worker"), "A/worker", "A", nil, func(cfg *Config) {
		cfg.MuxHandler = func(sess *Session) {
			ctx := context.Background()
			go func() {
				<-fourSent
				cs, err := sess.OpenStream(ctx, muxControlOpen("control-priority", worker.identity.Node, coordinator.identity.Node, "T-prio", expires))
				if err != nil {
					received <- "OPEN-ERROR: " + err.Error()
					return
				}
				if err := cs.Send(ctx, []byte("GUIDANCE-CONTROL")); err != nil {
					received <- "SEND-ERROR: " + err.Error()
				}
			}()
			for {
				st, err := sess.Accept(ctx)
				if err != nil {
					return
				}
				go func(st *Stream) {
					switch st.OpenInfo().Kind {
					case c.StreamArtifact:
						off, err := st.ReceiveResume(ctx)
						if err != nil {
							return
						}
						for frameIndex := 0; off < int64(len(payload)); frameIndex++ {
							if frameIndex == 4 {
								// Four unacknowledged chunks fill the artifact window;
								// the fifth Send below must block on credit.
								close(fourSent)
							}
							end := off + int64(c.MaxChunkSize)
							if err := st.SendArtifactChunk(ctx, c.ArtifactChunk{
								StreamID: st.OpenInfo().StreamID, Offset: off, Data: payload[off:end], Final: end == int64(len(payload)),
							}); err != nil {
								return
							}
							off = end
						}
					}
				}(st)
			}
		}
	})
	coordinator = newTestNode(t, filepath.Join(t.TempDir(), "coordinator"), "A/coordinator", "A", nil, nil)
	pairTestNodes(t, coordinator, worker)
	sess := dialMuxTest(t, coordinator, worker)
	// A client Session can also receive streams opened by the server side.
	go func() {
		ctx := context.Background()
		for {
			st, err := sess.Accept(ctx)
			if err != nil {
				return
			}
			go func(st *Stream) {
				if st.OpenInfo().Kind == c.StreamControl {
					if frame, err := st.Recv(ctx); err == nil {
						received <- string(frame.Payload)
					}
				}
			}(st)
		}
	}()
	open := muxArtifactOpen("artifact-saturated", worker.identity.Node, coordinator.identity.Node, "T-prio", "op-prio", payload, expires)
	artifact, err := sess.OpenStream(context.Background(), open)
	if err != nil {
		t.Fatal(err)
	}
	if err := artifact.SendResume(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	// The worker handler opens a control stream over the SAME authenticated
	// connection while its fifth artifact send waits for receiver credit.
	deadline := time.Now().Add(time.Second)
	for len(artifact.recv) < artifact.window && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(artifact.recv) != artifact.window {
		t.Fatalf("artifact receive window did not fill: %d/%d", len(artifact.recv), artifact.window)
	}
	select {
	case got := <-received:
		if got != "GUIDANCE-CONTROL" {
			t.Fatalf("control payload = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("control guidance was blocked by artifact backpressure")
	}
	// Reset the stalled artifact stream and prove the worker's blocked send exits.
	artifact.Reset("cancel-transfer")
	waitDone := make(chan struct{})
	go func() {
		_, _ = artifact.Recv(context.Background())
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(time.Second):
		t.Fatal("reset did not unblock consumer")
	}
}

func TestMuxEventStreamUsesExistingEventCursor(t *testing.T) {
	now := time.Now().UTC()
	expires := now.Add(time.Minute)
	events := []c.Event{
		{TaskID: "T-ev", Seq: 5, StepID: "share", AttemptID: "a1", Kind: "mark", State: "running"},
		{TaskID: "T-ev", Seq: 6, StepID: "share", AttemptID: "a1", Kind: "note", State: "done"},
	}
	producer := newTestNode(t, filepath.Join(t.TempDir(), "producer"), "A/workstation", "A", nil, func(cfg *Config) {
		cfg.MuxHandler = func(sess *Session) {
			ctx := context.Background()
			for {
				st, err := sess.Accept(ctx)
				if err != nil {
					return
				}
				go func(st *Stream) {
					if st.OpenInfo().Kind != c.StreamEvents {
						st.Reset("unexpected-kind")
						return
					}
					for _, ev := range events {
						data, _ := json.Marshal(ev)
						if err := st.Send(ctx, data); err != nil {
							return
						}
					}
					_ = st.Close()
				}(st)
			}
		}
	})
	consumer := newTestNode(t, filepath.Join(t.TempDir(), "consumer"), "A/laptop", "A", nil, nil)
	pairTestNodes(t, consumer, producer)
	sess := dialMuxTest(t, consumer, producer)
	open := c.StreamOpen{
		StreamID: "events-1", Kind: c.StreamEvents, From: producer.identity.Node, To: consumer.identity.Node,
		TaskID: "T-ev", GrantRef: "grant-ev", ExpiresAt: expires, ViewVersion: 1, AfterSeq: 4,
	}
	st, err := sess.OpenStream(context.Background(), open)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.OpenStream(context.Background(), open); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("duplicate stream id error = %v, want ErrConflict", err)
	}
	cursor := c.EventCursor{TaskID: "T-ev", GrantRef: "grant-ev", ViewVersion: 1, AfterSeq: 4}
	var applied []uint64
	for {
		frame, err := st.Recv(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var ev c.Event
		if err := json.Unmarshal(frame.Payload, &ev); err != nil {
			t.Fatal(err)
		}
		if err := cursor.Apply(ev, func(got c.Event) error { applied = append(applied, got.Seq); return nil }); err != nil {
			t.Fatalf("cursor apply: %v", err)
		}
	}
	if cursor.AfterSeq != 6 || len(applied) != 2 || applied[0] != 5 || applied[1] != 6 {
		t.Fatalf("cursor=%+v applied=%v", cursor, applied)
	}
}

func TestMuxWireRejectsMalformedFrames(t *testing.T) {
	frame := muxFrame{Type: frameData, Flags: flagFinal, StreamID: "stream-1", Seq: 7, Offset: 192, Payload: []byte("hello")}
	encoded, err := encodeMuxFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readMuxFrame(bytes.NewReader(encoded))
	if err != nil || got.Type != frame.Type || got.Flags != frame.Flags || got.StreamID != frame.StreamID ||
		got.Seq != frame.Seq || got.Offset != frame.Offset || string(got.Payload) != "hello" {
		t.Fatalf("roundtrip = %+v err=%v", got, err)
	}
	for name, mutate := range map[string]func([]byte){
		"version":  func(b []byte) { b[0] = 2 },
		"type":     func(b []byte) { b[1] = 99 },
		"zero id":  func(b []byte) { b[4], b[5] = 0, 0 },
		"huge id":  func(b []byte) { b[4], b[5] = 0, 129 },
		"huge len": func(b []byte) { b[22], b[23], b[24], b[25] = 0, 4, 0, 1 },
	} {
		t.Run(name, func(t *testing.T) {
			bad := append([]byte(nil), encoded...)
			mutate(bad)
			if _, err := readMuxFrame(bytes.NewReader(bad)); !errors.Is(err, ErrProtocol) {
				t.Fatalf("malformed %s error = %v, want ErrProtocol", name, err)
			}
		})
	}
	if _, err := encodeMuxFrame(muxFrame{Type: frameData, StreamID: "", Payload: []byte("x")}); !errors.Is(err, ErrProtocol) {
		t.Fatal("empty stream id encoded")
	}
	if _, err := encodeMuxFrame(muxFrame{Type: frameData, StreamID: "s", Payload: make([]byte, maxMuxPayload+1)}); !errors.Is(err, ErrProtocol) {
		t.Fatal("oversized payload encoded")
	}
}

func TestMuxRejectsInvalidLocalOpenAndStreamDirection(t *testing.T) {
	payload := []byte("abc")
	worker := newTestNode(t, filepath.Join(t.TempDir(), "worker"), "A/workstation", "A", nil, func(cfg *Config) {
		cfg.MuxHandler = func(sess *Session) {
			ctx := context.Background()
			for {
				st, err := sess.Accept(ctx)
				if err != nil {
					return
				}
				go func(st *Stream) {
					if st.OpenInfo().Kind == c.StreamArtifact {
						_, _ = st.ReceiveResume(ctx)
					}
				}(st)
			}
		}
	})
	coordinator := newTestNode(t, filepath.Join(t.TempDir(), "coordinator"), "A/laptop", "A", nil, nil)
	pairTestNodes(t, coordinator, worker)
	sess := dialMuxTest(t, coordinator, worker)
	expires := time.Now().Add(time.Minute).UTC()
	bad := muxArtifactOpen("bad-endpoints", "C/stranger", coordinator.identity.Node, "T", "op", payload, expires)
	if _, err := sess.OpenStream(context.Background(), bad); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("wrong remote endpoint error = %v, want ErrDenied", err)
	}
	open := muxArtifactOpen("artifact-dir", worker.identity.Node, coordinator.identity.Node, "T", "op", payload, expires)
	st, err := sess.OpenStream(context.Background(), open)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Send(context.Background(), []byte("not-allowed")); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("consumer Send error = %v, want ErrDenied", err)
	}
	if err := st.SendResume(context.Background(), int64(len(payload)+1)); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("resume out of range error = %v, want ErrInvalid", err)
	}
	st.Reset("done")
	if _, err := st.Recv(context.Background()); err == nil {
		t.Fatal("reset stream still returned data")
	}
}

func TestMuxWithoutHandlerIsDisabled(t *testing.T) {
	producer := newTestNode(t, filepath.Join(t.TempDir(), "producer"), "A/workstation", "A", nil, nil)
	consumer := newTestNode(t, filepath.Join(t.TempDir(), "consumer"), "A/laptop", "A", nil, nil)
	pairTestNodes(t, consumer, producer)
	sess := dialMuxTest(t, consumer, producer)
	expires := time.Now().Add(time.Minute).UTC()
	open := c.StreamOpen{
		StreamID: "disabled-stream", Kind: c.StreamControl, From: producer.identity.Node, To: consumer.identity.Node,
		TaskID: "T-disabled", GrantRef: "grant-1", ExpiresAt: expires, ViewVersion: 1,
	}
	if _, err := sess.OpenStream(context.Background(), open); !errors.Is(err, c.ErrDisabled) {
		t.Fatalf("OpenStream without peer handler error = %v, want ErrDisabled", err)
	}
}
