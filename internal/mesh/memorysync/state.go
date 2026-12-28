package memorysync

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// SyncState is a draft receiver-side state machine for one pinned source
// device. It records the latest applied revocation watermark and the minimal
// signed index entries accepted from that source. It does not store bodies,
// decide authorization/scope access, rank memories or persist to disk; the
// host owns persistence and lifecycle.
type SyncState struct {
	sourceNode string
	sourceKey  ed25519.PublicKey

	epoch   uint64
	digest  string
	revoked map[string]uint64
	entries map[string]map[uint64]SignedIndexEntry
}

func NewSyncState(sourceNode string, sourceKey ed25519.PublicKey) (*SyncState, error) {
	if err := validText("source node", sourceNode, 128); err != nil {
		return nil, err
	}
	if len(sourceKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: invalid source key", c.ErrInvalid)
	}
	return &SyncState{
		sourceNode: sourceNode,
		sourceKey:  append(ed25519.PublicKey(nil), sourceKey...),
		revoked:    map[string]uint64{},
		entries:    map[string]map[uint64]SignedIndexEntry{},
	}, nil
}

// SourceNode returns the pinned source this state accepts records from.
func (s *SyncState) SourceNode() string { return s.sourceNode }

// RevokeEpoch returns the highest revocation epoch applied for the source.
func (s *SyncState) RevokeEpoch() uint64 { return s.epoch }

// RevocationDigest returns the digest of the applied revocation snapshot.
func (s *SyncState) RevocationDigest() string { return s.digest }

// IsRevoked reports whether version is at or below the source's signed
// revocation watermark for memoryID.
func (s *SyncState) IsRevoked(memoryID string, version uint64) bool {
	through, ok := s.revoked[memoryID]
	return ok && version <= through
}

// ApplyRevocation verifies and applies a complete revocation snapshot.
// Equal-epoch duplicates are idempotent only if content is identical; lower
// epochs and higher epochs that remove or shrink a previously revoked range
// are refused as rollback/equivocation.
func (s *SyncState) ApplyRevocation(batch SignedRevocationBatch, now time.Time) error {
	if err := VerifyRevocationBatch(batch, s.sourceKey, now); err != nil {
		return err
	}
	if batch.SourceNode != s.sourceNode {
		return fmt.Errorf("%w: revocation source mismatch", c.ErrDenied)
	}
	digest := RevocationDigest(batch)
	if batch.Epoch < s.epoch {
		return fmt.Errorf("%w: revocation epoch rolled back from %d to %d", c.ErrConflict, s.epoch, batch.Epoch)
	}
	if batch.Epoch == s.epoch {
		if digest == s.digest {
			return nil
		}
		return fmt.Errorf("%w: conflicting revocation snapshot for epoch %d", c.ErrConflict, batch.Epoch)
	}
	next := make(map[string]uint64, len(batch.Revoked))
	for _, item := range batch.Revoked {
		next[item.MemoryID] = item.ThroughVersion
	}
	// Revocation must be monotonic even across epochs: an authorized source
	// cannot make a previously revoked version current again by publishing a
	// higher epoch that omits or lowers the old tombstone.
	for memoryID, through := range s.revoked {
		if next[memoryID] < through {
			return fmt.Errorf("%w: revocation snapshot removed prior tombstone for %s", c.ErrConflict, memoryID)
		}
	}
	s.epoch = batch.Epoch
	s.digest = digest
	s.revoked = next
	return nil
}

// ApplyIndexPage verifies a page against the current revocation epoch. An
// index from a newer epoch is refused with ErrRevocationBehind; callers must
// apply the source's revocation batch first. An index from an older epoch is
// stale and refused. Invalid signatures/shape reject the whole page without
// partial mutation; expired or revoked entries are skipped. Duplicate
// (memoryId, version) entries are idempotent only when signatures match.
func (s *SyncState) ApplyIndexPage(page IndexPage, now time.Time) (int, error) {
	if err := page.ValidateShape(); err != nil {
		return 0, err
	}
	if page.SourceNode != s.sourceNode {
		return 0, fmt.Errorf("%w: index source mismatch", c.ErrDenied)
	}
	if page.RevokeEpoch > s.epoch {
		return 0, fmt.Errorf("%w: %w", ErrRevocationBehind, c.ErrConflict)
	}
	if page.RevokeEpoch < s.epoch {
		return 0, fmt.Errorf("%w: stale index revocation epoch %d", c.ErrConflict, page.RevokeEpoch)
	}
	type candidate struct {
		entry MemoryEntry
		sig   []byte
		key   string
	}
	var add []candidate
	seen := map[string]map[uint64][]byte{}
	for _, signed := range page.Entries {
		entry, err := VerifyIndexEntry(signed, s.sourceKey)
		if err != nil {
			return 0, err
		}
		if entry.SourceNode != s.sourceNode {
			return 0, fmt.Errorf("%w: entry source mismatch", c.ErrDenied)
		}
		if err := entry.ValidateAt(now); err != nil {
			if errors.Is(err, ErrExpired) {
				continue
			}
			return 0, err
		}
		if s.IsRevoked(entry.MemoryID, entry.Version) {
			continue
		}
		key := fmt.Sprintf("%s\x00%d", entry.MemoryID, entry.Version)
		if prior, ok := seen[entry.MemoryID][entry.Version]; ok {
			if !bytes.Equal(prior, signed.Signature) {
				return 0, fmt.Errorf("%w: conflicting duplicate index entry %s", c.ErrConflict, key)
			}
			continue
		}
		if existing, ok := s.entries[entry.MemoryID][entry.Version]; ok {
			if !bytes.Equal(existing.Signature, signed.Signature) {
				return 0, fmt.Errorf("%w: index entry %s was already signed with different content", c.ErrConflict, key)
			}
			continue
		}
		if seen[entry.MemoryID] == nil {
			seen[entry.MemoryID] = map[uint64][]byte{}
		}
		seen[entry.MemoryID][entry.Version] = bytes.Clone(signed.Signature)
		add = append(add, candidate{entry: entry, sig: bytes.Clone(signed.Signature), key: key})
	}
	for _, item := range add {
		if s.entries[item.entry.MemoryID] == nil {
			s.entries[item.entry.MemoryID] = map[uint64]SignedIndexEntry{}
		}
		s.entries[item.entry.MemoryID][item.entry.Version] = SignedIndexEntry{Entry: item.entry, Signature: item.sig}
	}
	return len(add), nil
}

// ApplyResync is the prescribed reconnect order: revocations first, then the
// index page(s). Calling ApplyIndexPage directly before this step returns
// ErrRevocationBehind when the source moved to a newer epoch.
func (s *SyncState) ApplyResync(resp ResyncResponse, now time.Time) (int, error) {
	if resp.ProtocolVersion != ProtocolVersion {
		return 0, fmt.Errorf("%w: unsupported resync response", c.ErrUnsupported)
	}
	if resp.SourceNode != s.sourceNode {
		return 0, fmt.Errorf("%w: resync source mismatch", c.ErrDenied)
	}
	if resp.Revocation != nil {
		if err := s.ApplyRevocation(*resp.Revocation, now); err != nil {
			return 0, err
		}
	}
	return s.ApplyIndexPage(resp.Index, now)
}

// Entry returns a defensive copy of an accepted signed index record.
func (s *SyncState) Entry(memoryID string, version uint64) (SignedIndexEntry, bool) {
	if s.IsRevoked(memoryID, version) {
		return SignedIndexEntry{}, false
	}
	byVersion, ok := s.entries[memoryID]
	if !ok {
		return SignedIndexEntry{}, false
	}
	entry, ok := byVersion[version]
	if !ok {
		return SignedIndexEntry{}, false
	}
	entry.Entry = entry.Entry.Clone()
	entry.Signature = bytes.Clone(entry.Signature)
	return entry, true
}
