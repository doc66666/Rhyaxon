package memorysync

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

var sampleNow = time.Date(2027, 1, 7, 8, 0, 0, 0, time.UTC)

func sampleKey(label string) (ed25519.PublicKey, ed25519.PrivateKey) {
	sum := sha256.Sum256([]byte("rhyaxon/memorysync/sample/" + label + "/v1"))
	priv := ed25519.NewKeyFromSeed(sum[:])
	return priv.Public().(ed25519.PublicKey), priv
}

func loadFixture[T any](t *testing.T, name string) T {
	t.Helper()
	var out T
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return out
}

func TestFixtureSignaturesAndMinimalIndexBoundary(t *testing.T) {
	sourcePub, sourcePriv := sampleKey("source")
	requesterPub, _ := sampleKey("requester")
	if len(sourcePriv) != ed25519.PrivateKeySize || bytes.Equal(sourcePub, requesterPub) {
		t.Fatal("bad synthetic keys")
	}
	req := loadFixture[ResyncRequest](t, "resync-request.json")
	if err := req.Validate(); err != nil {
		t.Fatalf("resync request: %v", err)
	}
	page := loadFixture[ResyncResponse](t, "resync-response.json")
	if err := page.Index.ValidateShape(); err != nil {
		t.Fatal(err)
	}
	if page.Revocation == nil || page.Index.RevokeEpoch != 2 {
		t.Fatalf("sample must carry epoch 2 revocation and matching index")
	}
	if err := VerifyRevocationBatch(*page.Revocation, sourcePub, sampleNow); err != nil {
		t.Fatalf("sample revocation: %v", err)
	}
	if err := VerifyRevocationBatch(*page.Revocation, requesterPub, sampleNow); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("wrong key accepted revocation: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join("testdata", "resync-response.json"))
	if strings.Contains(string(raw), "LOCAL_ONLY_") || strings.Contains(string(raw), "sample memory body") {
		t.Fatal("signed index sample contains body/private material")
	}
	seen := 0
	for _, entry := range page.Index.Entries {
		got, err := VerifyIndexEntry(entry, sourcePub)
		if err != nil {
			t.Fatalf("entry %s: %v", entry.Entry.MemoryID, err)
		}
		if err := got.ValidateAt(sampleNow); err != nil && !errors.Is(err, ErrExpired) {
			t.Fatalf("entry validation: %v", err)
		}
		seen++
	}
	if seen != 4 {
		t.Fatalf("sample entries = %d, want 4", seen)
	}
	// Every signature is over the index record, not over a mutable JSON blob.
	entry := page.Index.Entries[0]
	changed := entry
	changed.Entry.Title += " (tampered)"
	if _, err := VerifyIndexEntry(changed, sourcePub); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("tampered title error = %v, want ErrDenied", err)
	}
	changed = entry
	changed.Signature = append([]byte(nil), entry.Signature...)
	changed.Signature[0] ^= 1
	if _, err := VerifyIndexEntry(changed, sourcePub); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("tampered signature error = %v, want ErrDenied", err)
	}
	if _, err := VerifyIndexEntry(entry, requesterPub); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("wrong signer error = %v, want ErrDenied", err)
	}
	if err := entry.Entry.ValidateAt(sampleNow.Add(25 * time.Hour)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired entry error = %v, want ErrExpired", err)
	}
}

func TestReconnectAppliesRevocationsBeforeIndex(t *testing.T) {
	sourcePub, _ := sampleKey("source")
	resp := loadFixture[ResyncResponse](t, "resync-response.json")
	state, err := NewSyncState("A/workstation", sourcePub)
	if err != nil {
		t.Fatal(err)
	}
	// The index belongs to epoch 2. A fresh receiver cannot accept it first.
	if n, err := state.ApplyIndexPage(resp.Index, sampleNow); n != 0 || !errors.Is(err, ErrRevocationBehind) || !errors.Is(err, c.ErrConflict) {
		t.Fatalf("index before revocation = n:%d err:%v", n, err)
	}
	if state.RevokeEpoch() != 0 {
		t.Fatal("rejected page changed watermark")
	}
	// Prescribed reconnect order: apply revocation snapshot first, then index.
	accepted, err := state.ApplyResync(resp, sampleNow)
	if err != nil || accepted != 2 {
		t.Fatalf("ApplyResync = %d, %v, want two current entries", accepted, err)
	}
	if state.RevokeEpoch() != 2 || state.RevocationDigest() == "" {
		t.Fatalf("watermark not advanced: epoch=%d digest=%q", state.RevokeEpoch(), state.RevocationDigest())
	}
	for _, tc := range []struct {
		id      string
		version uint64
		want    bool
	}{
		{"mem-old", 1, true},
		{"mem-retired", 1, true},
		{"mem-001", 1, false},
	} {
		if got := state.IsRevoked(tc.id, tc.version); got != tc.want {
			t.Errorf("IsRevoked(%s,%d) = %v, want %v", tc.id, tc.version, got, tc.want)
		}
	}
	for _, id := range []string{"mem-001", "mem-002"} {
		entry, ok := state.Entry(id, 1)
		if !ok || entry.Entry.ExpiresAt.IsZero() {
			t.Fatalf("missing accepted %s", id)
		}
		// Defensive copy: mutating the returned value cannot alter state.
		entry.Entry.Title = "mutated"
		if again, _ := state.Entry(id, 1); again.Entry.Title == "mutated" {
			t.Fatal("Entry returned internal storage")
		}
	}
	for _, id := range []string{"mem-old", "mem-retired", "mem-expired"} {
		if _, ok := state.Entry(id, 1); ok {
			t.Fatalf("revoked/expired entry %s was accepted", id)
		}
	}
	// Same epoch/order is idempotent: no new entries are counted.
	if again, err := state.ApplyResync(resp, sampleNow); err != nil || again != 0 {
		t.Fatalf("idempotent resync = %d, %v", again, err)
	}
	if state.RevokeEpoch() != 2 {
		t.Fatal("idempotent resync changed epoch")
	}
}

func TestRevocationRollbackEquivocationAndMonotonicity(t *testing.T) {
	sourcePub, sourcePriv := sampleKey("source")
	state, _ := NewSyncState("A/workstation", sourcePub)
	epoch1 := loadFixture[SignedRevocationBatch](t, "revocation-epoch1.json")
	epoch2 := loadFixture[SignedRevocationBatch](t, "revocation-epoch2.json")
	if err := state.ApplyRevocation(epoch1, sampleNow); err != nil {
		t.Fatalf("epoch1: %v", err)
	}
	if !state.IsRevoked("mem-retired", 1) || state.IsRevoked("mem-old", 1) {
		t.Fatal("epoch1 revocation set is wrong")
	}
	if err := state.ApplyRevocation(epoch2, sampleNow); err != nil {
		t.Fatalf("epoch2: %v", err)
	}
	if !state.IsRevoked("mem-old", 1) || !state.IsRevoked("mem-retired", 1) {
		t.Fatal("epoch2 snapshot lost a tombstone")
	}
	// Rollback to epoch1 is refused.
	if err := state.ApplyRevocation(epoch1, sampleNow); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("rollback error = %v, want ErrConflict", err)
	}
	// Same epoch with different complete content (new tombstone) is equivocation.
	equiv := SignedRevocationBatch{
		ProtocolVersion: ProtocolVersion,
		SourceNode:      "A/workstation",
		SourceSubject:   "A",
		Epoch:           2,
		IssuedAt:        sampleNow,
		Revoked: SortedRevocations([]Revocation{
			{MemoryID: "mem-extra", ThroughVersion: 1},
			{MemoryID: "mem-old", ThroughVersion: 1},
			{MemoryID: "mem-retired", ThroughVersion: 1},
		}),
	}
	signedEquiv, err := SignRevocationBatch(sourcePriv, equiv)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.ApplyRevocation(signedEquiv, sampleNow); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("equivocation error = %v, want ErrConflict", err)
	}
	// A higher epoch that drops or lowers an old tombstone is also refused.
	shrink := SignedRevocationBatch{
		ProtocolVersion: ProtocolVersion,
		SourceNode:      "A/workstation",
		SourceSubject:   "A",
		Epoch:           3,
		IssuedAt:        sampleNow,
		Revoked:         []Revocation{{MemoryID: "mem-old", ThroughVersion: 1}},
	}
	signedShrink, err := SignRevocationBatch(sourcePriv, shrink)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.ApplyRevocation(signedShrink, sampleNow); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("non-monotonic epoch error = %v, want ErrConflict", err)
	}
	// A higher epoch carrying all old tombstones plus a new one is accepted.
	next := SignedRevocationBatch{
		ProtocolVersion: ProtocolVersion,
		SourceNode:      "A/workstation",
		SourceSubject:   "A",
		Epoch:           3,
		IssuedAt:        sampleNow,
		Revoked: SortedRevocations([]Revocation{
			{MemoryID: "mem-extra", ThroughVersion: 1},
			{MemoryID: "mem-old", ThroughVersion: 1},
			{MemoryID: "mem-retired", ThroughVersion: 1},
		}),
	}
	signedNext, err := SignRevocationBatch(sourcePriv, next)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.ApplyRevocation(signedNext, sampleNow); err != nil || state.RevokeEpoch() != 3 {
		t.Fatalf("valid epoch3: epoch=%d err=%v", state.RevokeEpoch(), err)
	}
	// Same epoch and identical content is idempotent.
	if err := state.ApplyRevocation(signedNext, sampleNow); err != nil {
		t.Fatalf("idempotent epoch3: %v", err)
	}
	// Unsorted snapshots cannot be signed; tampered signatures are denied; a
	// batch issued too far in the future is refused.
	if _, err := SignRevocationBatch(sourcePriv, SignedRevocationBatch{SourceNode: "A/workstation", SourceSubject: "A", Epoch: 4, IssuedAt: sampleNow, Revoked: []Revocation{{MemoryID: "z", ThroughVersion: 1}, {MemoryID: "a", ThroughVersion: 1}}}); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("unsorted sign error = %v", err)
	}
	tampered := signedNext
	tampered.Signature = append([]byte(nil), signedNext.Signature...)
	tampered.Signature[0] ^= 1
	if err := VerifyRevocationBatch(tampered, sourcePub, sampleNow); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("tampered revocation error = %v", err)
	}
	if err := VerifyRevocationBatch(signedNext, sourcePub, sampleNow.Add(-10*time.Minute)); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("future revocation error = %v", err)
	}
}

func TestIndexPageAtomicityReplayAndFreshness(t *testing.T) {
	sourcePub, sourcePriv := sampleKey("source")
	state, _ := NewSyncState("A/workstation", sourcePub)
	epoch2 := loadFixture[SignedRevocationBatch](t, "revocation-epoch2.json")
	if err := state.ApplyRevocation(epoch2, sampleNow); err != nil {
		t.Fatal(err)
	}
	newEntry := func(memoryID, title, body string) SignedIndexEntry {
		t.Helper()
		data := []byte(body)
		entry, err := SignIndexEntry(sourcePriv, MemoryEntry{
			MemoryID: memoryID, SourceNode: "A/workstation", SourceSubject: "A",
			Scope: Scope{Kind: ScopeUser, ID: "A"}, Version: 1, Title: title,
			Tags: []string{"lab-07"}, ContentType: "text/markdown",
			Bytes: int64(len(data)), Digest: digestHex(data),
			IssuedAt: sampleNow.Add(-time.Minute), ExpiresAt: sampleNow.Add(time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	base := IndexPage{ProtocolVersion: ProtocolVersion, SourceNode: "A/workstation", RevokeEpoch: 2, Complete: true}
	page := base
	page.Entries = []SignedIndexEntry{newEntry("mem-010", "first", "a"), newEntry("mem-011", "second", "b")}
	if n, err := state.ApplyIndexPage(page, sampleNow); err != nil || n != 2 {
		t.Fatalf("valid page = %d, %v", n, err)
	}
	// Replaying the same page adds nothing.
	if n, err := state.ApplyIndexPage(page, sampleNow); err != nil || n != 0 {
		t.Fatalf("replay page = %d, %v", n, err)
	}
	// A conflicting entry for the same id/version after a valid new entry
	// rejects the whole page without committing the first candidate.
	conflict := newEntry("mem-010", "changed title", "a")
	fresh := newEntry("mem-012", "new", "c")
	badPage := base
	badPage.Entries = []SignedIndexEntry{fresh, conflict}
	if n, err := state.ApplyIndexPage(badPage, sampleNow); n != 0 || !errors.Is(err, c.ErrConflict) {
		t.Fatalf("conflicting page = %d, %v", n, err)
	}
	if _, ok := state.Entry("mem-012", 1); ok {
		t.Fatal("page committed a candidate before rejecting conflict")
	}
	// Bad signature anywhere rejects the whole page atomically.
	badSig := fresh
	badSig.Signature = append([]byte(nil), fresh.Signature...)
	badSig.Signature[0] ^= 1
	badPage = base
	badPage.Entries = []SignedIndexEntry{newEntry("mem-013", "before bad", "d"), badSig}
	if n, err := state.ApplyIndexPage(badPage, sampleNow); n != 0 || !errors.Is(err, c.ErrDenied) {
		t.Fatalf("bad signature page = %d, %v", n, err)
	}
	if _, ok := state.Entry("mem-013", 1); ok {
		t.Fatal("bad signature page partially committed")
	}
	// Newer epoch must be revoked first; older epoch is stale.
	newer := base
	newer.RevokeEpoch = 3
	if _, err := state.ApplyIndexPage(newer, sampleNow); !errors.Is(err, ErrRevocationBehind) {
		t.Fatalf("newer epoch error = %v", err)
	}
	older := base
	older.RevokeEpoch = 1
	if _, err := state.ApplyIndexPage(older, sampleNow); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("older epoch error = %v", err)
	}
	// An entry claiming another source node is rejected even with a valid
	// signature from the source key.
	foreign := newEntry("mem-foreign", "foreign", "e")
	foreign.Entry.SourceNode = "C/other"
	foreign, err := SignIndexEntry(sourcePriv, foreign.Entry)
	if err != nil {
		t.Fatal(err)
	}
	foreignPage := base
	foreignPage.Entries = []SignedIndexEntry{foreign}
	if _, err := state.ApplyIndexPage(foreignPage, sampleNow); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("foreign source error = %v", err)
	}
	// Pagination shape and protocol version are validated.
	badPagination := base
	badPagination.Complete = false
	if _, err := state.ApplyIndexPage(badPagination, sampleNow); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("bad pagination error = %v", err)
	}
	badVersion := base
	badVersion.ProtocolVersion = 2
	if _, err := state.ApplyIndexPage(badVersion, sampleNow); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("bad page version error = %v", err)
	}
}

func TestOnDemandFetchBoundToRequestDigestAndFreshness(t *testing.T) {
	sourcePub, sourcePriv := sampleKey("source")
	otherPub, _ := sampleKey("requester")
	req := loadFixture[FetchRequest](t, "fetch-request.json")
	if err := req.ValidateAt(sampleNow); err != nil {
		t.Fatalf("fetch request: %v", err)
	}
	resp := loadFixture[FetchResponse](t, "fetch-response.json")
	if err := VerifyFetchResponse(resp, sourcePub, req, sampleNow); err != nil {
		t.Fatalf("fetch response: %v", err)
	}
	if !bytes.Contains(resp.Data, []byte("合成样例")) || resp.SourceNode != req.SourceNode {
		t.Fatal("unexpected sample body/source")
	}
	if err := VerifyFetchResponse(resp, otherPub, req, sampleNow); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("wrong signer error = %v, want ErrDenied", err)
	}
	if err := req.ValidateAt(sampleNow.Add(6 * time.Minute)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired request error = %v", err)
	}
	if err := VerifyFetchResponse(resp, sourcePub, req, sampleNow.Add(6*time.Minute)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired response error = %v", err)
	}
	// Tampered body fails digest verification before signature acceptance.
	tamperedData := resp
	tamperedData.Data = append([]byte(nil), resp.Data...)
	tamperedData.Data[0] ^= 1
	if err := VerifyFetchResponse(tamperedData, sourcePub, req, sampleNow); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("tampered body error = %v, want ErrConflict", err)
	}
	// Forged response binding fields are denied by signature or request match.
	for name, mutate := range map[string]func(*FetchResponse){
		"request id": func(r *FetchResponse) { r.RequestID = "fetch-other" },
		"scope":      func(r *FetchResponse) { r.Scope = Scope{Kind: ScopeProject, ID: "other"} },
		"version":    func(r *FetchResponse) { r.Version = 2 },
		"requester":  func(r *FetchResponse) { r.RequesterNode = "C/other" },
		"source":     func(r *FetchResponse) { r.SourceNode = "C/other" },
		"signature":  func(r *FetchResponse) { r.Signature = append([]byte(nil), r.Signature...); r.Signature[0] ^= 1 },
	} {
		t.Run(name, func(t *testing.T) {
			bad := resp
			bad.Signature = append([]byte(nil), resp.Signature...)
			mutate(&bad)
			if err := VerifyFetchResponse(bad, sourcePub, req, sampleNow); !errors.Is(err, c.ErrConflict) && !errors.Is(err, c.ErrDenied) && !errors.Is(err, c.ErrInvalid) {
				t.Fatalf("forged %s error = %v", name, err)
			}
		})
	}
	// A response cannot outlive the request that authorized it, even if the
	// source signs the longer expiry.
	longer := resp
	longer.ExpiresAt = req.ExpiresAt.Add(time.Minute)
	longer, err := SignFetchResponse(sourcePriv, longer)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyFetchResponse(longer, sourcePub, req, sampleNow); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("outliving response error = %v, want ErrDenied", err)
	}
	// Signing the same fields twice is deterministic.
	again, err := SignFetchResponse(sourcePriv, resp)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again.Signature, resp.Signature) {
		t.Fatal("Ed25519 signature encoding not deterministic")
	}
}

func TestRevocationHidesPreviouslyAcceptedEntry(t *testing.T) {
	sourcePub, sourcePriv := sampleKey("source")
	state, _ := NewSyncState("A/workstation", sourcePub)
	epoch1 := loadFixture[SignedRevocationBatch](t, "revocation-epoch1.json")
	if err := state.ApplyRevocation(epoch1, sampleNow); err != nil {
		t.Fatal(err)
	}
	body := []byte("revocable sample")
	entry, err := SignIndexEntry(sourcePriv, MemoryEntry{
		MemoryID: "mem-revocable", SourceNode: "A/workstation", SourceSubject: "A",
		Scope: Scope{Kind: ScopeUser, ID: "A"}, Version: 1, Title: "possibly useful",
		ContentType: "text/plain", Bytes: int64(len(body)), Digest: digestHex(body),
		IssuedAt: sampleNow.Add(-time.Minute), ExpiresAt: sampleNow.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	page := IndexPage{ProtocolVersion: ProtocolVersion, SourceNode: "A/workstation", RevokeEpoch: 1, Entries: []SignedIndexEntry{entry}, Complete: true}
	if n, err := state.ApplyIndexPage(page, sampleNow); err != nil || n != 1 {
		t.Fatalf("accept before revoke = %d, %v", n, err)
	}
	if _, ok := state.Entry("mem-revocable", 1); !ok {
		t.Fatal("entry missing before revocation")
	}
	// A later complete snapshot adds this memory's version and keeps all old tombstones.
	revoking, err := SignRevocationBatch(sourcePriv, SignedRevocationBatch{
		ProtocolVersion: ProtocolVersion, SourceNode: "A/workstation", SourceSubject: "A",
		Epoch: 2, IssuedAt: sampleNow,
		Revoked: SortedRevocations([]Revocation{
			{MemoryID: "mem-retired", ThroughVersion: 1},
			{MemoryID: "mem-revocable", ThroughVersion: 1},
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := state.ApplyRevocation(revoking, sampleNow); err != nil {
		t.Fatal(err)
	}
	if !state.IsRevoked("mem-revocable", 1) {
		t.Fatal("new revocation tombstone missing")
	}
	if _, ok := state.Entry("mem-revocable", 1); ok {
		t.Fatal("revoked entry still retrievable")
	}
	// A later index page replaying the revoked entry at the new epoch cannot
	// bring it back.
	replayed := page
	replayed.RevokeEpoch = 2
	if n, err := state.ApplyIndexPage(replayed, sampleNow); err != nil || n != 0 {
		t.Fatalf("revoked entry replay = %d, %v", n, err)
	}
}

func TestScopeAndVersionValidation(t *testing.T) {
	sourcePub, sourcePriv := sampleKey("source")
	now := sampleNow
	valid := MemoryEntry{
		ProtocolVersion: ProtocolVersion, MemoryID: "mem-1", SourceNode: "A/workstation", SourceSubject: "A",
		Scope: Scope{Kind: ScopeProject, ID: "lab-07"}, Version: 2, Supersedes: 1,
		Title: "t", ContentType: "text/plain", Bytes: 0, Digest: digestHex(nil),
		IssuedAt: now, ExpiresAt: now.Add(time.Minute),
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid entry: %v", err)
	}
	for name, mutate := range map[string]func(*MemoryEntry){
		"version zero":        func(e *MemoryEntry) { e.Version = 0 },
		"supersedes self":     func(e *MemoryEntry) { e.Supersedes = e.Version },
		"bad protocol":        func(e *MemoryEntry) { e.ProtocolVersion = 2 },
		"unknown scope":       func(e *MemoryEntry) { e.Scope.Kind = "public" },
		"empty scope id":      func(e *MemoryEntry) { e.Scope.ID = "" },
		"control in title":    func(e *MemoryEntry) { e.Title = "bad\x00title" },
		"uppercase digest":    func(e *MemoryEntry) { e.Digest = strings.ToUpper(e.Digest) },
		"oversize":            func(e *MemoryEntry) { e.Bytes = MaxFetchBytes + 1 },
		"expiry before issue": func(e *MemoryEntry) { e.ExpiresAt = e.IssuedAt },
		"too many tags": func(e *MemoryEntry) {
			e.Tags = make([]string, 25)
			for i := range e.Tags {
				e.Tags[i] = "t"
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := valid
			mutate(&bad)
			if _, err := SignIndexEntry(sourcePriv, bad); err == nil {
				t.Fatal("invalid entry signed")
			}
		})
	}
	if _, err := VerifyIndexEntry(SignedIndexEntry{Entry: valid, Signature: make([]byte, 64)}, sourcePub); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("random signature error = %v", err)
	}
	// Empty revocation snapshot is a valid signed full snapshot at epoch 1.
	batch, err := SignRevocationBatch(sourcePriv, SignedRevocationBatch{ProtocolVersion: ProtocolVersion, SourceNode: "A/workstation", SourceSubject: "A", Epoch: 1, IssuedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyRevocationBatch(batch, sourcePub, now); err != nil {
		t.Fatal(err)
	}
	// Unknown protocol version on a fetch request is unsupported.
	req := loadFixture[FetchRequest](t, "fetch-request.json")
	req.ProtocolVersion = 2
	if err := req.Validate(); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("fetch protocol error = %v", err)
	}
}
