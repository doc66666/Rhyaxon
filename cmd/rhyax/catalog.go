package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/learning"
)

// No principal, file path, grant, command or remote address is taken from a
// caller to mount a capability. The directory is local to the signed-in host.
type localRead struct {
	Provider   string          `json:"provider"`
	Capability string          `json:"capability"`
	Version    uint32          `json:"version"`
	Arguments  json.RawMessage `json:"arguments"`
}

func decodeLocal(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return c.ErrInvalid
	}
	return nil
}

func (s *station) localPropose(ctx context.Context, q localRead) (c.Proposal, error) {
	p := s.host.OwnerFor("directory")
	id := rand.Text()
	return s.catalog.Propose(ctx, p, c.Request{
		ProtocolVersion: c.Version, MessageID: id, OperationID: id, TaskID: p.TaskID, StepID: "directory", PlanVersion: 1, AttemptID: id,
		From: p.Node, To: p.Node, Provider: q.Provider, Capability: q.Capability, CapabilityVersion: q.Version, Arguments: q.Arguments, ExpiresAt: time.Now().Add(10 * time.Second),
	})
}

// Load only explicitly named guides. Build the whole collection privately
// before publishing it so a bad revision cannot expose a partial collection.
func (s *station) mountGuides(ctx context.Context, path string) (func(), error) {
	var m struct {
		Collection string            `json:"collection"`
		Current    string            `json:"current"`
		Readings   string            `json:"readings"`
		Guides     map[string]string `json:"guides"`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if decodeLocal(raw, &m) != nil || strings.TrimSpace(m.Collection) == "" || m.Current == "" || m.Guides[m.Current] == "" {
		return nil, c.ErrInvalid
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	owner := s.host.OwnerFor("directory")
	store := learning.NewStore(learning.Config{ID: m.Collection, Owner: owner.Subject})
	digests := map[string]string{}
	for id, name := range m.Guides {
		ext := strings.ToLower(filepath.Ext(name))
		if id == "" || strings.TrimSpace(id) != id || !filepath.IsLocal(name) || (ext != ".md" && ext != ".txt") {
			return nil, c.ErrInvalid
		}
		info, err := root.Stat(name)
		if err != nil || !info.Mode().IsRegular() {
			return nil, c.ErrInvalid
		}
		body, err := root.ReadFile(name)
		if err != nil {
			return nil, err
		}
		digests[id] = reportSum(bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n")))
		_, err = store.Index(ctx, owner, learning.IndexSpec{DocID: "guide", Revision: id, Kind: learning.KindGuide, Content: body, MakeCurrent: id == m.Current})
		if err != nil {
			return nil, err
		}
	}
	// Fixed teaching rules only apply to the reviewed revisions. Another
	// collection may use the same names with entirely different thresholds.
	var table *learning.Table
	if m.Readings != "" && m.Collection == "lab-07" && m.Current == "G2" &&
		digests["G1"] == "2d5af3d204fb720179b1d27b2756e35570eadbc5da41339868dac6fd28e080de" &&
		digests["G2"] == "83064f69ae204e90c9c8ac88f90915d22229e54433a1a7cf2091312a6697a78e" {
		if !filepath.IsLocal(m.Readings) {
			return nil, c.ErrInvalid
		}
		info, err := root.Stat(m.Readings)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
			return nil, c.ErrInvalid
		}
		body, err := root.ReadFile(m.Readings)
		if err != nil {
			return nil, err
		}
		body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
		if reportSum(body) != "5a4122ad92f3944e8afcbe348e252ca83a65f9dca2d06766c066cfc3cf613224" {
			return nil, c.ErrInvalid
		}
		revision, err := store.Index(ctx, owner, learning.IndexSpec{DocID: "readings", Revision: "r1", Kind: learning.KindData, Content: body, MakeCurrent: true, LocalOnlyColumns: []string{"private_note"}, SamplingIntervalSeconds: 10})
		if err != nil {
			return nil, err
		}
		table = revision.Table
	}
	unmount, err := s.catalog.Mount(bridge.ReadGrant{Principal: owner, Provider: learning.ProviderName, Capability: learning.CapabilityName, Version: 1}, learning.NewProvider(store))
	if err == nil {
		s.guides = map[string]string{"current": m.Current, "collection": m.Collection}
	}
	if err != nil || table == nil {
		return unmount, err
	}
	b := &s.lesson
	b.mu.Lock()
	b.access = nil
	b.store, b.table = store, table
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		if b.store == store {
			b.access = nil
			b.store = nil
			b.table = nil
			b.pending = nil
			b.draft = nil
		}
		b.mu.Unlock()
		unmount()
	}, nil
}
