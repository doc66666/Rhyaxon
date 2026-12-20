package memorysync

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	ProtocolVersion = 1
	MaxFetchBytes   = 8 << 20
	MaxClockSkew    = 5 * time.Minute

	ScopeUser    = "user"
	ScopeProject = "project"
	ScopeTask    = "task"
)

var (
	// ErrExpired marks a signed record that is no longer fresh at the caller's clock.
	ErrExpired = errors.New("memorysync: record expired")
	// ErrRevocationBehind means an index page belongs to a newer revocation
	// epoch than the receiver has applied. The batch must be applied first.
	ErrRevocationBehind = errors.New("memorysync: revocation watermark must be applied before index")
)

// Scope is a logical boundary only. The host decides whether a principal may
// access this scope; possession of a signed record does not grant access.
type Scope struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func (s Scope) Validate() error {
	switch s.Kind {
	case ScopeUser, ScopeProject, ScopeTask:
	default:
		return fmt.Errorf("%w: unsupported memory scope kind", c.ErrInvalid)
	}
	if err := validText("scope id", s.ID, 128); err != nil {
		return err
	}
	return nil
}

func validText(field, value string, maxRunes int) error {
	if value == "" || !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxRunes {
		return fmt.Errorf("%w: invalid %s", c.ErrInvalid, field)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: invalid %s", c.ErrInvalid, field)
		}
	}
	return nil
}

func validIdentifier(field, value string) error {
	if err := validText(field, value, 128); err != nil {
		return err
	}
	if strings.TrimSpace(value) != value || strings.ContainsAny(value, " \t\r\n/\\") {
		return fmt.Errorf("%w: invalid %s", c.ErrInvalid, field)
	}
	return nil
}

func validDigest(value string) error {
	if len(value) != sha256.Size*2 {
		return fmt.Errorf("%w: invalid sha256", c.ErrInvalid)
	}
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != sha256.Size || strings.ToLower(value) != value {
		return fmt.Errorf("%w: invalid sha256", c.ErrInvalid)
	}
	return nil
}

func digestHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// MemoryEntry is the minimal signed index record. It deliberately contains no
// body, embedding/vector, raw prompt, path or credential reference. Title and
// Tags are untrusted text used for relevance display only.
type MemoryEntry struct {
	ProtocolVersion int       `json:"protocolVersion"`
	MemoryID        string    `json:"memoryId"`
	SourceNode      string    `json:"sourceNode"`
	SourceSubject   string    `json:"sourceSubject"`
	Scope           Scope     `json:"scope"`
	Version         uint64    `json:"version"`
	Supersedes      uint64    `json:"supersedes,omitempty"`
	Title           string    `json:"title"`
	Tags            []string  `json:"tags,omitempty"`
	ContentType     string    `json:"contentType"`
	Bytes           int64     `json:"bytes"`
	Digest          string    `json:"digest"`
	IssuedAt        time.Time `json:"issuedAt"`
	ExpiresAt       time.Time `json:"expiresAt"`
}

func (m MemoryEntry) normalize() MemoryEntry {
	m.IssuedAt = m.IssuedAt.UTC()
	m.ExpiresAt = m.ExpiresAt.UTC()
	m.Tags = append([]string(nil), m.Tags...)
	return m
}

func (m MemoryEntry) Validate() error {
	if m.ProtocolVersion != ProtocolVersion {
		return fmt.Errorf("%w: unsupported memory entry version", c.ErrUnsupported)
	}
	if err := validIdentifier("memory id", m.MemoryID); err != nil {
		return err
	}
	if err := validText("source node", m.SourceNode, 128); err != nil {
		return err
	}
	if err := validText("source subject", m.SourceSubject, 128); err != nil {
		return err
	}
	if err := m.Scope.Validate(); err != nil {
		return err
	}
	if m.Version == 0 || m.Supersedes >= m.Version && m.Supersedes != 0 {
		return fmt.Errorf("%w: invalid memory version", c.ErrInvalid)
	}
	if err := validText("title", m.Title, 240); err != nil {
		return err
	}
	if len(m.Tags) > 24 {
		return fmt.Errorf("%w: too many memory tags", c.ErrInvalid)
	}
	for _, tag := range m.Tags {
		if err := validText("tag", tag, 64); err != nil {
			return err
		}
	}
	if err := validText("content type", m.ContentType, 64); err != nil {
		return err
	}
	if m.Bytes < 0 || m.Bytes > MaxFetchBytes {
		return fmt.Errorf("%w: invalid memory size", c.ErrInvalid)
	}
	if err := validDigest(m.Digest); err != nil {
		return err
	}
	if m.IssuedAt.IsZero() || m.ExpiresAt.IsZero() || !m.ExpiresAt.After(m.IssuedAt) {
		return fmt.Errorf("%w: invalid memory lifetime", c.ErrInvalid)
	}
	return nil
}

func (m MemoryEntry) ValidateAt(now time.Time) error {
	if err := m.Validate(); err != nil {
		return err
	}
	if !now.Before(m.ExpiresAt) {
		return ErrExpired
	}
	if m.IssuedAt.After(now.Add(MaxClockSkew)) {
		return fmt.Errorf("%w: memory entry is not valid yet", c.ErrInvalid)
	}
	return nil
}

func (m MemoryEntry) Clone() MemoryEntry { return m.normalize() }

// SignedIndexEntry is one independently verifiable minimal index record.
type SignedIndexEntry struct {
	Entry     MemoryEntry `json:"entry"`
	Signature []byte      `json:"signature"`
}

// Revocation is inclusive through ThroughVersion for one memory identity.
// Revoking a memory must not reuse its MemoryID at a lower/equal version.
type Revocation struct {
	MemoryID       string `json:"memoryId"`
	ThroughVersion uint64 `json:"throughVersion"`
}

// SignedRevocationBatch is a complete revocation snapshot for one source at
// Epoch, not a delta. A receiver may jump directly from any older known epoch
// to this snapshot; lower epochs are refused as rollback.
type SignedRevocationBatch struct {
	ProtocolVersion int          `json:"protocolVersion"`
	SourceNode      string       `json:"sourceNode"`
	SourceSubject   string       `json:"sourceSubject"`
	Epoch           uint64       `json:"epoch"`
	IssuedAt        time.Time    `json:"issuedAt"`
	Revoked         []Revocation `json:"revoked"`
	Signature       []byte       `json:"signature"`
}

func validateRevocations(revoked []Revocation) error {
	last := ""
	for _, r := range revoked {
		if err := validIdentifier("memory id", r.MemoryID); err != nil {
			return err
		}
		if r.ThroughVersion == 0 {
			return fmt.Errorf("%w: invalid revocation version", c.ErrInvalid)
		}
		if last != "" && r.MemoryID <= last {
			return fmt.Errorf("%w: revocations must be strictly sorted and unique by memory id", c.ErrInvalid)
		}
		last = r.MemoryID
	}
	return nil
}

func (b SignedRevocationBatch) Validate() error {
	if b.ProtocolVersion != ProtocolVersion {
		return fmt.Errorf("%w: unsupported revocation version", c.ErrUnsupported)
	}
	if err := validText("source node", b.SourceNode, 128); err != nil {
		return err
	}
	if err := validText("source subject", b.SourceSubject, 128); err != nil {
		return err
	}
	if b.Epoch == 0 {
		return fmt.Errorf("%w: revocation epoch must start at 1", c.ErrInvalid)
	}
	if b.IssuedAt.IsZero() {
		return fmt.Errorf("%w: missing revocation issue time", c.ErrInvalid)
	}
	if err := validateRevocations(b.Revoked); err != nil {
		return err
	}
	if len(b.Signature) != ed25519.SignatureSize {
		return fmt.Errorf("%w: invalid revocation signature", c.ErrInvalid)
	}
	return nil
}

// RevocationDigest returns a stable digest of the signed batch content. It is
// used to detect two different batches claiming the same source and epoch.
func RevocationDigest(b SignedRevocationBatch) string {
	sum := sha256.Sum256(revocationPreimage(b))
	return hex.EncodeToString(sum[:])
}

// IndexPage is an unsigned transport aggregation of signed entries. Every
// entry is verified independently; page metadata prevents accepting entries
// until the receiver has applied at least RevokeEpoch from SourceNode.
type IndexPage struct {
	ProtocolVersion int                `json:"protocolVersion"`
	SourceNode      string             `json:"sourceNode"`
	RevokeEpoch     uint64             `json:"revokeEpoch"`
	Entries         []SignedIndexEntry `json:"entries,omitempty"`
	Complete        bool               `json:"complete"`
	NextCursor      string             `json:"nextCursor,omitempty"`
}

func (p IndexPage) ValidateShape() error {
	if p.ProtocolVersion != ProtocolVersion {
		return fmt.Errorf("%w: unsupported index page version", c.ErrUnsupported)
	}
	if err := validText("source node", p.SourceNode, 128); err != nil {
		return err
	}
	if p.RevokeEpoch == 0 {
		return fmt.Errorf("%w: missing revocation epoch", c.ErrInvalid)
	}
	if !p.Complete && p.NextCursor == "" || p.Complete && p.NextCursor != "" {
		return fmt.Errorf("%w: invalid index pagination", c.ErrInvalid)
	}
	return nil
}

// ResyncRequest is sent after reconnect. KnownRevokeEpoch is the receiver's
// persisted watermark for SourceNode; WantedScopes is only a filter request
// and never grants access.
type ResyncRequest struct {
	ProtocolVersion  int     `json:"protocolVersion"`
	RequesterNode    string  `json:"requesterNode"`
	SourceNode       string  `json:"sourceNode"`
	KnownRevokeEpoch uint64  `json:"knownRevokeEpoch"`
	WantedScopes     []Scope `json:"wantedScopes,omitempty"`
}

func (r ResyncRequest) Validate() error {
	if r.ProtocolVersion != ProtocolVersion {
		return fmt.Errorf("%w: unsupported resync request", c.ErrUnsupported)
	}
	if err := validText("requester node", r.RequesterNode, 128); err != nil {
		return err
	}
	if err := validText("source node", r.SourceNode, 128); err != nil {
		return err
	}
	for _, s := range r.WantedScopes {
		if err := s.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// ResyncResponse carries revocations before index pages. A host must apply
// Revocation (when present) before applying Index. Index.RevokeEpoch must
// equal the source's current watermark.
type ResyncResponse struct {
	ProtocolVersion int                    `json:"protocolVersion"`
	SourceNode      string                 `json:"sourceNode"`
	RequesterNode   string                 `json:"requesterNode"`
	Revocation      *SignedRevocationBatch `json:"revocation,omitempty"`
	Index           IndexPage              `json:"index"`
}

// FetchRequest asks the source for the body of one exact version on demand.
// The source rechecks principal, scope, purpose, live grant, expiry and
// revocation; this message is not a grant or task.
type FetchRequest struct {
	ProtocolVersion  int       `json:"protocolVersion"`
	RequestID        string    `json:"requestId"`
	RequesterNode    string    `json:"requesterNode"`
	RequesterSubject string    `json:"requesterSubject"`
	SourceNode       string    `json:"sourceNode"`
	Scope            Scope     `json:"scope"`
	MemoryID         string    `json:"memoryId"`
	Version          uint64    `json:"version"`
	Purpose          string    `json:"purpose"`
	GrantRef         string    `json:"grantRef"`
	ExpiresAt        time.Time `json:"expiresAt"`
}

func (r FetchRequest) Validate() error {
	if r.ProtocolVersion != ProtocolVersion {
		return fmt.Errorf("%w: unsupported fetch request", c.ErrUnsupported)
	}
	if err := validIdentifier("request id", r.RequestID); err != nil {
		return err
	}
	if err := validText("requester node", r.RequesterNode, 128); err != nil {
		return err
	}
	if err := validText("requester subject", r.RequesterSubject, 128); err != nil {
		return err
	}
	if err := validText("source node", r.SourceNode, 128); err != nil {
		return err
	}
	if err := r.Scope.Validate(); err != nil {
		return err
	}
	if err := validIdentifier("memory id", r.MemoryID); err != nil {
		return err
	}
	if r.Version == 0 {
		return fmt.Errorf("%w: invalid memory version", c.ErrInvalid)
	}
	if err := validText("purpose", r.Purpose, 240); err != nil {
		return err
	}
	if err := validText("grant reference", r.GrantRef, 256); err != nil {
		return err
	}
	if r.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: missing fetch expiry", c.ErrInvalid)
	}
	return nil
}

func (r FetchRequest) ValidateAt(now time.Time) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if !now.Before(r.ExpiresAt) {
		return ErrExpired
	}
	return nil
}

// FetchResponse is signed by the source and bound to the exact requester,
// scope, memory version, digest and expiry. Verify only after the mesh peer
// certificate was pinned to the source's long-term Ed25519 key.
type FetchResponse struct {
	ProtocolVersion  int       `json:"protocolVersion"`
	RequestID        string    `json:"requestId"`
	RequesterNode    string    `json:"requesterNode"`
	RequesterSubject string    `json:"requesterSubject"`
	SourceNode       string    `json:"sourceNode"`
	SourceSubject    string    `json:"sourceSubject"`
	Scope            Scope     `json:"scope"`
	MemoryID         string    `json:"memoryId"`
	Version          uint64    `json:"version"`
	ContentType      string    `json:"contentType"`
	Data             []byte    `json:"data"`
	Digest           string    `json:"digest"`
	IssuedAt         time.Time `json:"issuedAt"`
	ExpiresAt        time.Time `json:"expiresAt"`
	Signature        []byte    `json:"signature"`
}

func (r FetchResponse) normalize() FetchResponse {
	r.IssuedAt = r.IssuedAt.UTC()
	r.ExpiresAt = r.ExpiresAt.UTC()
	r.Data = bytes.Clone(r.Data)
	r.Signature = bytes.Clone(r.Signature)
	return r
}

func (r FetchResponse) Validate(now time.Time) error {
	if r.ProtocolVersion != ProtocolVersion {
		return fmt.Errorf("%w: unsupported fetch response", c.ErrUnsupported)
	}
	if err := validIdentifier("request id", r.RequestID); err != nil {
		return err
	}
	if err := validText("requester node", r.RequesterNode, 128); err != nil {
		return err
	}
	if err := validText("requester subject", r.RequesterSubject, 128); err != nil {
		return err
	}
	if err := validText("source node", r.SourceNode, 128); err != nil {
		return err
	}
	if err := validText("source subject", r.SourceSubject, 128); err != nil {
		return err
	}
	if err := r.Scope.Validate(); err != nil {
		return err
	}
	if err := validIdentifier("memory id", r.MemoryID); err != nil {
		return err
	}
	if r.Version == 0 || len(r.Data) > MaxFetchBytes {
		return fmt.Errorf("%w: invalid fetched body", c.ErrInvalid)
	}
	if err := validText("content type", r.ContentType, 64); err != nil {
		return err
	}
	if err := validDigest(r.Digest); err != nil {
		return err
	}
	if digestHex(r.Data) != r.Digest {
		return fmt.Errorf("%w: fetched digest mismatch", c.ErrConflict)
	}
	if r.IssuedAt.IsZero() || r.ExpiresAt.IsZero() || !r.ExpiresAt.After(r.IssuedAt) || !now.Before(r.ExpiresAt) {
		return ErrExpired
	}
	if r.IssuedAt.After(now.Add(MaxClockSkew)) {
		return fmt.Errorf("%w: fetch response is not valid yet", c.ErrInvalid)
	}
	return nil
}

// MarshalIndentJSON is a deterministic helper for checked-in message samples.
func MarshalIndentJSON(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// SortedRevocations returns a canonical copy sorted by memory id.
func SortedRevocations(in []Revocation) []Revocation {
	out := append([]Revocation(nil), in...)
	sort.Slice(out, func(i, j int) bool { return out[i].MemoryID < out[j].MemoryID })
	return out
}
