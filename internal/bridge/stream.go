package bridge

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// StageStream is a host-only entry point after local approval. The caller
// must check the live remote grant on open and before publishing, and fetch
// over an authenticated stream that enforces that grant on every chunk.
// No transport call or full-file hash holds the inbox lock.
func (b *Inbox) StageStream(ctx context.Context, p c.Principal, r c.Request, s c.StreamOpen, check func(context.Context) error, fetch func(context.Context, c.ArtifactCursor) (c.ArtifactChunk, error)) (string, error) {
	path, err := b.path(p, r.Operation())
	if err != nil {
		return "", err
	}
	if err = s.Validate(time.Now()); err != nil {
		return "", err
	}
	if s.Kind != c.StreamArtifact || s.From != p.Node || r.From != p.Node || s.To != r.To ||
		s.TaskID != p.TaskID || r.TaskID != s.TaskID || s.OperationID != r.OperationID ||
		s.AttemptID != r.AttemptID || !s.ExpiresAt.Equal(r.ExpiresAt) || r.Artifact == nil ||
		*r.Artifact != *s.Artifact || r.Artifact.Bytes > MaxFile || check == nil || fetch == nil {
		return "", c.ErrInvalid
	}

	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = check(ctx); err != nil {
		return "", err
	}
	key, streamKey := requestKey(r), fingerprint(s)
	b.mu.Lock()
	if b.staging[path] {
		b.mu.Unlock()
		return "", c.ErrConflict
	}
	if b.staging == nil {
		b.staging = map[string]bool{}
	}
	b.staging[path] = true
	defer func() { b.mu.Lock(); delete(b.staging, path); b.mu.Unlock() }()
	entry, err := loadEntry(path, p)
	if errors.Is(err, c.ErrNotFound) {
		entry = fileEntry{Key: key, StreamKey: streamKey, Expires: r.ExpiresAt, Artifact: *r.Artifact, Receipt: c.Receipt{Operation: r.Operation(), TaskID: p.TaskID, Status: c.Received}}
		err = storeEntry(path, entry)
	}
	// Create under the same lock as Cancel, so reopening a cancelled
	// transfer cannot recreate its staging file.
	if err == nil && entry.Receipt.Status == c.Received && entry.Key == key && entry.StreamKey == streamKey {
		var f *os.File
		f, err = os.OpenFile(path+".stage", os.O_CREATE|os.O_WRONLY, 0600)
		if err == nil {
			err = f.Close()
		}
	}
	b.mu.Unlock()
	if err != nil {
		return "", err
	}
	if entry.Key != key || entry.StreamKey != streamKey {
		return "", c.ErrConflict
	}
	switch entry.Receipt.Status {
	case c.Accepted, c.Committed:
		return entry.Grant, nil
	case c.Received:
	default:
		return "", c.ErrConflict
	}
	size := entry.Artifact.Bytes
	offset, err := recoverChunks(path, &entry)
	if err != nil {
		return "", err
	}
	for offset < size {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if !time.Now().Before(s.ExpiresAt) {
			return "", c.ErrDenied
		}
		part, err := fetch(ctx, c.ArtifactCursor{StreamID: s.StreamID, NextOffset: offset})
		if err != nil {
			return "", err
		}
		n := int64(len(part.Data))
		if part.StreamID != s.StreamID || part.Offset != offset || n != min(ChunkSize, size-offset) || part.Final != (offset+n == size) {
			return "", c.ErrInvalid
		}
		if err = b.checkpoint(ctx, path, p, &entry, offset, part.Data); err != nil {
			return "", err
		}
		offset += n
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if !verifyFile(path+".stage", entry.Artifact) {
		// A bad whole-file digest cannot establish which chunk was wrong.
		entry.Parts = nil
		if err = b.resetPrefix(path, p, entry); err != nil {
			return "", err
		}
		return "", c.ErrConflict
	}
	if err = check(ctx); err != nil {
		return "", err
	}
	if err = b.checkpoint(ctx, path, p, &entry, offset, nil); err != nil {
		return "", err
	}
	return entry.Grant, nil
}

// Discard any unacknowledged tail and resume at the first damaged chunk.
func recoverChunks(path string, entry *fileEntry) (int64, error) {
	f, err := os.OpenFile(path+".stage", os.O_RDWR, 0600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	buf := make([]byte, ChunkSize)
	var offset int64
	for i, digest := range entry.Parts {
		chunk := buf[:min(ChunkSize, entry.Artifact.Bytes-offset)]
		if _, err = io.ReadFull(f, chunk); err != nil || len(chunk) == 0 || hash(chunk) != digest {
			entry.Parts = entry.Parts[:i]
			break
		}
		offset += int64(len(chunk))
	}
	return offset, f.Truncate(offset)
}

func (b *Inbox) resetPrefix(path string, p c.Principal, entry fileEntry) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	current, err := loadEntry(path, p)
	if err != nil {
		return err
	}
	if current.Receipt.Status != c.Received {
		return c.ErrConflict
	}
	return storeEntry(path, entry)
}

func (b *Inbox) checkpoint(ctx context.Context, path string, p c.Principal, entry *fileEntry, offset int64, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	current, err := loadEntry(path, p)
	if err != nil {
		return err
	}
	if current.Receipt.Status != c.Received || current.StreamKey != entry.StreamKey {
		return c.ErrConflict
	}
	if !time.Now().Before(entry.Expires) {
		return c.ErrDenied
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if data != nil {
		f, err := os.OpenFile(path+".stage", os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.WriteAt(data, offset)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		entry.Parts = append(entry.Parts, hash(data))
	} else {
		entry.Parts = nil
		entry.Grant = nonce()
		entry.Receipt.Status = c.Accepted
	}
	return storeEntry(path, *entry)
}
