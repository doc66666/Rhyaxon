package memorysync

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	indexDomain         = "rhyaxon/memorysync/index/v1\x00"
	revocationDomain    = "rhyaxon/memorysync/revocation/v1\x00"
	fetchResponseDomain = "rhyaxon/memorysync/fetch-response/v1\x00"
)

func putU32(buf *bytes.Buffer, n uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], n)
	buf.Write(b[:])
}

func putU64(buf *bytes.Buffer, n uint64) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], n)
	buf.Write(b[:])
}

func putBytes(buf *bytes.Buffer, b []byte) {
	putU32(buf, uint32(len(b)))
	buf.Write(b)
}

func putString(buf *bytes.Buffer, s string) { putBytes(buf, []byte(s)) }

func putTime(buf *bytes.Buffer, t time.Time) { putU64(buf, uint64(t.UTC().UnixMilli())) }

func putScope(buf *bytes.Buffer, s Scope) {
	putString(buf, s.Kind)
	putString(buf, s.ID)
}

func indexPreimage(m MemoryEntry) []byte {
	m = m.normalize()
	var buf bytes.Buffer
	buf.WriteString(indexDomain)
	putU32(&buf, uint32(m.ProtocolVersion))
	putString(&buf, m.MemoryID)
	putString(&buf, m.SourceNode)
	putString(&buf, m.SourceSubject)
	putScope(&buf, m.Scope)
	putU64(&buf, m.Version)
	putU64(&buf, m.Supersedes)
	putString(&buf, m.Title)
	putU32(&buf, uint32(len(m.Tags)))
	for _, tag := range m.Tags {
		putString(&buf, tag)
	}
	putString(&buf, m.ContentType)
	putU64(&buf, uint64(m.Bytes))
	putString(&buf, m.Digest)
	putTime(&buf, m.IssuedAt)
	putTime(&buf, m.ExpiresAt)
	return buf.Bytes()
}

// SignIndexEntry validates and signs one minimal index record with the source
// device's long-term Ed25519 key. It does not assert that the source is
// authorized for the scope; the host filters authorized scopes separately.
func SignIndexEntry(priv ed25519.PrivateKey, entry MemoryEntry) (SignedIndexEntry, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return SignedIndexEntry{}, fmt.Errorf("%w: invalid signing key", c.ErrInvalid)
	}
	entry = entry.normalize()
	if entry.ProtocolVersion == 0 {
		entry.ProtocolVersion = ProtocolVersion
	}
	if err := entry.Validate(); err != nil {
		return SignedIndexEntry{}, err
	}
	sig := ed25519.Sign(priv, indexPreimage(entry))
	return SignedIndexEntry{Entry: entry, Signature: sig}, nil
}

// VerifyIndexEntry checks shape and signature only. Freshness and revocation
// checks are performed by SyncState when applying a page.
func VerifyIndexEntry(signed SignedIndexEntry, pub ed25519.PublicKey) (MemoryEntry, error) {
	if len(pub) != ed25519.PublicKeySize {
		return MemoryEntry{}, fmt.Errorf("%w: invalid source key", c.ErrInvalid)
	}
	entry := signed.Entry.normalize()
	if err := entry.Validate(); err != nil {
		return MemoryEntry{}, err
	}
	if len(signed.Signature) != ed25519.SignatureSize || !ed25519.Verify(pub, indexPreimage(entry), signed.Signature) {
		return MemoryEntry{}, fmt.Errorf("%w: invalid memory index signature", c.ErrDenied)
	}
	return entry, nil
}

func revocationPreimage(b SignedRevocationBatch) []byte {
	var buf bytes.Buffer
	buf.WriteString(revocationDomain)
	putU32(&buf, uint32(b.ProtocolVersion))
	putString(&buf, b.SourceNode)
	putString(&buf, b.SourceSubject)
	putU64(&buf, b.Epoch)
	putTime(&buf, b.IssuedAt)
	putU32(&buf, uint32(len(b.Revoked)))
	for _, r := range b.Revoked {
		putString(&buf, r.MemoryID)
		putU64(&buf, r.ThroughVersion)
	}
	return buf.Bytes()
}

// SignRevocationBatch signs a complete revocation snapshot. Revoked must be
// strictly sorted by memory id; use SortedRevocations to canonicalize before
// calling. Epoch starts at 1 and must increase on every source-side change.
func SignRevocationBatch(priv ed25519.PrivateKey, batch SignedRevocationBatch) (SignedRevocationBatch, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return SignedRevocationBatch{}, fmt.Errorf("%w: invalid signing key", c.ErrInvalid)
	}
	if batch.ProtocolVersion == 0 {
		batch.ProtocolVersion = ProtocolVersion
	}
	batch.IssuedAt = batch.IssuedAt.UTC()
	batch.Revoked = append([]Revocation(nil), batch.Revoked...)
	batch.Signature = nil
	if err := validateRevocations(batch.Revoked); err != nil {
		return SignedRevocationBatch{}, err
	}
	batch.Signature = ed25519.Sign(priv, revocationPreimage(batch))
	if err := batch.Validate(); err != nil {
		return SignedRevocationBatch{}, err
	}
	return batch, nil
}

// VerifyRevocationBatch checks structure, signature and issue clock. A
// revocation never expires; rollback protection belongs to SyncState.
func VerifyRevocationBatch(batch SignedRevocationBatch, pub ed25519.PublicKey, now time.Time) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid source key", c.ErrInvalid)
	}
	if err := batch.Validate(); err != nil {
		return err
	}
	if batch.IssuedAt.After(now.Add(MaxClockSkew)) {
		return fmt.Errorf("%w: revocation batch is not valid yet", c.ErrInvalid)
	}
	if !ed25519.Verify(pub, revocationPreimage(batch), batch.Signature) {
		return fmt.Errorf("%w: invalid revocation signature", c.ErrDenied)
	}
	return nil
}

func fetchResponsePreimage(r FetchResponse) []byte {
	var buf bytes.Buffer
	buf.WriteString(fetchResponseDomain)
	putU32(&buf, uint32(r.ProtocolVersion))
	putString(&buf, r.RequestID)
	putString(&buf, r.RequesterNode)
	putString(&buf, r.RequesterSubject)
	putString(&buf, r.SourceNode)
	putString(&buf, r.SourceSubject)
	putScope(&buf, r.Scope)
	putString(&buf, r.MemoryID)
	putU64(&buf, r.Version)
	putString(&buf, r.ContentType)
	putString(&buf, r.Digest)
	sum := sha256.Sum256(r.Data)
	putBytes(&buf, sum[:])
	putTime(&buf, r.IssuedAt)
	putTime(&buf, r.ExpiresAt)
	return buf.Bytes()
}

// SignFetchResponse fills Digest from Data and signs the response. The
// response's IssuedAt/ExpiresAt must already be set by the source; ExpiresAt
// should not outlive the request's expiry.
func SignFetchResponse(priv ed25519.PrivateKey, resp FetchResponse) (FetchResponse, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return FetchResponse{}, fmt.Errorf("%w: invalid signing key", c.ErrInvalid)
	}
	resp = resp.normalize()
	if resp.ProtocolVersion == 0 {
		resp.ProtocolVersion = ProtocolVersion
	}
	resp.Digest = digestHex(resp.Data)
	resp.Signature = nil
	if err := resp.Validate(resp.IssuedAt); err != nil {
		return FetchResponse{}, err
	}
	resp.Signature = ed25519.Sign(priv, fetchResponsePreimage(resp))
	return resp, nil
}

// VerifyFetchResponse verifies the source signature, binding to the request
// (requester, source, scope, memory version, request id) and freshness. The
// caller must pass a pinned source public key from the authenticated mesh
// peer; failing this check means "missing/pending", never use stale content.
func VerifyFetchResponse(resp FetchResponse, pub ed25519.PublicKey, req FetchRequest, now time.Time) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid source key", c.ErrInvalid)
	}
	if err := req.Validate(); err != nil {
		return err
	}
	resp = resp.normalize()
	if err := resp.Validate(now); err != nil {
		return err
	}
	if resp.RequestID != req.RequestID || resp.RequesterNode != req.RequesterNode ||
		resp.RequesterSubject != req.RequesterSubject || resp.SourceNode != req.SourceNode ||
		resp.Scope != req.Scope || resp.MemoryID != req.MemoryID || resp.Version != req.Version {
		return fmt.Errorf("%w: fetch response does not match request", c.ErrConflict)
	}
	if resp.ExpiresAt.After(req.ExpiresAt) {
		return fmt.Errorf("%w: fetch response outlives request", c.ErrDenied)
	}
	if len(resp.Signature) != ed25519.SignatureSize || !ed25519.Verify(pub, fetchResponsePreimage(resp), resp.Signature) {
		return fmt.Errorf("%w: invalid fetch response signature", c.ErrDenied)
	}
	return nil
}
