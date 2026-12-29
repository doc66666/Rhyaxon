package mesh

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

var (
	errSessionClosed = errors.New("mesh mux session closed")
	errStreamClosed  = errors.New("mesh stream closed")
)

// ResetError reports an explicit stream reset. A reset is terminal for that
// logical stream; any queued data beyond what was already consumed is dropped.
type ResetError struct{ Code string }

func (e *ResetError) Error() string { return "mesh stream reset: " + e.Code }

// Session is one persistent authenticated TLS connection carrying multiple
// logical streams. It is obtained from Node.DialMux or Node.Config.MuxHandler.
// It is independent from the one-shot v1 RPC path; existing Transport/Executor
// are unchanged.
type Session struct {
	node      *Node
	conn      meshStream
	peer      TrustedPeer
	localNode string
	server    bool
	readOnly  bool
	ctx       context.Context
	cancel    context.CancelFunc

	mu        sync.Mutex
	streams   map[string]*Stream
	incoming  chan *Stream
	queues    [priorityCount][]queuedFrame
	closed    bool
	closeErr  error
	done      chan struct{}
	wake      chan struct{}
	wg        sync.WaitGroup
	activeOps int
	startedAt time.Time
}

type queuedFrame struct {
	frame muxFrame
	kind  c.StreamKind
}

func newSession(node *Node, conn meshStream, peer TrustedPeer, server bool) *Session {
	ctx, cancel := context.WithCancel(context.Background())
	return &Session{
		node: node, conn: conn, peer: peer, localNode: node.identity.Node,
		server: server, ctx: ctx, cancel: cancel,
		streams: map[string]*Stream{}, incoming: make(chan *Stream, maxStreamsPerSess),
		done: make(chan struct{}), wake: make(chan struct{}, 1),
		startedAt: node.now().UTC(),
	}
}

func (s *Session) start() {
	s.wg.Add(2)
	go s.readLoop()
	go s.writeLoop()
}

// PeerNode returns the pinned remote node of this session.
func (s *Session) PeerNode() string { return s.peer.Node }

// Done closes when the session terminates. Its error is available via Err.
func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeErr
}

func (s *Session) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Session) enqueue(priority int, kind c.StreamKind, f muxFrame) error {
	return s.enqueueContext(context.Background(), priority, kind, f)
}

// Check cancellation under the queue lock. Once queued, a frame belongs to
// the session and may already be on the wire when the caller cancels.
func (s *Session) enqueueContext(ctx context.Context, priority int, kind c.StreamKind, f muxFrame) error {
	if priority < 0 || priority >= priorityCount {
		return fmt.Errorf("%w: invalid priority", ErrProtocol)
	}
	s.mu.Lock()
	if s.closed {
		err := s.closeErr
		if err == nil {
			err = errSessionClosed
		}
		s.mu.Unlock()
		return err
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.queues[priority] = append(s.queues[priority], queuedFrame{frame: f, kind: kind})
	s.mu.Unlock()
	s.signal()
	return nil
}

func (s *Session) popFrame() (queuedFrame, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p := 0; p < priorityCount; p++ {
		if len(s.queues[p]) == 0 {
			continue
		}
		q := s.queues[p]
		out := q[0]
		if len(q) == 1 {
			s.queues[p] = nil
		} else {
			s.queues[p] = q[1:]
		}
		return out, true
	}
	return queuedFrame{}, false
}

func (s *Session) dropQueued(streamID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p := range s.queues {
		q := s.queues[p]
		out := q[:0]
		for _, item := range q {
			if item.frame.StreamID != streamID {
				out = append(out, item)
			}
		}
		s.queues[p] = out
	}
}

func (s *Session) removeStream(id string, st *Stream) {
	s.mu.Lock()
	if s.streams[id] == st {
		delete(s.streams, id)
	}
	s.mu.Unlock()
}

func (s *Session) stream(id string) *Stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streams[id]
}

func (s *Session) fail(err error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if err == nil {
		err = errSessionClosed
	}
	s.closeErr = err
	for p := range s.queues {
		s.queues[p] = nil
	}
	list := make([]*Stream, 0, len(s.streams))
	for _, st := range s.streams {
		list = append(list, st)
	}
	close(s.done)
	s.mu.Unlock()
	for _, st := range list {
		st.fail(err)
	}
	s.signal()
}

// Close closes the underlying TLS connection, wakes all streams and waits for
// the session's reader and writer goroutines to stop. It is idempotent.
func (s *Session) Close() error {
	s.cancel()
	if s.conn != nil {
		_ = s.conn.Close()
	}
	s.fail(errSessionClosed)
	s.wg.Wait()
	return nil
}

func (s *Session) readLoop() {
	defer s.wg.Done()
	for {
		f, err := readMuxFrame(s.conn)
		if err != nil {
			s.fail(fmt.Errorf("%w: mux read: %v", c.ErrOffline, err))
			return
		}
		if err := s.handleFrame(f); err != nil {
			s.fail(err)
			return
		}
	}
}

func (s *Session) writeLoop() {
	defer s.wg.Done()
	for {
		item, ok := s.popFrame()
		if !ok {
			select {
			case <-s.wake:
				continue
			case <-s.done:
				return
			}
		}
		_ = s.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		if err := writeMuxFrame(s.conn, item.frame); err != nil {
			s.fail(fmt.Errorf("%w: mux write: %v", c.ErrOffline, err))
			return
		}
	}
}

func (s *Session) sendOpenReject(id, code string) {
	_ = s.enqueue(priorityControl, c.StreamControl, muxFrame{Type: frameOpenReject, StreamID: id, Payload: []byte(code)})
}

func (s *Session) handleFrame(f muxFrame) error {
	switch f.Type {
	case frameOpen:
		var open c.StreamOpen
		if err := decodeStrict(f.Payload, &open); err != nil {
			s.sendOpenReject(f.StreamID, errorCode(c.ErrInvalid))
			return nil
		}
		if !s.fileAllowed(open, true) {
			s.sendOpenReject(f.StreamID, errorCode(c.ErrDenied))
			return nil
		}
		if open.StreamID != f.StreamID {
			s.sendOpenReject(f.StreamID, errorCode(c.ErrInvalid))
			return nil
		}
		if err := open.Validate(s.node.now()); err != nil {
			s.sendOpenReject(f.StreamID, errorCode(err))
			return nil
		}
		remote := s.peer.Node
		if !((open.From == remote && open.To == s.localNode) || (open.From == s.localNode && open.To == remote)) {
			s.sendOpenReject(f.StreamID, errorCode(c.ErrDenied))
			return nil
		}
		if s.server && s.node.cfg.MuxHandler == nil {
			s.sendOpenReject(f.StreamID, errorCode(c.ErrDisabled))
			return nil
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return s.closeErr
		}
		if _, exists := s.streams[open.StreamID]; exists || len(s.streams) >= maxStreamsPerSess {
			s.mu.Unlock()
			s.sendOpenReject(f.StreamID, errorCode(c.ErrConflict))
			return nil
		}
		st := newStream(s, open)
		s.streams[open.StreamID] = st
		s.mu.Unlock()
		select {
		case s.incoming <- st:
		default:
			s.removeStream(open.StreamID, st)
			st.fail(c.ErrConflict)
			s.sendOpenReject(f.StreamID, errorCode(c.ErrConflict))
		}
		return nil
	case frameOpenAck, frameOpenReject:
		st := s.stream(f.StreamID)
		if st == nil {
			return nil
		}
		if f.Type == frameOpenAck {
			st.signalOpen(nil)
		} else {
			code := string(f.Payload)
			if code == "" {
				code = "denied"
			}
			st.signalOpen(errorFromCode(code))
			s.removeStream(f.StreamID, st)
			st.fail(errorFromCode(code))
		}
		return nil
	case frameResume:
		st := s.stream(f.StreamID)
		if st == nil {
			return nil
		}
		if err := st.onResume(int64(f.Offset)); err != nil {
			st.resetWithCode(errorCode(err))
		}
		return nil
	case frameData:
		st := s.stream(f.StreamID)
		if st == nil {
			return nil
		}
		if err := st.onFrame(f); err != nil {
			st.resetWithCode(errorCode(err))
		}
		return nil
	case frameAck:
		st := s.stream(f.StreamID)
		if st == nil {
			return nil
		}
		st.onAck(f.Seq)
		return nil
	case frameEnd:
		st := s.stream(f.StreamID)
		if st == nil {
			return nil
		}
		st.onRemoteEnd()
		return nil
	case frameReset:
		st := s.stream(f.StreamID)
		if st == nil {
			return nil
		}
		code := string(f.Payload)
		if code == "" {
			code = "reset"
		}
		s.removeStream(f.StreamID, st)
		s.dropQueued(f.StreamID)
		st.fail(&ResetError{Code: code})
		return nil
	default:
		return fmt.Errorf("%w: unexpected mux frame", ErrProtocol)
	}
}

// OpenStream opens one logical stream in this session. Either side may open a
// stream: From is always the producer, To the consumer. The call waits for the
// remote MuxHandler to Accept (or reject) the StreamOpen. Existing logical
// stream IDs cannot be reused within the same session.
func (s *Session) OpenStream(ctx context.Context, open c.StreamOpen) (*Stream, error) {
	if !s.fileAllowed(open, false) {
		return nil, c.ErrDenied
	}
	if err := open.Validate(s.node.now()); err != nil {
		return nil, err
	}
	remote := s.peer.Node
	if !((open.From == s.localNode && open.To == remote) || (open.From == remote && open.To == s.localNode)) {
		return nil, fmt.Errorf("%w: stream endpoints do not match authenticated peers", c.ErrDenied)
	}
	s.mu.Lock()
	if s.closed {
		err := s.closeErr
		s.mu.Unlock()
		return nil, err
	}
	if _, exists := s.streams[open.StreamID]; exists || len(s.streams) >= maxStreamsPerSess {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: stream already exists or limit reached", c.ErrConflict)
	}
	st := newStream(s, open)
	s.streams[open.StreamID] = st
	s.mu.Unlock()
	payload, err := json.Marshal(open)
	if err != nil {
		s.removeStream(open.StreamID, st)
		st.fail(c.ErrInvalid)
		return nil, err
	}
	watch := watchPath(s.conn)
	if err := s.enqueue(priorityControl, open.Kind, muxFrame{Type: frameOpen, StreamID: open.StreamID, Payload: payload}); err != nil {
		s.removeStream(open.StreamID, st)
		st.fail(err)
		return nil, err
	}
	// Keep the ordinary RPC watcher unchanged: a slow worker can be
	// acknowledged without returning data. Here we are still waiting for
	// stream admission. Re-sample after the early ACKs on slower opens.
	var sample <-chan time.Time
	var tail pathWatch
	var sent uint64
	if watch.link != nil {
		stats := watch.link.path.conn.ConnectionStats()
		delay := max(100*time.Millisecond, 2*stats.SmoothedRTT+4*stats.MeanDeviation)
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > delay+300*time.Millisecond {
			ticker := time.NewTicker(delay)
			defer ticker.Stop()
			sample = ticker.C
		}
	}
	for {
		select {
		case <-sample:
			// A late ACK may cross the first sample. Start a new
			// silence window only on fresh receive progress, keeping
			// the original send baseline throughout a silent interval.
			stats := watch.link.path.conn.ConnectionStats()
			if tail.link == nil || tail.received != stats.PacketsReceived {
				tail = pathWatch{watch.link, time.Now(), stats.PacketsReceived}
				sent = stats.PacketsSent
			}
			continue
		case err := <-st.openResult:
			if err != nil {
				s.removeStream(open.StreamID, st)
				st.fail(err)
				return nil, err
			}
			return st, nil
		case <-ctx.Done():
			s.removeStream(open.StreamID, st)
			st.fail(ctx.Err())
			_ = s.enqueue(priorityControl, open.Kind, muxFrame{Type: frameReset, StreamID: open.StreamID, Payload: []byte("open-cancelled")})
			// A single early ACK is insufficient when the transport kept
			// retransmitting and the second window was completely silent.
			if !watch.retireSilent(ctx.Err(), 0) && tail.link != nil {
				if tail.link.path.conn.ConnectionStats().PacketsSent > sent {
					tail.retireSilent(ctx.Err(), 0)
				}
			}
			return nil, ctx.Err()
		case <-s.done:
			return nil, s.Err()
		}
	}
}

// Accept returns the next remotely opened stream and acknowledges it. The
// handler must check grant/scope authorization before trusting/consuming data.
func (s *Session) Accept(ctx context.Context) (*Stream, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.done:
			return nil, s.Err()
		case st := <-s.incoming:
			if st == nil {
				continue
			}
			select {
			case <-st.done:
				// The opener cancelled/timed out before this handler accepted
				// the pending stream. Skip only that dead stream; unrelated
				// streams and the session itself must remain usable.
				continue
			default:
			}
			if err := s.enqueue(priorityControl, st.open.Kind, muxFrame{Type: frameOpenAck, StreamID: st.open.StreamID}); err != nil {
				st.fail(err)
				return nil, err
			}
			return st, nil
		}
	}
}

// DataFrame is one ordered data message received from a stream producer.
type DataFrame struct {
	Seq     uint64
	Offset  uint64
	Payload []byte
	Final   bool
}

// Stream is one logical stream over a Session. Data frames flow only from
// Open.From (producer) to Open.To (consumer). The consumer uses SendResume /
// Recv and automatically returns flow-control ACKs when it consumes frames.
type Stream struct {
	session *Session
	open    c.StreamOpen
	kind    c.StreamKind
	window  int

	credit      chan struct{}
	artifactMu  sync.Mutex
	sendMu      sync.Mutex
	nextSeq     uint64
	outstanding map[uint64]struct{}
	sendOffset  int64
	resumeSet   bool
	resumeValue int64
	resumeReady chan struct{}
	resumeSent  bool
	localClosed bool

	recvMu         sync.Mutex
	expectedSeq    uint64
	expectedOffset int64
	recv           chan muxFrame
	endOnce        sync.Once
	endCh          chan struct{}

	openResult chan error
	openOnce   sync.Once
	done       chan struct{}
	failOnce   sync.Once
	failMu     sync.RWMutex
	failErr    error
}

func newStream(session *Session, open c.StreamOpen) *Stream {
	w := streamWindow(open.Kind)
	st := &Stream{
		session: session, open: open, kind: open.Kind, window: w,
		credit: make(chan struct{}, w), outstanding: map[uint64]struct{}{},
		resumeReady: make(chan struct{}),
		expectedSeq: 1, recv: make(chan muxFrame, w),
		endCh: make(chan struct{}), openResult: make(chan error, 1),
		done: make(chan struct{}),
	}
	for range w {
		st.credit <- struct{}{}
	}
	return st
}

// OpenInfo returns the agreed StreamOpen metadata.
func (st *Stream) OpenInfo() c.StreamOpen { return st.open }

// Done closes when this stream terminates or resets.
func (st *Stream) Done() <-chan struct{} { return st.done }

func (st *Stream) Err() error {
	st.failMu.RLock()
	defer st.failMu.RUnlock()
	if st.failErr != nil {
		return st.failErr
	}
	select {
	case <-st.done:
		return errStreamClosed
	default:
		return nil
	}
}

func (st *Stream) signalOpen(err error) {
	st.openOnce.Do(func() {
		st.openResult <- err
	})
}

func (st *Stream) fail(err error) {
	st.failOnce.Do(func() {
		if err == nil {
			err = errStreamClosed
		}
		// Stop further producer sends as soon as a stream fails/resets, even if
		// a flow-control credit is still available in the channel.
		st.sendMu.Lock()
		st.localClosed = true
		st.sendMu.Unlock()
		st.failMu.Lock()
		st.failErr = err
		st.failMu.Unlock()
		close(st.done)
		st.signalOpen(err)
	})
}

func (st *Stream) resetWithCode(code string) {
	st.sendMu.Lock()
	already := st.localClosed
	st.localClosed = true
	st.sendMu.Unlock()
	st.session.dropQueued(st.open.StreamID)
	st.session.removeStream(st.open.StreamID, st)
	st.fail(&ResetError{Code: code})
	if !already {
		_ = st.session.enqueue(priorityControl, st.kind, muxFrame{Type: frameReset, StreamID: st.open.StreamID, Payload: []byte(code)})
	}
}

// Reset terminates this stream and asks the peer to stop work. Queued frames
// for the stream are discarded before the reset frame is scheduled, so cancel
// and revocation do not wait behind a file backlog.
func (st *Stream) Reset(code string) {
	if code == "" {
		code = "reset"
	}
	st.resetWithCode(code)
}

// Close finishes a producer stream cleanly: already queued data frames are
// ordered before End at the stream's priority. A consumer Close only releases
// local resources. Close is idempotent.
func (st *Stream) Close() error {
	st.sendMu.Lock()
	if st.localClosed {
		st.sendMu.Unlock()
		return nil
	}
	st.localClosed = true
	st.sendMu.Unlock()
	if st.open.From == st.session.localNode {
		_ = st.session.enqueue(streamPriority(st.kind), st.kind, muxFrame{Type: frameEnd, StreamID: st.open.StreamID})
	} else {
		_ = st.session.enqueue(priorityControl, st.kind, muxFrame{Type: frameReset, StreamID: st.open.StreamID, Payload: []byte("closed")})
	}
	st.session.removeStream(st.open.StreamID, st)
	st.fail(errStreamClosed)
	return nil
}

func (st *Stream) onResume(offset int64) error {
	if st.kind != c.StreamArtifact || st.open.From != st.session.localNode ||
		st.open.To != st.session.peer.Node || st.open.Artifact == nil || !validArtifactOffset(offset, st.open.Artifact.Bytes) {
		return fmt.Errorf("%w: unexpected resume for stream", c.ErrDenied)
	}
	st.sendMu.Lock()
	if st.resumeSet {
		st.sendMu.Unlock()
		return fmt.Errorf("%w: duplicate resume offset", c.ErrConflict)
	}
	st.resumeSet = true
	st.resumeValue = offset
	st.sendOffset = offset
	st.sendMu.Unlock()
	close(st.resumeReady)
	return nil
}

// ReceiveResume is called by the artifact producer after accepting a stream.
// It returns the consumer's first missing byte offset.
func (st *Stream) ReceiveResume(ctx context.Context) (int64, error) {
	if st.kind != c.StreamArtifact || st.open.From != st.session.localNode {
		return 0, fmt.Errorf("%w: receive resume is only for artifact producers", c.ErrInvalid)
	}
	select {
	case <-st.resumeReady:
		st.sendMu.Lock()
		st.resumeSet = true
		st.sendOffset = st.resumeValue
		offset := st.resumeValue
		st.sendMu.Unlock()
		return offset, nil
	case <-st.done:
		return 0, st.Err()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func (st *Stream) acquireCredit(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-st.credit:
		return nil
	case <-st.done:
		return st.Err()
	case <-st.session.done:
		return st.session.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Called with sendMu held. Close can precede publication of the terminal error.
func (st *Stream) sendErrorLocked() error {
	if !st.localClosed {
		return nil
	}
	if err := st.Err(); err != nil {
		return err
	}
	return errStreamClosed
}

func (st *Stream) sendLocked(ctx context.Context, f muxFrame) error {
	if err := st.acquireCredit(ctx); err != nil {
		return err
	}
	st.sendMu.Lock()
	defer st.sendMu.Unlock()
	if err := st.sendErrorLocked(); err != nil {
		st.credit <- struct{}{}
		return err
	}
	f.StreamID = st.open.StreamID
	f.Seq = st.nextSeq + 1
	if err := st.session.enqueueContext(ctx, streamPriority(st.kind), st.kind, f); err != nil {
		st.credit <- struct{}{}
		return err
	}
	// onAck takes sendMu, so it cannot observe a partially committed send.
	st.nextSeq = f.Seq
	st.outstanding[f.Seq] = struct{}{}
	return nil
}

// Send writes one data frame for a control, task_events or media stream. The
// producer is Open.From; a consumer cannot send data frames. Artifact streams
// must use SendResume/SendArtifactChunk instead.
func (st *Stream) Send(ctx context.Context, payload []byte) error {
	if st.open.From != st.session.localNode {
		return fmt.Errorf("%w: only the stream producer may send data", c.ErrDenied)
	}
	if st.kind == c.StreamArtifact {
		return fmt.Errorf("%w: artifact stream requires SendArtifactChunk", c.ErrInvalid)
	}
	if len(payload) == 0 || len(payload) > maxMuxPayload {
		return fmt.Errorf("%w: invalid stream payload size", c.ErrInvalid)
	}
	return st.sendLocked(ctx, muxFrame{Type: frameData, Payload: bytes.Clone(payload)})
}

// SendResume is called by the artifact consumer once per stream before it
// reads. nextOffset is the first missing byte; it becomes the absolute offset
// of the first chunk and survives reconnect when a new stream with the same
// logical StreamOpen is opened.
func (st *Stream) SendResume(ctx context.Context, nextOffset int64) error {
	if st.kind != c.StreamArtifact || st.open.To != st.session.localNode || st.open.Artifact == nil ||
		!validArtifactOffset(nextOffset, st.open.Artifact.Bytes) {
		return fmt.Errorf("%w: invalid artifact resume offset", c.ErrInvalid)
	}
	st.sendMu.Lock()
	defer st.sendMu.Unlock()
	if err := st.sendErrorLocked(); err != nil {
		return err
	}
	st.recvMu.Lock()
	defer st.recvMu.Unlock()
	if st.resumeSent {
		return fmt.Errorf("%w: resume already sent", c.ErrConflict)
	}
	f := muxFrame{Type: frameResume, StreamID: st.open.StreamID, Offset: uint64(nextOffset)}
	if err := st.session.enqueueContext(ctx, priorityControl, st.kind, f); err != nil {
		return err
	}
	st.resumeSent = true
	st.expectedOffset = nextOffset
	return nil
}

// SendArtifactChunk writes a contiguous artifact chunk. offset must equal the
// current send offset (starting at the resume offset), chunks must be exactly
// ChunkSize unless final, and Final must match the manifest length.
func (st *Stream) SendArtifactChunk(ctx context.Context, chunk c.ArtifactChunk) error {
	if st.kind != c.StreamArtifact || st.open.From != st.session.localNode || st.open.Artifact == nil {
		return fmt.Errorf("%w: not an artifact producer stream", c.ErrDenied)
	}
	st.artifactMu.Lock()
	defer st.artifactMu.Unlock()
	if chunk.StreamID != st.open.StreamID {
		return fmt.Errorf("%w: chunk stream id mismatch", c.ErrConflict)
	}
	st.sendMu.Lock()
	if !st.resumeSet {
		st.sendMu.Unlock()
		return fmt.Errorf("%w: consumer resume has not arrived", c.ErrConflict)
	}
	expected := st.sendOffset
	remaining := st.open.Artifact.Bytes - expected
	st.sendMu.Unlock()
	if chunk.Offset != expected || chunk.Offset < 0 || remaining < 0 {
		return fmt.Errorf("%w: chunk offset is not contiguous", c.ErrConflict)
	}
	size := int64(len(chunk.Data))
	if size > int64(st.open.ChunkSize) {
		return fmt.Errorf("%w: artifact chunk exceeds negotiated size", c.ErrInvalid)
	}
	wantFinal := size == remaining
	if chunk.Final != wantFinal || (!chunk.Final && size != int64(st.open.ChunkSize)) || (wantFinal && size == 0 && remaining != 0) {
		return fmt.Errorf("%w: invalid artifact chunk framing", c.ErrInvalid)
	}
	flags := uint16(0)
	if chunk.Final {
		flags = flagFinal
	}
	if err := st.sendLocked(ctx, muxFrame{Type: frameData, Flags: flags, Offset: uint64(chunk.Offset), Payload: bytes.Clone(chunk.Data)}); err != nil {
		return err
	}
	st.sendMu.Lock()
	st.sendOffset += size
	st.sendMu.Unlock()
	return nil
}

func (st *Stream) onAck(seq uint64) {
	if st.open.From != st.session.localNode {
		return
	}
	st.sendMu.Lock()
	removed := 0
	for pending := range st.outstanding {
		if pending <= seq {
			delete(st.outstanding, pending)
			removed++
		}
	}
	st.sendMu.Unlock()
	for i := 0; i < removed; i++ {
		select {
		case st.credit <- struct{}{}:
		default:
		}
	}
}

func (st *Stream) onFrame(f muxFrame) error {
	st.recvMu.Lock()
	defer st.recvMu.Unlock()
	if st.open.To != st.session.localNode {
		return fmt.Errorf("%w: data delivered to non-consumer", c.ErrDenied)
	}
	if f.Seq == 0 || f.Seq < st.expectedSeq {
		return nil
	}
	if f.Seq != st.expectedSeq {
		return fmt.Errorf("%w: out-of-order stream frame", ErrProtocol)
	}
	if st.kind == c.StreamArtifact {
		if !st.resumeSent {
			return fmt.Errorf("%w: artifact data before resume", ErrProtocol)
		}
		if st.open.Artifact == nil || f.Offset != uint64(st.expectedOffset) {
			return fmt.Errorf("%w: artifact offset gap", ErrProtocol)
		}
		size := int64(len(f.Payload))
		remaining := st.open.Artifact.Bytes - st.expectedOffset
		final := f.Flags&flagFinal != 0
		if size > int64(st.open.ChunkSize) || size > remaining ||
			(final != (size == remaining)) || (!final && size != int64(st.open.ChunkSize)) {
			return fmt.Errorf("%w: invalid artifact frame length", ErrProtocol)
		}
		st.expectedOffset += size
	}
	st.expectedSeq++
	select {
	case st.recv <- f:
	default:
		return fmt.Errorf("%w: receive window exceeded", ErrProtocol)
	}
	return nil
}

func (st *Stream) onRemoteEnd() {
	st.endOnce.Do(func() { close(st.endCh) })
}

func (st *Stream) sendAck(seq uint64) {
	_ = st.session.enqueue(priorityControl, st.kind, muxFrame{Type: frameAck, StreamID: st.open.StreamID, Seq: seq})
}

// Recv returns the next data frame in order and releases one flow-control
// credit. When the producer ends cleanly it returns io.EOF after draining
// already queued frames. Reset returns *ResetError; session failure returns
// the session error.
func (st *Stream) Recv(ctx context.Context) (DataFrame, error) {
	if st.open.To != st.session.localNode {
		return DataFrame{}, fmt.Errorf("%w: only the stream consumer may receive data", c.ErrDenied)
	}
	for {
		select {
		case <-st.done:
			return DataFrame{}, st.Err()
		default:
		}
		select {
		case f := <-st.recv:
			st.sendAck(f.Seq)
			return DataFrame{Seq: f.Seq, Offset: f.Offset, Payload: bytes.Clone(f.Payload), Final: f.Flags&flagFinal != 0}, nil
		case <-st.done:
			return DataFrame{}, st.Err()
		case <-st.endCh:
			select {
			case <-st.done:
				return DataFrame{}, st.Err()
			default:
			}
			select {
			case f := <-st.recv:
				st.sendAck(f.Seq)
				return DataFrame{Seq: f.Seq, Offset: f.Offset, Payload: bytes.Clone(f.Payload), Final: f.Flags&flagFinal != 0}, nil
			default:
				return DataFrame{}, io.EOF
			}
		case <-st.session.done:
			return DataFrame{}, st.session.Err()
		case <-ctx.Done():
			return DataFrame{}, ctx.Err()
		}
	}
}

func (n *Node) dialPeerMux(ctx context.Context, target TrustedPeer) (*tls.Conn, error) {
	if len(target.Addresses) == 0 {
		return nil, fmt.Errorf("%w: peer has no reachable address", c.ErrOffline)
	}
	cert, err := n.currentCertificate()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", c.ErrOffline, err)
	}
	var last error
	for i, address := range target.Addresses {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		tlsConn, err := n.dialCandidate(ctx, address, len(target.Addresses)-i, muxClientTLSConfig(cert))
		if err != nil {
			last = err
			continue
		}
		state := tlsConn.ConnectionState()
		pub, err := peerPublicKey(state, n.now())
		if err != nil || !bytes.Equal(pub, target.PublicKey) {
			_ = tlsConn.Close()
			return nil, fmt.Errorf("%w: peer certificate does not match pinned key", c.ErrDenied)
		}
		if state.NegotiatedProtocol != muxProtocol {
			_ = tlsConn.Close()
			return nil, fmt.Errorf("%w: peer did not negotiate authenticated mux", c.ErrUnsupported)
		}
		return tlsConn, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if last == nil {
		last = errors.New("unreachable")
	}
	return nil, fmt.Errorf("%w: %v", c.ErrOffline, last)
}

// DialMux opens a persistent mutually authenticated multiplexed TLS connection
// to an already paired node. The peer must have a MuxHandler configured.
func (n *Node) DialMux(ctx context.Context, peerNode string) (*Session, error) {
	n.mu.Lock()
	closed := n.closed
	n.mu.Unlock()
	if closed {
		return nil, fmt.Errorf("%w: node is closed", c.ErrConflict)
	}
	target, err := n.target(peerNode)
	if err != nil {
		return nil, err
	}
	conn, err := n.openPeerStream(ctx, target, streamMux)
	if err != nil {
		return nil, err
	}
	sess := newSession(n, conn, target, false)
	if err := n.trackSession(sess); err != nil {
		_ = sess.Close()
		return nil, err
	}
	return sess, nil
}

func (n *Node) acceptMux(conn meshStream, peer TrustedPeer) {
	sess := newSession(n, conn, peer, true)
	if err := n.trackSession(sess); err != nil {
		_ = sess.Close()
		return
	}
	handler := n.cfg.MuxHandler
	if handler == nil {
		// Keep the authenticated session alive long enough for the peer's
		// OpenStream to receive a stable ErrDisabled rejection; the read loop
		// rejects every stream open while this handler is absent.
		<-sess.done
		_ = sess.Close()
		return
	}
	handler(sess)
	_ = sess.Close()
}
