package mesh

import (
	"fmt"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// NodeEventKind identifies a local, non-dialing state change notification.
type NodeEventKind string

const (
	EventPeerTrusted           NodeEventKind = "peer.trusted"
	EventPeerAddressUpdated    NodeEventKind = "peer.address.updated"
	EventPeerRevoked           NodeEventKind = "peer.revoked"
	EventPeerRevocationCleared NodeEventKind = "peer.revocation.cleared"
	EventSessionOpened         NodeEventKind = "session.opened"
	EventSessionClosed         NodeEventKind = "session.closed"
)

// SessionSnapshot is a read-only view of one authenticated mux session. It is
// taken from local memory only; never dials, probes or waits for peer I/O.
type SessionSnapshot struct {
	PeerForwarded bool      `json:"peerForwarded,omitempty"`
	Relayed       bool      `json:"relayed,omitempty"`
	Peer          string    `json:"peer"`
	Inbound       bool      `json:"inbound"`
	ReadOnly      bool      `json:"readOnly,omitempty"`
	OpenStreams   int       `json:"openStreams"`
	ActiveOps     int       `json:"activeOps"`
	Idle          bool      `json:"idle"`
	Closed        bool      `json:"closed,omitempty"`
	StartedAt     time.Time `json:"startedAt"`
}

// NodeSnapshot is a local, non-dialing snapshot for hosts making connection
// retention decisions. TrustedPeers may contain cached addresses whose signed
// record has expired; authorization still comes only from the pinned identity.
type NodeSnapshot struct {
	Node         string            `json:"node"`
	TrustedPeers []TrustedPeer     `json:"trustedPeers"`
	RevokedPeers []RevokedPeer     `json:"revokedPeers,omitempty"`
	Sessions     []SessionSnapshot `json:"sessions"`
	At           time.Time         `json:"at"`
}

// NodeEvent is delivered best-effort to Node.Subscribe consumers. Events never
// block network or trust-store operations. If a slow consumer fills its buffer,
// later events are dropped; consult Snapshot for authoritative current state.
type NodeEvent struct {
	Kind       NodeEventKind    `json:"kind"`
	Peer       string           `json:"peer"`
	At         time.Time        `json:"at"`
	AddressSeq uint64           `json:"addressSeq,omitempty"`
	Addresses  []string         `json:"addresses,omitempty"`
	Session    *SessionSnapshot `json:"session,omitempty"`
}

// State returns a local-only snapshot of this session's active streams and
// reservations. Idle is true only while the session is open, has no registered
// streams (including pending inbound opens) and has no outstanding Reserve.
func (s *Session) State() SessionSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	idle := !s.closed && len(s.streams) == 0 && s.activeOps == 0
	return SessionSnapshot{
		PeerForwarded: s.DeliveryPath() == "peer", Peer: s.peer.Node, Inbound: s.server, ReadOnly: s.readOnly, Relayed: s.Relayed(),
		OpenStreams: len(s.streams), ActiveOps: s.activeOps,
		Idle: idle, Closed: s.closed, StartedAt: s.startedAt,
	}
}

// Reserve pins this session as busy without opening a stream yet. It closes
// the gap between a host deciding to start a call and OpenStream registering
// its first stream: CloseIfIdle cannot close a reserved session. The returned
// release function is safe to call more than once.
func (s *Session) Reserve() (release func(), err error) {
	s.mu.Lock()
	if s.closed {
		err := s.closeErr
		if err == nil {
			err = errSessionClosed
		}
		s.mu.Unlock()
		return nil, err
	}
	s.activeOps++
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			if s.activeOps > 0 {
				s.activeOps--
			}
			s.mu.Unlock()
		})
	}, nil
}

// CloseIfIdle atomically checks that there are no registered streams and no
// reservations, marks the session closed under the same lock used by
// OpenStream/handleFrame/Reserve, then closes it. It returns closed=false when
// the session still has active or pending work; callers must not force-close
// in that case if they want to protect an in-flight transfer.
func (s *Session) CloseIfIdle() (bool, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return true, nil
	}
	if len(s.streams) > 0 || s.activeOps > 0 {
		s.mu.Unlock()
		return false, nil
	}
	s.closed = true
	s.closeErr = errSessionClosed
	for p := range s.queues {
		s.queues[p] = nil
	}
	close(s.done)
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	if s.conn != nil {
		_ = s.conn.Close()
	}
	s.signal()
	s.wg.Wait()
	return true, nil
}

// Snapshot returns a local-only view of trust, revocations and active
// sessions. It never opens sockets or probes peers.
func (n *Node) Snapshot() NodeSnapshot {
	n.sessionsMu.Lock()
	sessions := make([]*Session, 0, len(n.sessions))
	for sess := range n.sessions {
		sessions = append(sessions, sess)
	}
	n.sessionsMu.Unlock()
	states := make([]SessionSnapshot, 0, len(sessions))
	for _, sess := range sessions {
		states = append(states, sess.State())
	}
	return NodeSnapshot{
		Node: n.identity.Node, TrustedPeers: n.trust.list(),
		RevokedPeers: n.trust.listRevoked(), Sessions: states, At: n.now().UTC(),
	}
}

// Subscribe registers a buffered local event stream. buffer <= 0 uses 64.
// The returned cancel function is idempotent; it removes and closes the
// channel. Events are emitted without network I/O and never block the sender.
func (n *Node) Subscribe(buffer int) (<-chan NodeEvent, func()) {
	if buffer <= 0 {
		buffer = 64
	}
	ch := make(chan NodeEvent, buffer)
	n.eventsMu.Lock()
	if n.subscribers == nil {
		n.subscribers = map[chan NodeEvent]struct{}{}
	}
	n.subscribers[ch] = struct{}{}
	n.eventsMu.Unlock()
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			n.eventsMu.Lock()
			if _, ok := n.subscribers[ch]; ok {
				delete(n.subscribers, ch)
				close(ch)
			}
			n.eventsMu.Unlock()
		})
	}
	return ch, cancel
}

func (n *Node) emit(event NodeEvent) {
	n.eventsMu.RLock()
	for ch := range n.subscribers {
		select {
		case ch <- event:
		default:
		}
	}
	n.eventsMu.RUnlock()
}

func (n *Node) emitPeerTrusted(peer TrustedPeer) {
	n.emit(NodeEvent{Kind: EventPeerTrusted, Peer: peer.Node, At: n.now().UTC()})
}

func (n *Node) emitPeerAddressUpdated(peer TrustedPeer) {
	n.emit(NodeEvent{
		Kind: EventPeerAddressUpdated, Peer: peer.Node, At: n.now().UTC(),
		AddressSeq: peer.AddressSeq, Addresses: append([]string(nil), peer.Addresses...),
	})
}

func (n *Node) emitPeerRevoked(node string) {
	n.emit(NodeEvent{Kind: EventPeerRevoked, Peer: node, At: n.now().UTC()})
}

func (n *Node) emitPeerRevocationCleared(node string) {
	n.emit(NodeEvent{Kind: EventPeerRevocationCleared, Peer: node, At: n.now().UTC()})
}

func (n *Node) emitSession(kind NodeEventKind, sess *Session) {
	if sess == nil {
		return
	}
	state := sess.State()
	n.emit(NodeEvent{Kind: kind, Peer: state.Peer, At: n.now().UTC(), Session: &state})
}

// CloseIdle is an alias for CloseIfIdle that makes intent explicit at call
// sites; both check and close atomically under the session lock.
func (s *Session) CloseIdle() (bool, error) {
	if s == nil {
		return false, fmt.Errorf("%w: nil session", c.ErrInvalid)
	}
	return s.CloseIfIdle()
}
