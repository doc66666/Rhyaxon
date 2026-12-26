//go:build mesh

package main

import (
	"context"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge/synapse"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ms "github.com/doc66666/Rhyaxon/internal/mesh/memorysync"
)

// Existing directory pulses carry a change counter, never titles or bodies.
// Changes to grants and adoptions are visible to the affected recipient only.
func (l *meshLink) methodVersions() map[string]uint64 {
	d := &l.station.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	m := &d.state.Methods
	now := time.Now().UTC()
	for _, r := range m.Records {
		if !now.Before(r.Entry.ExpiresAt) {
			epochs := l.ownerEpochs()
			_ = d.update(func(st *deskState) { st.Methods.prune(epochs, now) })
			break
		}
	}
	if len(m.Changed) == 0 {
		return nil
	}
	out := map[string]uint64{}
	for peer, at := range m.Changed {
		if time.Since(at) < methodWindow {
			out[peer] = uint64(at.UnixNano())
		}
	}
	return out
}
func (l *meshLink) methodRPC(peer string, r c.Request) (any, error) {
	epoch := l.ownerEpochs()[peer]
	if epoch == "" {
		return nil, c.ErrDenied
	}
	s := l.station
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	m := &d.state.Methods
	if r.Capability == "directory.methods" {
		if len(r.Arguments) != 0 || m.Changed[peer].IsZero() {
			return nil, c.ErrDenied
		}
		var entries []ms.MemoryEntry
		var accepted []string
		for _, record := range m.Records {
			e := record.Entry
			if !now.Before(e.ExpiresAt) {
				continue
			}
			if record.Grants[peer] == epoch && e.SourceNode == s.host.Node {
				entries = append(entries, e)
			}
			if record.OriginEpoch == epoch && e.SourceNode == peer {
				accepted = append(accepted, e.MemoryID)
			}
		}
		page, err := l.MethodIndex(peer, m.Changed[peer], entries)
		if err != nil {
			return nil, err
		}
		return methodPage{Snapshot: page, Accepted: accepted}, nil
	}
	var q ms.FetchRequest
	if decodeLocal(r.Arguments, &q) != nil {
		return nil, c.ErrInvalid
	}
	item := m.Records[methodKey(s.host.Node, q.MemoryID)]
	e := item.Entry
	if item.Grants[peer] != epoch || e.SourceNode != s.host.Node || e.Version != q.Version || q.GrantRef != e.MemoryID || !now.Before(e.ExpiresAt) || q.ExpiresAt.After(e.ExpiresAt) {
		return nil, c.ErrDenied
	}
	return l.MethodReply(peer, q, []byte(item.Body))
}
func (l *meshLink) methodView(peer, epoch string, page methodPage) (*synapse.View, synapse.Use, error) {
	owner := l.station.host.OwnerFor("directory")
	use := synapse.Use{Principal: owner, Scope: ms.Scope{Kind: ms.ScopeUser, ID: owner.Subject}, Purpose: "work-method"}
	for _, p := range l.TrustedPeers() {
		if p.Node != peer || epoch == "" || pairingPin(p) != epoch || p.Audience != "own-device" {
			continue
		}
		v, err := synapse.New(peer, p.Subject, p.PublicKey, owner, nil)
		if err != nil {
			return nil, use, err
		}
		if err = v.Apply(page.Snapshot); err != nil {
			return nil, use, err
		}
		return v, use, nil
	}
	return nil, use, c.ErrDenied
}
func findMethod(page methodPage, id string) (ms.MemoryEntry, bool) {
	for _, x := range page.Snapshot.Index.Entries {
		if x.Entry.MemoryID == id {
			return x.Entry, true
		}
	}
	return ms.MemoryEntry{}, false
}
func (l *meshLink) syncMethods(ctx context.Context, peer string, version uint64) {
	d := &l.station.desk
	d.mu.Lock()
	prev := d.methods[peer]
	saved := d.state.Methods.Latest[peer]
	if version == 0 && prev == nil && saved.Version == 0 {
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	epoch := l.ownerEpochs()[peer]
	if epoch == "" {
		return
	}
	d.mu.Lock()
	prev = d.methods[peer]
	saved = d.state.Methods.Latest[peer]
	if saved.Epoch == epoch && saved.Version > version {
		d.mu.Unlock()
		return
	}
	if prev != nil && prev.epoch == epoch && prev.page.Snapshot.Index.RevokeEpoch == version && !prev.stale {
		// Expired headers are omitted by the sender even without a new publication.
		if !slices.ContainsFunc(prev.page.Snapshot.Index.Entries, func(x ms.SignedIndexEntry) bool { return !time.Now().Before(x.Entry.ExpiresAt) }) {
			d.mu.Unlock()
			return
		}
	}
	if prev != nil {
		prev.stale = true
	}
	d.mu.Unlock()
	var page methodPage
	if version != 0 {
		call, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if l.control(call, peer, "directory.methods", nil, &page) != nil || page.Snapshot.Index.RevokeEpoch != version || len(page.Snapshot.Index.Entries) > maxMethods || len(page.Accepted) > maxMethods {
			return
		}
		v, _, err := l.methodView(peer, epoch, page)
		if err != nil {
			return
		}
		v.Disconnect()
		ids := map[string]bool{}
		for _, sig := range page.Snapshot.Index.Entries {
			e := sig.Entry
			if !validMethodHeader(e) || ids[e.MemoryID] || e.Scope.Kind != ms.ScopeUser || e.Scope.ID != l.station.host.Owner || e.Version > version {
				return
			}
			ids[e.MemoryID] = true
		}
	}
	if l.ownerEpochs()[peer] != epoch {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// Directory replies and signed pages can arrive out of order. Compare
	// against the committed watermark again after both network round trips.
	saved = d.state.Methods.Latest[peer]
	if saved.Epoch == epoch && saved.Version > version {
		return
	}
	prev = d.methods[peer]
	if prev != nil && prev.epoch == epoch && prev.page.Snapshot.Index.RevokeEpoch == version && !prev.stale {
		return
	}
	if d.methods == nil {
		d.methods = map[string]*methodInbox{}
	}
	now := time.Now().UTC()
	// Full snapshots remove adopted copies on withdrawal, never on a timeout.
	if err := d.update(func(st *deskState) {
		m := &st.Methods
		if m.Latest == nil {
			m.Latest = map[string]methodWatermark{}
		}
		if version > 0 {
			m.Latest[peer] = methodWatermark{epoch, version}
		} else {
			delete(m.Latest, peer)
		}
		for key, r := range m.Records {
			if r.Entry.SourceNode != peer {
				continue
			}
			e, ok := findMethod(page, r.Entry.MemoryID)
			if !ok || r.OriginEpoch != epoch || e.Digest != r.Entry.Digest || e.Version != r.Entry.Version {
				m.remove(key, now)
			}
		}
	}); err != nil {
		return
	}
	inbox := &methodInbox{epoch: epoch, page: page, preview: map[string]string{}}
	if prev != nil && prev.epoch == epoch {
		for id, digest := range prev.preview {
			if e, ok := findMethod(page, id); ok && e.Digest == digest {
				inbox.preview[id] = digest
			}
		}
	}
	if version != 0 {
		d.methods[peer] = inbox
	} else {
		delete(d.methods, peer)
	}
}

func (l *meshLink) fetchMethod(ctx context.Context, peer, id, version string, adopt bool) (string, error) {
	epoch := l.ownerEpochs()[peer]
	s := l.station
	d := &s.desk
	d.mu.Lock()
	in := d.methods[peer]
	if in == nil || in.stale || epoch == "" || epoch != in.epoch {
		d.mu.Unlock()
		return "", c.ErrDenied
	}
	e, ok := findMethod(in.page, id)
	if !ok || methodVersion(e) != version || adopt && in.preview[id] != e.Digest {
		d.mu.Unlock()
		return "", c.ErrDenied
	}
	d.mu.Unlock()
	v, use, err := l.methodView(peer, epoch, in.page)
	if err != nil {
		return "", err
	}
	defer v.Disconnect()
	handle, err := v.Allow(synapse.Grant{Use: use, MemoryID: id, Version: e.Version, Reference: id, ExpiresAt: e.ExpiresAt})
	if err != nil {
		return "", err
	}
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := v.Load(call, use, handle, func(cctx context.Context, q ms.FetchRequest) (ms.FetchResponse, error) {
		var reply ms.FetchResponse
		err := l.control(cctx, peer, "directory.method.fetch", q, &reply)
		return reply, err
	})
	if err != nil {
		return "", err
	}
	body := string(data)
	epochs := s.ownerEpochs()
	d.mu.Lock()
	defer d.mu.Unlock()
	in = d.methods[peer]
	if epochs[peer] != epoch || in == nil || in.epoch != epoch || in.stale || !time.Now().Before(e.ExpiresAt) || !cleanMethodText(body, 500) {
		return "", c.ErrDenied
	}
	current, ok := findMethod(in.page, id)
	if !ok || current.Version != e.Version || current.Digest != e.Digest {
		return "", c.ErrDenied
	}
	if !adopt {
		in.preview[id] = e.Digest
		return body, nil
	}
	if in.preview[id] != e.Digest {
		return "", c.ErrDenied
	}
	now := time.Now().UTC()
	err = d.update(func(st *deskState) {
		st.Methods.prune(epochs, now)
		st.Methods.put(methodRecord{Entry: e, Body: body, OriginEpoch: epoch})
		st.Methods.touch(peer, now)
	})
	if err == nil {
		delete(in.preview, id)
	}
	return body, err
}
