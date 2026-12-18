//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

type meshLink struct {
	*mesh.Node
	host *bridge.Host
}

func (s *station) connect(dir, addr string) error {
	h := s.host
	if !strings.Contains(h.Node, "/") || h.Owner == "" || strings.HasSuffix(h.Node, "/") {
		return c.ErrInvalid
	}
	inbox, err := bridge.OpenInbox(filepath.Join(dir, "received"), h.Node)
	if err != nil {
		return err
	}
	h.Inbox = inbox
	n, err := mesh.NewNode(mesh.Config{Dir: dir, Node: h.Node, Subject: h.Owner, ListenAddr: addr, OwnerAudience: "owner", Executor: h})
	if err != nil {
		return err
	}
	s.fingerprint = n.LocalFingerprint()
	if err = n.Start(); err != nil {
		n.Close()
		return err
	}
	s.link = &meshLink{n, h}
	return nil
}
func (l *meshLink) Pin(id string) string {
	for _, p := range l.TrustedPeers() {
		if p.Node == id {
			return mesh.Fingerprint(p.PublicKey)
		}
	}
	return ""
}
func (l *meshLink) Identity(id string) (c.Principal, bool) {
	for _, p := range l.TrustedPeers() {
		if p.Node == id {
			return c.Principal{Subject: p.Subject, Node: p.Node, Audience: p.Audience}, true
		}
	}
	return c.Principal{}, false
}
func (l *meshLink) Pair(op string, b json.RawMessage) (any, error) {
	switch op {
	case "invite":
		return l.CreateInvitation(5*time.Minute, "member")
	case "accept":
		var inv mesh.Invitation
		if json.Unmarshal(b, &inv) != nil {
			return nil, c.ErrInvalid
		}
		return l.AcceptInvitation(&inv, mesh.AcceptOptions{InviterAudience: "member"})
	case "complete":
		var acc mesh.Acceptance
		if json.Unmarshal(b, &acc) != nil {
			return nil, c.ErrInvalid
		}
		peer, err := l.CompleteInvitation(&acc)
		return peer.Node, err
	}
	return nil, c.ErrInvalid
}
func (l *meshLink) Directory(ctx context.Context) ([]c.VisiblePeer, error) {
	p := l.host.OwnerFor("directory")
	id := time.Now().UTC().Format(time.RFC3339Nano)
	r := c.Request{ProtocolVersion: c.Version, MessageID: id, OperationID: id, TaskID: p.TaskID, StepID: "directory", AttemptID: id, PlanVersion: 1, From: p.Node, To: p.Node, Provider: "mesh", Capability: "mesh.peers", CapabilityVersion: 1, ExpiresAt: time.Now().Add(10 * time.Second)}
	v, err := l.Provider().Invoke(ctx, p, r)
	if err != nil {
		return nil, err
	}
	var peers []c.VisiblePeer
	err = json.Unmarshal(v.Data, &peers)
	return peers, err
}
