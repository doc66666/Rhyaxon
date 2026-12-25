package learning

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

// Store holds one collection's indexed revisions. It is safe for concurrent
// use. Persistence, licensing and event projection belong to the host (role 4);
// the manifest is deterministic and can be rebuilt by re-indexing local files.
type Store struct {
	cfg Config

	mu          sync.RWMutex
	revs        map[string]*Revision
	current     map[string]string // document id -> active revision id
	removedData map[string]dataIdentity
}

// A CSV Selection only names the revision. Retain its identity, not its
// contents, while removed. Guide citations already carry their own digest.
type dataIdentity struct{ document, digest string }

var _ contracts.Draft = (*Store)(nil)

// NewStore creates an empty collection. An invalid Config disables operations
// with contracts.ErrDisabled.
func NewStore(cfg Config) *Store {
	return &Store{cfg: cfg, revs: make(map[string]*Revision), current: make(map[string]string), removedData: make(map[string]dataIdentity)}
}

// Collection returns the configured collection identifier.
func (s *Store) Collection() string { return s.cfg.ID }

// authorize checks the host-supplied principal. The node and task are checked
// by the caller (ReadCatalog or host); this module enforces subject and view.
func (s *Store) authorize(p contracts.Principal) error {
	if s == nil || s.cfg.ID == "" || s.cfg.Owner == "" {
		return contracts.ErrDisabled
	}
	if p.Subject == "" || p.Subject != s.cfg.Owner || p.Audience != Audience {
		return contracts.ErrDenied
	}
	return nil
}

// Index imports one local file as an immutable revision. Only files the user
// explicitly passes are read. A new revision ID becomes the active version
// when MakeCurrent is set; the previous active revision is kept as archived.
// Reusing an existing revision ID returns contracts.ErrConflict. Within this
// Store, removed CSV revisions can only be restored with the same document and bytes.
func (s *Store) Index(ctx context.Context, p contracts.Principal, spec IndexSpec) (Revision, error) {
	if err := ctx.Err(); err != nil {
		return Revision{}, err
	}
	if err := s.authorize(p); err != nil {
		return Revision{}, err
	}
	docID := strings.TrimSpace(spec.DocID)
	revID := strings.TrimSpace(spec.Revision)
	if docID == "" || revID == "" || strings.Contains(revID, "/") {
		return Revision{}, contracts.ErrInvalid
	}
	if spec.Path == "" && spec.Content == nil {
		return Revision{}, contracts.ErrInvalid
	}
	if spec.SamplingIntervalSeconds < 0 {
		return Revision{}, contracts.ErrInvalid
	}

	data := spec.Content
	source := ""
	if data == nil {
		raw, err := os.ReadFile(spec.Path)
		if err != nil {
			return Revision{}, contracts.ErrNotFound
		}
		data = raw
		source = filepath.Base(spec.Path)
	} else if spec.Path != "" {
		source = filepath.Base(spec.Path)
	}
	if !utf8.Valid(data) {
		return Revision{}, contracts.ErrInvalid
	}

	kind := spec.Kind
	if kind == "" {
		switch strings.ToLower(filepath.Ext(spec.Path)) {
		case ".md", ".markdown", ".txt":
			kind = KindGuide
		case ".csv":
			kind = KindData
		default:
			return Revision{}, contracts.ErrUnsupported
		}
	}
	if kind != KindGuide && kind != KindData {
		return Revision{}, contracts.ErrUnsupported
	}

	sum := sha256.Sum256(data)
	rev := &Revision{
		ID:                      revID,
		DocID:                   docID,
		Kind:                    kind,
		State:                   StateArchived,
		SHA256:                  hex.EncodeToString(sum[:]),
		Bytes:                   int64(len(data)),
		Source:                  source,
		Visibility:              VisibilityOwner,
		LocalOnly:               make(map[string]bool),
		SamplingIntervalSeconds: spec.SamplingIntervalSeconds,
	}
	switch kind {
	case KindGuide:
		rev.Sections = parseGuide(data)
	case KindData:
		table, err := parseTable(data)
		if err != nil {
			return Revision{}, err
		}
		rev.Table = table
		for _, col := range spec.LocalOnlyColumns {
			col = strings.TrimSpace(col)
			if col == "" {
				continue
			}
			if _, ok := table.colIndex[col]; !ok {
				return Revision{}, contracts.ErrInvalid
			}
			rev.LocalOnly[col] = true
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.revs[rev.ID]; exists {
		return Revision{}, contracts.ErrConflict
	}
	if old, ok := s.removedData[rev.ID]; ok {
		if rev.Kind != KindData || old.document != rev.DocID || old.digest != rev.SHA256 {
			return Revision{}, contracts.ErrConflict
		}
		delete(s.removedData, rev.ID)
	}
	s.revs[rev.ID] = rev
	if spec.MakeCurrent {
		s.setCurrentLocked(rev.DocID, rev.ID)
	}
	return cloneRevision(rev), nil
}

// SetCurrent explicitly selects the active revision of a document. The user
// chooses the active version; modification time is never consulted.
func (s *Store) SetCurrent(ctx context.Context, p contracts.Principal, docID, revID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.authorize(p); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rev, ok := s.revs[revID]
	if !ok || rev.DocID != docID {
		return contracts.ErrNotFound
	}
	s.setCurrentLocked(docID, revID)
	return nil
}

func (s *Store) setCurrentLocked(docID, revID string) {
	for _, rev := range s.revs {
		if rev.DocID == docID && rev.State == StateCurrent {
			rev.State = StateArchived
		}
	}
	if rev, ok := s.revs[revID]; ok {
		rev.State = StateCurrent
	}
	s.current[docID] = revID
}

// Remove revokes one revision from the local index. Accessing it afterwards
// fails with contracts.ErrNotFound; if it was active, the document has no
// active version until the user selects one explicitly.
func (s *Store) Remove(ctx context.Context, p contracts.Principal, revID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.authorize(p); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rev, ok := s.revs[revID]
	if !ok {
		return contracts.ErrNotFound
	}
	if rev.Kind == KindData {
		s.removedData[rev.ID] = dataIdentity{document: rev.DocID, digest: rev.SHA256}
	}
	delete(s.revs, rev.ID)
	if s.current[rev.DocID] == rev.ID {
		delete(s.current, rev.DocID)
	}
	return nil
}

// Manifest returns the owner-visible, deterministically ordered revision list.
// It never exposes full source paths.
func (s *Store) Manifest(ctx context.Context, p contracts.Principal) (Manifest, error) {
	if err := ctx.Err(); err != nil {
		return Manifest{}, err
	}
	if err := s.authorize(p); err != nil {
		return Manifest{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	m := Manifest{Collection: s.cfg.ID, Owner: s.cfg.Owner, Current: make(map[string]string), Revisions: []RevisionInfo{}}
	for doc, rev := range s.current {
		m.Current[doc] = rev
	}
	ids := make([]string, 0, len(s.revs))
	for id := range s.revs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		rev := s.revs[id]
		info := RevisionInfo{
			ID:                      rev.ID,
			DocID:                   rev.DocID,
			Kind:                    rev.Kind,
			State:                   rev.State,
			Visibility:              rev.Visibility,
			Source:                  rev.Source,
			SHA256:                  rev.SHA256,
			Bytes:                   rev.Bytes,
			SamplingIntervalSeconds: rev.SamplingIntervalSeconds,
		}
		for _, sec := range rev.Sections {
			info.Sections = append(info.Sections, sec.Location)
		}
		if rev.Table != nil {
			info.Columns = append([]string(nil), rev.Table.Columns...)
			info.Rows = len(rev.Table.Rows)
			for col := range rev.LocalOnly {
				info.LocalOnlyColumns = append(info.LocalOnlyColumns, col)
			}
			sort.Strings(info.LocalOnlyColumns)
		}
		m.Revisions = append(m.Revisions, info)
	}
	return m, nil
}

// cloneRevision returns an independent copy: sections, local-only flags and
// the parsed table (columns, rows, values and lookup indexes) are all copied,
// so editing a preview returned by Index can never mutate stored revisions.
func cloneRevision(rev *Revision) Revision {
	out := *rev
	out.Sections = append([]Section(nil), rev.Sections...)
	out.LocalOnly = make(map[string]bool, len(rev.LocalOnly))
	for k, v := range rev.LocalOnly {
		out.LocalOnly[k] = v
	}
	out.Table = cloneTable(rev.Table)
	return out
}

// cloneTable deep-copies a CSV table, including nested row values and indexes.
func cloneTable(src *Table) *Table {
	if src == nil {
		return nil
	}
	out := &Table{
		Columns:  append([]string(nil), src.Columns...),
		Rows:     make([]Row, len(src.Rows)),
		IDColumn: src.IDColumn,
		idIndex:  make(map[string]int, len(src.idIndex)),
		colIndex: make(map[string]int, len(src.colIndex)),
	}
	for i, row := range src.Rows {
		out.Rows[i] = Row{ID: row.ID, Values: append([]string(nil), row.Values...)}
	}
	for k, v := range src.idIndex {
		out.idIndex[k] = v
	}
	for k, v := range src.colIndex {
		out.colIndex[k] = v
	}
	return out
}
