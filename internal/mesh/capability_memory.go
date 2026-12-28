package mesh

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ms "github.com/doc66666/Rhyaxon/internal/mesh/memorysync"
)

const RouteLifetime = 7 * 24 * time.Hour

// CapabilityMemory signs only the device's own small discovery index.
// No task identifiers, provider addresses, dialogue or artifact data.
func (n *Node) CapabilityMemory(to string, catalog map[string]string, seen map[string]time.Time, updated, cleared time.Time) (ms.ResyncResponse, error) {
	return n.CapabilityMemoryWithRemovals(to, catalog, seen, updated, cleared, nil)
}
func (n *Node) CapabilityMemoryWithRemovals(to string, catalog map[string]string, seen map[string]time.Time, updated, all time.Time, removed map[string]time.Time) (ms.ResyncResponse, error) {
	id := n.identity
	var out ms.ResyncResponse
	if !slices.ContainsFunc(n.TrustedPeers(), func(p TrustedPeer) bool { return p.Node == to && p.Subject == id.Subject && p.Audience == "own-device" }) || updated.IsZero() {
		return out, c.ErrDenied
	}
	epoch := uint64(updated.UnixNano())
	revoke := ms.SignedRevocationBatch{ProtocolVersion: ms.ProtocolVersion, SourceNode: id.Node, SourceSubject: id.Subject, Epoch: epoch, IssuedAt: updated}
	page := ms.IndexPage{ProtocolVersion: ms.ProtocolVersion, SourceNode: id.Node, Complete: true, RevokeEpoch: epoch}
	now := time.Now()
	for _, key := range slices.Sorted(maps.Keys(catalog)) {
		mid := "route-" + key
		cleared := all
		if t := removed[key]; t.After(cleared) {
			cleared = t
		}
		if !cleared.IsZero() {
			revoke.Revoked = append(revoke.Revoked, ms.Revocation{MemoryID: mid, ThroughVersion: uint64(cleared.UnixNano())})
		}
		at := seen[key]
		if !at.After(cleared) || !now.Before(at.Add(RouteLifetime)) {
			continue
		}
		entry := ms.MemoryEntry{ProtocolVersion: ms.ProtocolVersion, MemoryID: mid, SourceNode: id.Node, SourceSubject: id.Subject, Version: uint64(at.UnixNano()), Scope: ms.Scope{Kind: ms.ScopeUser, ID: id.Subject}, Title: catalog[key], Tags: []string{key}, ContentType: "text/plain", Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(key))), Bytes: int64(len(key)), IssuedAt: at, ExpiresAt: at.Add(RouteLifetime)}
		signed, err := ms.SignIndexEntry(id.PrivateKey, entry)
		if err != nil {
			return out, err
		}
		page.Entries = append(page.Entries, signed)
	}
	batch, err := ms.SignRevocationBatch(id.PrivateKey, revoke)
	if err != nil {
		return out, err
	}
	return ms.ResyncResponse{ProtocolVersion: ms.ProtocolVersion, SourceNode: id.Node, RequesterNode: to, Index: page, Revocation: &batch}, nil
}
