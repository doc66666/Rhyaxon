package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

const fileSize = c.MaxChunkSize + 31
const task = "natlab/v1"

type request struct {
	Batch  string
	File   bool
	Offer  *mesh.ICEExchange
	Finish bool `json:",omitempty"`
}
type response struct {
	Echo       netip.AddrPort `json:",omitzero"`
	Network    string
	Path, Hash string
	Answer     *mesh.ICEExchange
	Recent     []event
	Finished   bool `json:",omitempty"`
}

func open(ctx context.Context, s *mesh.Session, src, dst string, art *c.Artifact) (*mesh.Stream, error) {
	info := c.StreamOpen{StreamID: rand.Text(), Kind: c.StreamControl, From: src, To: dst, TaskID: task, GrantRef: task, ExpiresAt: time.Now().Add(time.Minute), ViewVersion: 1}
	if art != nil {
		info.Kind = c.StreamArtifact
		info.Artifact = art
		info.AttemptID = info.StreamID
		info.OperationID = info.StreamID
		info.ChunkSize = c.MaxChunkSize
	}
	return s.OpenStream(ctx, info)
}

func send(ctx context.Context, s *mesh.Session, from, to string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	st, err := open(ctx, s, from, to, nil)
	if err != nil {
		return err
	}
	defer st.Close()
	return st.Send(ctx, b)
}
func read(ctx context.Context, s *mesh.Session, v any) error {
	st, err := s.Accept(ctx)
	if err != nil {
		return err
	}
	defer st.Close()
	o := st.OpenInfo()
	if o.From != s.PeerNode() || o.TaskID != task || o.Kind != c.StreamControl {
		return c.ErrDenied
	}
	f, err := st.Recv(ctx)
	if err != nil {
		return err
	}
	return json.Unmarshal(f.Payload, v)
}
func generate(ctx context.Context, s *mesh.Session, from, to string) (string, error) {
	data := make([]byte, fileSize)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	st, err := open(ctx, s, from, to, &c.Artifact{Ref: "synthetic", SHA256: hash, Bytes: fileSize})
	if err != nil {
		return "", err
	}
	defer st.Close()
	off, err := st.ReceiveResume(ctx)
	if err != nil {
		return "", err
	}
	if off != 0 {
		return "", c.ErrConflict
	}
	for i := 0; i < len(data); i += c.MaxChunkSize {
		end := min(len(data), i+c.MaxChunkSize)
		if err = st.SendArtifactChunk(ctx, c.ArtifactChunk{StreamID: st.OpenInfo().StreamID, Offset: int64(i), Data: data[i:end], Final: end == len(data)}); err != nil {
			return "", err
		}
	}
	return hash, nil
}
func receive(ctx context.Context, s *mesh.Session) (string, error) {
	st, err := s.Accept(ctx)
	if err != nil {
		return "", err
	}
	defer st.Close()
	info := st.OpenInfo()
	if info.Kind != c.StreamArtifact || info.TaskID != task || info.From != s.PeerNode() || info.Artifact == nil || info.Artifact.Bytes != fileSize || info.Artifact.Ref != "synthetic" {
		return "", c.ErrDenied
	}
	if err = st.SendResume(ctx, 0); err != nil {
		return "", err
	}
	h := sha256.New()
	for i := 0; i < fileSize; {
		f, err := st.Recv(ctx)
		if err != nil {
			return "", err
		}
		if f.Offset != uint64(i) || len(f.Payload) != min(c.MaxChunkSize, fileSize-i) {
			return "", c.ErrInvalid
		}
		i += len(f.Payload)
		if f.Final != (i == fileSize) {
			return "", c.ErrInvalid
		}
		h.Write(f.Payload)
	}
	hash := hex.EncodeToString(h.Sum(nil))
	if hash != info.Artifact.SHA256 {
		return "", errors.New("digest mismatch")
	}
	return hash, nil
}

func (l *lab) serve(s *mesh.Session) {
	ctx, cancel := context.WithTimeout(l.ctx, 50*time.Second)
	defer cancel()
	peer := strings.TrimPrefix(s.PeerNode(), l.Run+"/")
	var r request
	if read(ctx, s, &r) != nil || len(r.Batch) != 12 || r.Offer != nil && r.File {
		return
	}
	if r.Finish {
		if peer != "A" || r.File || r.Offer != nil || r.Batch != l.batchID() {
			return
		}
		if send(ctx, s, l.id(l.Role), s.PeerNode(), response{Finished: true}) == nil {
			select {
			case <-ctx.Done():
			case <-s.Done():
			}
			l.stop()
		}
		return
	}
	if peer == "A" && r.Offer == nil {
		l.mu.Lock()
		if l.batch != r.Batch {
			l.batch = r.Batch
			l.recent = nil
		}
		l.mu.Unlock()
	}
	if r.Batch != l.batchID() {
		return
	}
	reply := response{Network: l.n.ICENetwork(), Path: s.DeliveryPath()}
	if l.Role == "S" && r.File && reply.Path == "quic4" {
		reply.Echo = s.TrialObservedIPv4()
	}
	var err error
	if r.File {
		if reply.Hash, err = receive(ctx, s); err != nil {
			return
		}
		l.mark(event{Batch: r.Batch, Kind: "received", Peer: peer, Hash: reply.Hash, Bytes: fileSize, Path: reply.Path})
	}
	if r.Offer != nil {
		if l.mode == "relay" {
			return
		}
		ans, err := l.n.AnswerICE(s.PeerNode(), *r.Offer, l.onICE(peer, r.Batch))
		if err != nil {
			return
		}
		reply.Answer = &ans
	} else if peer == "A" {
		l.mu.Lock()
		reply.Recent = append([]event(nil), l.recent...)
		l.mu.Unlock()
	}
	if send(ctx, s, l.id(l.Role), s.PeerNode(), reply) != nil {
		return
	}
	// The peer closes after consuming the response. Returning immediately
	// would race the mux writer and lose the last acknowledgement.
	select {
	case <-ctx.Done():
	case <-s.Done():
	}
}

func (l *lab) exchange(ctx context.Context, peer, batch string, sample bool, offer *mesh.ICEExchange) (response, error) {
	var reply response
	start := time.Now()
	src, dst := l.id(l.Role), l.id(peer)
	s, err := l.n.DialMux(ctx, dst)
	if err != nil {
		return reply, err
	}
	defer s.Close()
	if err = send(ctx, s, src, dst, request{Batch: batch, File: sample, Offer: offer}); err != nil {
		return reply, err
	}
	var hash string
	if sample {
		if hash, err = generate(ctx, s, src, dst); err != nil {
			return reply, err
		}
	}
	if err = read(ctx, s, &reply); err != nil {
		return reply, err
	}
	if reply.Hash != hash || reply.Path != s.DeliveryPath() || reply.Path == "unknown" {
		return reply, errors.New("unconfirmed transfer or path")
	}
	if sample {
		l.mark(event{Batch: batch, Kind: "sent", Peer: peer, Hash: hash, Bytes: fileSize, Path: reply.Path, MS: time.Since(start).Milliseconds()})
		if peer == "S" && reply.Echo.IsValid() {
			l.mark(event{Batch: batch, Kind: "port-check", Peer: peer, Comparison: s.TrialPortComparison(ctx, reply.Echo)})
		}
	}
	return reply, nil
}
