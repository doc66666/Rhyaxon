package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ms "github.com/doc66666/Rhyaxon/internal/mesh/memorysync"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const methodWindow = 7 * 24 * time.Hour
const maxMethods = 32

// Published records keep recipient pairing epochs. Only a local, explicit
// adoption stores somebody else's text. Adopted copies cannot be forwarded.
type methodRecord struct {
	Entry       ms.MemoryEntry
	Body        string
	Grants      map[string]string `json:",omitempty"`
	OriginEpoch string            `json:",omitempty"`
	Uses        int               `json:",omitempty"`
}
type methodState struct {
	Records map[string]methodRecord    `json:",omitempty"`
	Changed map[string]time.Time       `json:",omitempty"`
	Latest  map[string]methodWatermark `json:",omitempty"`
}
type methodWatermark struct {
	Epoch   string
	Version uint64
}
type methodPage struct {
	Snapshot ms.ResyncResponse
	Accepted []string `json:",omitempty"`
}
type methodInbox struct {
	epoch   string
	page    methodPage
	preview map[string]string
	stale   bool
}
type methodCard struct {
	ID         string   `json:"id"`
	Source     string   `json:"source"`
	Title      string   `json:"title"`
	Tags       []string `json:"tags"`
	Version    string   `json:"version"`
	ExpiresAt  int64    `json:"expiresAt"`
	Adopted    bool     `json:"adopted"`
	SharedWith []string `json:"sharedWith,omitempty"`
	AdoptedBy  []string `json:"adoptedBy,omitempty"`
	Uses       int      `json:"uses,omitempty"`
}

func methodKey(source, id string) string    { return source + "/" + id }
func methodVersion(e ms.MemoryEntry) string { return strconv.FormatUint(e.Version, 10) }
func (m *methodState) touch(peer string, now time.Time) {
	if m.Changed == nil {
		m.Changed = map[string]time.Time{}
	}
	if prev := m.Changed[peer]; !now.After(prev) {
		now = prev.Add(time.Nanosecond)
	}
	m.Changed[peer] = now
}
func (m *methodState) put(item methodRecord) {
	if m.Records == nil {
		m.Records = map[string]methodRecord{}
	}
	m.Records[methodKey(item.Entry.SourceNode, item.Entry.MemoryID)] = item
}
func (m *methodState) remove(key string, now time.Time) {
	r, ok := m.Records[key]
	if !ok {
		return
	}
	for id := range r.Grants {
		m.touch(id, now)
	}
	if r.OriginEpoch != "" {
		m.touch(r.Entry.SourceNode, now)
	}
	delete(m.Records, key)
}
func (r methodRecord) valid(epochs map[string]string, now time.Time) bool {
	return now.Before(r.Entry.ExpiresAt) && (r.OriginEpoch == "" || r.OriginEpoch == epochs[r.Entry.SourceNode])
}
func (m *methodState) prune(epochs map[string]string, now time.Time) {
	for key, r := range m.Records {
		if !r.valid(epochs, now) {
			m.remove(key, now)
		}
	}
	for id, at := range m.Changed {
		if epochs[id] == "" || !now.Before(at.Add(methodWindow)) {
			delete(m.Changed, id)
		}
	}
	for id, w := range m.Latest {
		if epochs[id] != w.Epoch {
			delete(m.Latest, id)
		}
	}
}
func methodSummary(e ms.MemoryEntry) methodCard {
	return methodCard{ID: e.MemoryID, Source: e.SourceNode, Title: e.Title, Version: methodVersion(e), Tags: slices.Clone(e.Tags), ExpiresAt: e.ExpiresAt.UnixMilli()}
}
func (d *deskBook) methodCards(epochs map[string]string, now time.Time) []methodCard {
	var cards []methodCard
	for _, r := range d.state.Methods.Records {
		if !r.valid(epochs, now) {
			continue
		}
		card := methodSummary(r.Entry)
		card.Adopted = r.OriginEpoch != ""
		card.Uses = r.Uses
		for id, epoch := range r.Grants {
			if epochs[id] != epoch {
				continue
			}
			card.SharedWith = append(card.SharedWith, id)
			if in := d.methods[id]; in != nil && in.epoch == epoch && !in.stale && slices.Contains(in.page.Accepted, card.ID) {
				card.AdoptedBy = append(card.AdoptedBy, id)
			}
		}
		slices.Sort(card.SharedWith)
		slices.Sort(card.AdoptedBy)
		cards = append(cards, card)
	}
	for source, in := range d.methods {
		if in.epoch != epochs[source] || in.stale {
			continue
		}
		for _, sig := range in.page.Snapshot.Index.Entries {
			e := sig.Entry
			if _, saved := d.state.Methods.Records[methodKey(source, e.MemoryID)]; !saved && now.Before(e.ExpiresAt) {
				cards = append(cards, methodSummary(e))
			}
		}
	}
	slices.SortFunc(cards, func(a, b methodCard) int {
		return strings.Compare(methodKey(a.Source, a.ID), methodKey(b.Source, b.ID))
	})
	return cards
}
func cleanMethodText(s string, max int) bool {
	return strings.TrimSpace(s) == s && s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && workspace.Redact(s) == s && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) < 0
}
func validMethodHeader(e ms.MemoryEntry) bool {
	if !strings.HasPrefix(e.MemoryID, "method-") || !cleanMethodText(e.Title, 50) || strings.Contains(e.Title, "\n") || len(e.Tags) == 0 || len(e.Tags) > 6 || e.Bytes > 2000 || e.ContentType != "text/plain" || e.Version != uint64(e.IssuedAt.UnixNano()) || !e.ExpiresAt.Equal(e.IssuedAt.Add(methodWindow)) {
		return false
	}
	for _, tag := range e.Tags {
		if !cleanMethodText(tag, 24) || strings.Contains(tag, "\n") {
			return false
		}
	}
	return true
}

type methodTransport interface {
	fetchMethod(context.Context, string, string, string, bool) (string, error)
}

func (s *station) methodAction(ctx context.Context, a request) (any, error) {
	if !managedOwner(s.host.Owner) || a.Task != "" {
		return nil, c.ErrDenied
	}
	d := &s.desk
	epochs := s.ownerEpochs()
	now := time.Now().UTC()
	switch a.Op {
	case "methods.preferences":
		if s.engine == nil {
			return nil, c.ErrDisabled
		}
		return s.engine.ConfirmedPreferences(), nil
	case "methods.refresh":
		call, stop := context.WithTimeout(ctx, 4*time.Second)
		defer stop()
		var wg sync.WaitGroup
		slots := make(chan struct{}, 4)
		for peer := range epochs {
			select {
			case slots <- struct{}{}:
			case <-call.Done():
				wg.Wait()
				return nil, call.Err()
			}
			wg.Go(func() { defer func() { <-slots }(); _ = s.link.refresh(call, peer) })
		}
		wg.Wait()
		return true, ctx.Err()
	case "methods.publish":
		var q struct {
			Title, Body string
			Tags, Peers []string
		}
		if decodeLocal(a.Payload, &q) != nil || len(q.Peers) == 0 || len(q.Peers) > 32 || a.ID != "" || a.Peer != "" {
			return nil, c.ErrInvalid
		}
		q.Title = strings.TrimSpace(q.Title)
		q.Body = strings.TrimSpace(q.Body)
		if !cleanMethodText(q.Body, 500) {
			return nil, c.ErrInvalid
		}
		grants := map[string]string{}
		for _, id := range q.Peers {
			if epochs[id] == "" {
				return nil, c.ErrDenied
			}
			grants[id] = epochs[id]
		}
		for i := range q.Tags {
			q.Tags[i] = strings.TrimSpace(q.Tags[i])
		}
		slices.Sort(q.Tags)
		e := ms.MemoryEntry{ProtocolVersion: ms.ProtocolVersion, MemoryID: "method-" + rand.Text(), SourceNode: s.host.Node, SourceSubject: s.host.Owner, Version: uint64(now.UnixNano()), Scope: ms.Scope{Kind: ms.ScopeUser, ID: s.host.Owner}, Title: q.Title, Tags: slices.Compact(q.Tags), Bytes: int64(len(q.Body)), Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(q.Body))), ContentType: "text/plain", IssuedAt: now, ExpiresAt: now.Add(methodWindow)}
		if !validMethodHeader(e) || e.Validate() != nil {
			return nil, c.ErrInvalid
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		active := 0
		for _, item := range d.state.Methods.Records {
			if item.OriginEpoch == "" && item.valid(epochs, now) {
				active++
			}
		}
		if active >= maxMethods {
			return nil, c.ErrConflict
		}
		return true, d.update(func(st *deskState) {
			st.Methods.prune(epochs, now)
			st.Methods.put(methodRecord{Entry: e, Body: q.Body, Grants: grants})
			for id := range grants {
				st.Methods.touch(id, now)
			}
		})
	case "methods.preview", "methods.adopt", "methods.forget":
		var q struct{ Version string }
		if a.Peer == "" || a.ID == "" || decodeLocal(a.Payload, &q) != nil || q.Version == "" {
			return nil, c.ErrInvalid
		}
		key := methodKey(a.Peer, a.ID)
		d.mu.Lock()
		item, has := d.state.Methods.Records[key]
		if has {
			defer d.mu.Unlock()
			if methodVersion(item.Entry) != q.Version || !item.valid(epochs, now) {
				return nil, c.ErrDenied
			}
			switch a.Op {
			case "methods.forget":
				return true, d.update(func(st *deskState) { st.Methods.remove(key, now) })
			case "methods.adopt":
				return item.OriginEpoch != "", nil
			default:
				return map[string]string{"body": item.Body}, nil
			}
		}
		d.mu.Unlock()
		tr, ok := s.link.(methodTransport)
		if !ok || epochs[a.Peer] == "" || a.Op == "methods.forget" {
			return nil, c.ErrDenied
		}
		body, err := tr.fetchMethod(ctx, a.Peer, a.ID, q.Version, a.Op == "methods.adopt")
		if err != nil {
			return nil, err
		}
		if a.Op == "methods.adopt" {
			return true, nil
		}
		return map[string]string{"body": body}, nil
	}
	return nil, c.ErrUnsupported
}
