package bridge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const MaxFile = 64 << 20

func nonce() string            { return rand.Text() }
func hash(data []byte) string  { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func fingerprint(v any) string { b, _ := json.Marshal(v); return hash(b) }

type fileEntry struct {
	StreamKey string   `json:",omitempty"`
	Parts     []string `json:",omitempty"`
	Key       string
	Grant     string
	Expires   time.Time
	Artifact  c.Artifact
	Receipt   c.Receipt
}

// OpenCommitted never takes a filename from a peer.
func (b *Inbox) OpenCommitted(ctx context.Context, p c.Principal, op c.Operation) (*os.File, error) {
	receipt, err := b.Lookup(ctx, p, op)
	if err != nil {
		return nil, err
	}
	if receipt.Status != c.Committed || receipt.Result == nil || receipt.Result.Artifact == nil {
		return nil, c.ErrConflict
	}
	path, err := b.path(p, op)
	if err != nil {
		return nil, err
	}
	dest := b.destination(path, p)
	if !verifyFile(dest, *receipt.Result.Artifact) {
		return nil, c.ErrConflict
	}
	return os.Open(dest)
}
func (b *Inbox) destination(path string, p c.Principal) string {
	return filepath.Join(b.root, fingerprint([]string{p.Subject, p.Node, p.TaskID}), filepath.Base(path)+".blob")
}

type Inbox struct {
	mu         sync.Mutex
	root, node string
	staging    map[string]bool
}

func OpenInbox(root, node string) (*Inbox, error) {
	if node == "" || root == "" {
		return nil, c.ErrInvalid
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	return &Inbox{root: root, node: node}, nil
}

// Only host code given explicit user approval may stage bytes. The wire
// request contains an opaque reference, never a path. Use a unique operation
// namespace per authenticated caller and receiver, not per connection.
func (b *Inbox) path(p c.Principal, op c.Operation) (string, error) {
	if p.Subject == "" || p.Audience == "" || p.Node == "" || p.TaskID == "" || op.To != b.node || op.OperationID == "" {
		return "", c.ErrDenied
	}
	return filepath.Join(b.root, fingerprint([]string{p.Subject, p.Node, p.Audience, op.To, op.OperationID})), nil
}
func requestKey(r c.Request) string { r.MessageID = ""; r.GrantRef = ""; return fingerprint(r) }
func storeEntry(path string, entry fileEntry) error {
	bytes, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tmp := path + "." + nonce()
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	_, err = f.Write(bytes)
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
	return os.Rename(tmp, path+".json")
}
func loadEntry(path string, p c.Principal) (fileEntry, error) {
	var entry fileEntry
	data, err := os.ReadFile(path + ".json")
	if errors.Is(err, os.ErrNotExist) {
		return entry, c.ErrNotFound
	}
	if err != nil || json.Unmarshal(data, &entry) != nil {
		return entry, c.ErrConflict
	}
	if entry.Receipt.TaskID != p.TaskID {
		return fileEntry{}, c.ErrDenied
	}
	return entry, nil
}
func verifyFile(path string, a c.Artifact) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(file, a.Bytes+1))
	return err == nil && n == a.Bytes && hex.EncodeToString(h.Sum(nil)) == a.SHA256
}
func (b *Inbox) StageApproved(ctx context.Context, p c.Principal, r c.Request, src io.Reader) (string, error) {
	path, err := b.path(p, r.Operation())
	if err != nil {
		return "", err
	}
	if r.TaskID != p.TaskID || r.From != p.Node || r.Artifact == nil || r.Artifact.Ref == "" || r.Artifact.Bytes < 0 || r.Artifact.Bytes > MaxFile || !r.ExpiresAt.After(time.Now()) || src == nil {
		return "", c.ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	tmp := path + "." + nonce()
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, f), io.LimitReader(src, r.Artifact.Bytes+1))
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil || n != r.Artifact.Bytes || hex.EncodeToString(h.Sum(nil)) != r.Artifact.SHA256 {
		return "", c.ErrInvalid
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	entry, err := loadEntry(path, p)
	if err == nil {
		if entry.Key != requestKey(r) || (entry.Receipt.Status != c.Accepted && entry.Receipt.Status != c.Committed) {
			return "", c.ErrConflict
		}
		return entry.Grant, nil
	}
	if !errors.Is(err, c.ErrNotFound) {
		return "", err
	}
	if err = os.Rename(tmp, path+".stage"); err != nil {
		return "", err
	}
	entry = fileEntry{Key: requestKey(r), Grant: nonce(), Expires: r.ExpiresAt, Artifact: *r.Artifact, Receipt: c.Receipt{Operation: r.Operation(), TaskID: p.TaskID, Status: c.Accepted}}
	if err = storeEntry(path, entry); err != nil {
		os.Remove(path + ".stage")
		return "", err
	}
	return entry.Grant, nil
}
func (b *Inbox) Accept(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	return b.apply(ctx, p, r.Operation(), &r, false)
}
func (b *Inbox) Lookup(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	return b.apply(ctx, p, op, nil, false)
}
func (b *Inbox) Cancel(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	return b.apply(ctx, p, op, nil, true)
}
func (b *Inbox) apply(ctx context.Context, p c.Principal, op c.Operation, r *c.Request, cancel bool) (c.Receipt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	path, err := b.path(p, op)
	if err != nil {
		return c.Receipt{}, err
	}
	if ctx.Err() != nil {
		return c.Receipt{}, ctx.Err()
	}
	v, err := loadEntry(path, p)
	if err != nil {
		return c.Receipt{}, err
	}
	if r != nil && (v.Key != requestKey(*r) || r.GrantRef != v.Grant || v.Grant == "") {
		return c.Receipt{}, c.ErrDenied
	}
	if v.Receipt.Status == c.Received {
		if !cancel && time.Now().Before(v.Expires) {
			return v.Receipt, nil
		}
		v.Receipt.Status = c.Expired
		if cancel {
			v.Receipt.Status = c.Cancelled
		}
		v.Parts = nil
		if err = storeEntry(path, v); err != nil {
			return c.Receipt{}, err
		}
		os.Remove(path + ".stage")
		return v.Receipt, nil
	}
	if v.Receipt.Status != c.Accepted {
		return v.Receipt, nil
	}
	// A crash between publication and receipt can be reconciled by digest.
	dest := b.destination(path, p)
	if _, err = os.Stat(dest); err == nil {
		if !verifyFile(dest, v.Artifact) {
			v.Receipt.Status = c.Uncertain
		} else {
			v.Receipt.Status = c.Committed
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return c.Receipt{}, err
	} else if cancel {
		v.Receipt.Status = c.Cancelled
	} else if !time.Now().Before(v.Expires) {
		v.Receipt.Status = c.Expired
	} else if r == nil {
		return v.Receipt, nil
	} else {
		if !verifyFile(path+".stage", v.Artifact) {
			return c.Receipt{}, c.ErrConflict
		}
		if ctx.Err() != nil {
			return c.Receipt{}, ctx.Err()
		}
		if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return c.Receipt{}, err
		}
		if err = os.Rename(path+".stage", dest); err != nil {
			return c.Receipt{}, err
		}
		v.Receipt.Status = c.Committed
	}
	if v.Receipt.Status == c.Committed {
		v.Receipt.Result = &c.Result{Artifact: &v.Artifact, Summary: "已校验并接收"}
	}
	if err = storeEntry(path, v); err != nil {
		return c.Receipt{}, err
	}
	if v.Receipt.Status == c.Expired || v.Receipt.Status == c.Cancelled {
		os.Remove(path + ".stage")
	}
	return v.Receipt, nil
}
