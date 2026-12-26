package mesh

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	// CapabilityPeers is the only capability this first mesh slice advertises.
	CapabilityPeers = "mesh.peers"
	peersVersion    = uint32(1)
)

// Provider is the local Rhyax-facing mesh capability provider. Only the
// local owner principal receives the directory; all remote calls go through
// the authenticated RPC path and injected executor instead.
type Provider struct {
	node *Node
}

var _ c.Provider = (*Provider)(nil)

func NewProvider(node *Node) *Provider { return &Provider{node: node} }

// Provider implements Node.Provider for convenient host wiring.
func (n *Node) Provider() *Provider { return NewProvider(n) }

func (n *Node) isLocalOwner(p c.Principal) bool {
	return p.Node == n.identity.Node &&
		p.Subject == n.identity.Subject &&
		p.Audience == n.cfg.OwnerAudience &&
		p.TaskID != ""
}

// List returns mesh.peers only for the local owner view. Other principals get
// no directory entry and no error that would reveal whether it exists.
func (p *Provider) List(ctx context.Context, principal c.Principal) ([]c.Capability, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p == nil || p.node == nil || !p.node.isLocalOwner(principal) {
		return []c.Capability{}, nil
	}
	return []c.Capability{{
		Name:         CapabilityPeers,
		Provider:     "mesh",
		Version:      peersVersion,
		Kind:         "read",
		Scope:        "member",
		InputSchema:  json.RawMessage(`{"type":"object","additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"array","items":{"type":"object"}}`),
		Online:       true,
	}}, nil
}

func validPeersRequest(principal c.Principal, req c.Request) error {
	if req.ProtocolVersion != uint32(c.Version) {
		return fmt.Errorf("%w: protocol version", c.ErrUnsupported)
	}
	if req.Provider != "mesh" || req.Capability != CapabilityPeers {
		return fmt.Errorf("%w: capability", c.ErrUnsupported)
	}
	if req.CapabilityVersion != peersVersion {
		return fmt.Errorf("%w: capability version", c.ErrUnsupported)
	}
	if req.From != principal.Node || req.To != principal.Node || req.TaskID != principal.TaskID {
		return fmt.Errorf("%w: mesh.peers is a local owner read", c.ErrDenied)
	}
	if req.MessageID == "" || req.OperationID == "" || req.StepID == "" ||
		req.PlanVersion == 0 || req.AttemptID == "" || req.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: incomplete mesh.peers request", c.ErrInvalid)
	}
	args := bytes.TrimSpace(req.Arguments)
	if len(args) != 0 && !bytes.Equal(args, []byte("{}")) {
		return fmt.Errorf("%w: mesh.peers takes no arguments", c.ErrInvalid)
	}
	return nil
}

func (n *Node) probe(ctx context.Context, peer TrustedPeer) bool {
	rpcID, err := newRPCID()
	if err != nil {
		return false
	}
	frame := wireFrame{Version: uint32(c.Version), RPCID: rpcID, Kind: kindPing}
	// A dead UDP mapping can still accept local writes. Give a liveness
	// probe time to retire it and try the relay. Never duplicate user RPCs.
	if w := n.publicNet(); w != nil && w.light != nil && w.light.current() != nil && n.HasDirectPath(peer.Node) {
		limit := 700 * time.Millisecond
		if deadline, ok := ctx.Deadline(); ok {
			limit = min(limit, time.Until(deadline)/2)
		}
		first, stop := context.WithTimeout(ctx, limit)
		_, err = n.rpc(first, peer, frame, 1)
		stop()
		if err == nil {
			return true
		}
		if ctx.Err() != nil || n.HasDirectPath(peer.Node) {
			return false
		}
	}
	_, err = n.rpc(ctx, peer, frame, 1)
	return err == nil
}

// Invoke handles mesh.peers. The returned VisiblePeer entries expose only the
// pinned node label and an observed direct/relay/offline state; they contain no
// addresses, keys, file paths, task data or provider-internal details.
func (p *Provider) Invoke(ctx context.Context, principal c.Principal, req c.Request) (c.Result, error) {
	if err := ctx.Err(); err != nil {
		return c.Result{}, err
	}
	if p == nil || p.node == nil {
		return c.Result{}, c.ErrDisabled
	}
	if !p.node.isLocalOwner(principal) {
		return c.Result{}, fmt.Errorf("%w: mesh.peers requires the local owner principal", c.ErrDenied)
	}
	if err := validPeersRequest(principal, req); err != nil {
		return c.Result{}, err
	}
	if !req.ExpiresAt.After(p.node.now()) {
		return c.Result{}, fmt.Errorf("%w: request expired", c.ErrDenied)
	}
	trusted := p.node.trust.list()
	peers := make([]c.VisiblePeer, len(trusted))
	probeCtx, cancel := context.WithTimeout(ctx, p.node.cfg.ProbeTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for i, peer := range trusted {
		wg.Add(1)
		go func(i int, peer TrustedPeer) {
			defer wg.Done()
			online := peer.PublicKey != nil && p.node.probe(probeCtx, peer)
			route := "offline"
			if online {
				route = "direct"
				if p.node.relayRoute(peer) {
					route = "relay"
				}
			}
			peers[i] = c.VisiblePeer{Node: peer.Node, Online: online, Route: route}
		}(i, peer)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return c.Result{}, err
	}
	data, err := json.Marshal(peers)
	if err != nil {
		return c.Result{}, err
	}
	onlineCount := 0
	for _, peer := range peers {
		if peer.Online {
			onlineCount++
		}
	}
	return c.Result{
		Summary: fmt.Sprintf("%d paired peers, %d online", len(peers), onlineCount),
		Data:    data,
	}, nil
}
