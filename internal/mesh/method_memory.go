package mesh

import (
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ms "github.com/doc66666/Rhyaxon/internal/mesh/memorysync"
	"time"
)

// Methods are immutable. A replacement is a new publication. A complete,
// recipient-specific page replaces the previous one, including omissions.
func (n *Node) MethodIndex(to string, changed time.Time, entries []ms.MemoryEntry) (ms.ResyncResponse, error) {
	var out ms.ResyncResponse
	me := n.identity
	p, ok := n.trust.get(to)
	if !ok || p.Subject != me.Subject || p.Audience != "own-device" || changed.IsZero() {
		return out, c.ErrDenied
	}
	version := uint64(changed.UnixNano())
	batch, err := ms.SignRevocationBatch(me.PrivateKey, ms.SignedRevocationBatch{ProtocolVersion: ms.ProtocolVersion, SourceNode: me.Node, SourceSubject: me.Subject, Epoch: version, IssuedAt: changed})
	if err != nil {
		return out, err
	}
	page := ms.IndexPage{ProtocolVersion: ms.ProtocolVersion, SourceNode: me.Node, Complete: true, RevokeEpoch: version}
	for _, m := range entries {
		if m.SourceNode != me.Node || m.SourceSubject != me.Subject || m.Scope != (ms.Scope{Kind: ms.ScopeUser, ID: me.Subject}) || m.Version > version || m.ValidateAt(time.Now()) != nil {
			return out, c.ErrDenied
		}
		sig, err := ms.SignIndexEntry(me.PrivateKey, m)
		if err != nil {
			return out, err
		}
		page.Entries = append(page.Entries, sig)
	}
	return ms.ResyncResponse{ProtocolVersion: ms.ProtocolVersion, RequesterNode: to, SourceNode: me.Node, Index: page, Revocation: &batch}, nil
}

// The caller has verified the recipient against the publication's live
// grant. Bind the exact response to this requester and its one-time nonce.
func (n *Node) MethodReply(peer string, r ms.FetchRequest, data []byte) (ms.FetchResponse, error) {
	now := time.Now().UTC()
	p, ok := n.trust.get(peer)
	if !ok || p.Subject != n.identity.Subject || p.Audience != "own-device" || p.Subject != r.RequesterSubject || peer != r.RequesterNode || r.SourceNode != n.identity.Node || r.Scope != (ms.Scope{Kind: ms.ScopeUser, ID: p.Subject}) || r.Purpose != "work-method" || r.ValidateAt(now) != nil {
		return ms.FetchResponse{}, c.ErrDenied
	}
	return ms.SignFetchResponse(n.identity.PrivateKey, ms.FetchResponse{RequestID: r.RequestID, RequesterNode: peer, RequesterSubject: p.Subject, SourceNode: n.identity.Node, SourceSubject: n.identity.Subject, Scope: r.Scope, MemoryID: r.MemoryID, Version: r.Version, ContentType: "text/plain", Data: data, IssuedAt: now, ExpiresAt: r.ExpiresAt})
}
