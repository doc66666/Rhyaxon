package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Messages stay on explicitly authorized devices, never in shares, model history or
// the discovery index. The directory only needs a cheap change counter.
type chatBook struct {
	mirrors chatMirrors
	dir     string
	threads sync.Map // pairing digest -> *chatThread
	pending sync.Map // only threads with an outstanding delivery
}
type chatThread struct {
	sync.Mutex
	dir, peer, epoch string
	files            map[string]string
	order            [2][]string // direct, nodes
	queue            []string
	version          [2]atomic.Uint64
	incoming         atomic.Uint64
	readCount        atomic.Uint64
	received         []string
	sending          bool
	retry            time.Time
	delay            time.Duration
	downloads        sync.Map
	stage            sync.Mutex
	published        []string
	tips             []string
}
type chatFile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	Digest string `json:"digest"`
}
type chatMessage struct {
	ID          string     `json:"id"`
	Text        string     `json:"text"`
	Attachments []chatFile `json:"attachments,omitempty"`
}
type chatEntry struct {
	chatMessage
	At    int64  `json:"at"`
	From  string `json:"from"`
	Mine  bool   `json:"mine"`
	Task  string `json:"task,omitempty"`
	State string `json:"state,omitempty"`
}
type chatPage struct {
	Items   []chatEntry `json:"items"`
	Before  int         `json:"before"`
	Version uint64      `json:"version"`
}

var chatName = regexp.MustCompile(`^\d{12}-([0-9a-f]{64})\.(out|sent|in|node|failed)$`)
var messageID = regexp.MustCompile(`^[a-zA-Z0-9_-]{20,64}$`)
var chatDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *station) chatEpoch(peer, pin string) string {
	if pin == "" {
		return ""
	}
	return coopSum([]string{s.host.Node, s.fingerprint, peer, pin})
}

func (s *station) chatPeer(peer string, direct bool) (string, c.Principal) {
	if s.link == nil || peer == s.host.Node || s.chat.dir == "" {
		return "", c.Principal{}
	}
	var p c.Principal
	var pin string
	if l, ok := s.link.(interface {
		chatIdentity(string) (c.Principal, string)
	}); ok {
		p, pin = l.chatIdentity(peer)
	} else {
		p, _ = s.link.Identity(peer)
		pin = s.link.Pin(peer)
	}
	if p.Node != peer || direct && (p.Audience != "member" || p.Subject == s.host.Owner) {
		return "", c.Principal{}
	}

	return s.chatEpoch(peer, pin), p
}

// Rebuild the small index from filenames. Bodies are read only for the
// requested page, duplicate check, or pending message. Rename is the ACK.
func (s *station) chatRoom(peer, epoch string, direct bool) (*chatThread, error) {
	if direct && strings.HasPrefix(peer, "@") {
		if room, ok := s.mirrorRoom(peer, epoch); ok {
			return room.thread, nil
		}
		return nil, c.ErrDenied
	}
	if current, _ := s.chatPeer(peer, direct); epoch == "" || current != epoch {
		return nil, c.ErrDenied
	}
	return s.chat.open(peer, epoch)
}
func (b *chatBook) open(peer, epoch string) (*chatThread, error) {
	if v, ok := b.threads.Load(epoch); ok {
		return v.(*chatThread), nil
	}
	t := &chatThread{dir: filepath.Join(b.dir, epoch), peer: peer, epoch: epoch, files: map[string]string{}}
	entries, err := os.ReadDir(t.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		m := chatName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		group := 0
		switch m[2] {
		case "node":
			group = 1
		case "out":
			t.queue = append(t.queue, m[1])
		case "in":
			t.received = append(t.received, m[1])
			t.incoming.Add(1)
		case "sent", "failed":
			t.version[0].Add(1)
		}
		t.files[m[1]] = e.Name()
		t.order[group] = append(t.order[group], m[1])
		if m[2] == "in" || m[2] == "sent" {
			t.publishLocked(m[1])
		}
		t.version[group].Add(1)
	}
	if marker, err := os.ReadFile(filepath.Join(t.dir, "read")); err == nil {
		t.readCount.Store(uint64(slices.Index(t.received, string(marker)) + 1))
	}
	pending := len(t.queue) > 0
	actual, loaded := b.threads.LoadOrStore(epoch, t)
	if !loaded && pending {
		b.pending.Store(t, true)
	}
	return actual.(*chatThread), nil
}

func (t *chatThread) readLocked(key string) (chatEntry, error) {
	var e chatEntry
	name := t.files[key]
	if name == "" {
		return e, c.ErrNotFound
	}
	raw, err := os.ReadFile(filepath.Join(t.dir, name))
	if err != nil || json.Unmarshal(raw, &e) != nil {
		return e, c.ErrInvalid
	}
	if ext := filepath.Ext(name); ext == ".out" || ext == ".sent" || ext == ".failed" {
		e.State = ext[1:]
	}
	return e, nil
}
func (t *chatThread) page(nodes bool, before int) (chatPage, error) {
	t.Lock()
	defer t.Unlock()
	group := 0
	if nodes {
		group = 1
	}
	order := t.order[group]
	p := chatPage{Version: t.version[group].Load()}
	if before == 0 {
		before = len(order)
	}
	if before < 0 || before > len(order) {
		return p, c.ErrInvalid
	}
	p.Before = max(0, before-48)
	p.Items = make([]chatEntry, 0, before-p.Before)
	for _, key := range order[p.Before:before] {
		e, err := t.readLocked(key)
		if err != nil {
			return p, err
		}
		if nodes {
			e.Text = displayReceipt(e.Text)
		}
		p.Items = append(p.Items, e)
	}
	return p, nil
}
func (b *chatBook) append(t *chatThread, e chatEntry) error {
	group, ext := 0, "in"
	if e.Task != "" {
		group, ext = 1, "node"
	} else if e.Mine {
		ext = "out"
		if e.State == "sent" {
			ext = "sent"
		}
	}
	key := coopSum([]any{group, e.Mine, e.ID})
	t.Lock()
	defer t.Unlock()
	if t.files[key] != "" {
		if group == 1 {
			return nil
		}
		old, err := t.readLocked(key)
		if err != nil || old.Text != e.Text || !slices.Equal(old.Attachments, e.Attachments) {
			return c.ErrConflict
		}
		if ext == "sent" && old.State == "out" {
			return t.finishLocked(key, ".sent")
		}
		return nil
	}
	if err := os.MkdirAll(t.dir, 0700); err != nil {
		return err
	}
	if e.At <= 0 {
		e.At = time.Now().UnixMilli()
	}
	e.State = ""
	name := fmt.Sprintf("%012d-%s.%s", len(t.files)+1, key, ext)
	f, err := os.CreateTemp(t.dir, ".entry-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(e); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || os.Rename(f.Name(), filepath.Join(t.dir, name)) != nil {
		return c.ErrConflict
	}
	t.files[key] = name
	t.order[group] = append(t.order[group], key)
	if ext == "out" {
		t.queue = append(t.queue, key)
		b.pending.Store(t, true)
	}
	if ext == "in" || ext == "sent" {
		t.publishLocked(key)
	}
	if ext == "sent" {
		t.version[0].Add(1)
	}
	if ext == "in" {
		t.received = append(t.received, key)
		t.incoming.Add(1)
	}
	t.version[group].Add(1)
	return nil
}

func (t *chatThread) publishLocked(key string) {
	previous := ""
	if n := len(t.tips); n > 0 {
		previous = t.tips[n-1]
	}
	t.published = append(t.published, key)
	t.tips = append(t.tips, coopSum([]string{previous, key}))
}
func (t *chatThread) finishLocked(key, ext string) error {
	old := t.files[key]
	if !strings.HasSuffix(old, ".out") {
		return nil
	}
	name := strings.TrimSuffix(old, ".out") + ext
	if err := os.Rename(filepath.Join(t.dir, old), filepath.Join(t.dir, name)); err != nil {
		return err
	}
	if i := slices.Index(t.queue, key); i >= 0 {
		t.queue = slices.Delete(t.queue, i, i+1)
	}
	t.files[key] = name
	t.version[0].Add(1)
	if ext == ".sent" {
		t.publishLocked(key)
	}
	return nil
}

func (s *station) wakeChat(ctx context.Context) {
	s.wakeMirrors(ctx)
	s.chat.pending.Range(func(k, _ any) bool {
		t := k.(*chatThread)
		t.Lock()
		if !t.sending && time.Now().After(t.retry) {
			t.sending = true
			go s.flushChat(ctx, t)
		}
		t.Unlock()
		return true
	})
}
func (s *station) flushChat(ctx context.Context, t *chatThread) {
	defer func() { t.Lock(); t.sending = false; t.Unlock() }()
	for ctx.Err() == nil {
		t.Lock()
		if len(t.queue) == 0 {
			s.chat.pending.Delete(t)
			t.Unlock()
			return
		}
		key := t.queue[0]
		e, err := t.readLocked(key)
		t.Unlock()
		if _, auth := s.chatRoom(t.peer, t.epoch, true); auth != nil {
			s.chat.pending.Delete(t)
			return
		}
		if err == nil {
			err = s.deliverChat(ctx, t, e.chatMessage)
		}
		ext := ".sent"
		if errors.Is(err, c.ErrInvalid) || errors.Is(err, c.ErrConflict) || errors.Is(err, c.ErrUnsupported) || errors.Is(err, c.ErrDenied) {
			ext = ".failed"
		}
		t.Lock()
		if (err != nil && ext != ".failed") || t.finishLocked(key, ext) != nil {

			t.delay = min(30*time.Second, max(time.Second, t.delay*2))
			t.retry = time.Now().Add(t.delay)
			t.Unlock()
			return
		}
		t.delay = 0
		t.retry = time.Time{}
		t.Unlock()
	}
}

func (s *station) chatRPC(ctx context.Context, p c.Principal, r c.Request) (any, error) {
	if strings.HasPrefix(r.Capability, "directory.chat.owner.") {
		return s.ownerChatRPC(ctx, p, r)
	}
	epoch, who := s.chatPeer(p.Node, true)
	if epoch == "" || p.Subject != who.Subject || p.Audience != "member" || len(r.Arguments) > 384<<10 {
		return nil, c.ErrDenied
	}
	t, err := s.chat.open(p.Node, epoch)
	if err != nil {
		return nil, err
	}
	switch r.Capability {
	case "directory.chat.deliver":
		return s.acceptDelivery(t, p, r.Arguments, false)
	case "directory.chat":
		var m chatMessage
		if decodeLocal(r.Arguments, &m) != nil || !validMessage(m) {
			return nil, c.ErrInvalid
		}
		return m.ID, s.chat.append(t, chatEntry{chatMessage: m, From: p.Subject})
	case "directory.chat.read":
		var q chatChunk
		if decodeLocal(r.Arguments, &q) != nil {
			return nil, c.ErrInvalid
		}
		return t.chunk(q)
	}
	return nil, c.ErrUnsupported
}

// Count is local only. On the wire only a key already present in the
// authenticated room is accepted. Replays can never move the cursor back.
func (t *chatThread) markerLocked() string {
	if n := t.readCount.Load(); n > 0 {
		return t.received[n-1]
	}
	return ""
}
func (t *chatThread) markRead(n int, key string) error {
	t.Lock()
	defer t.Unlock()
	if key != "" {
		n = slices.Index(t.received, key) + 1
	}
	if n <= 0 || n > len(t.received) {
		return c.ErrInvalid
	}
	if uint64(n) <= t.readCount.Load() {
		return nil
	}
	path := filepath.Join(t.dir, "read")
	if err := os.WriteFile(path+".tmp", []byte(t.received[n-1]), 0600); err != nil {
		return err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return err
	}
	t.readCount.Store(uint64(n))
	return nil
}
func (b *chatBook) retry(t *chatThread, id string) error {
	t.Lock()
	defer t.Unlock()
	key := coopSum([]any{0, true, id})
	old := t.files[key]
	if !strings.HasSuffix(old, ".failed") {
		return c.ErrConflict
	}
	name := strings.TrimSuffix(old, ".failed") + ".out"
	if err := os.Rename(filepath.Join(t.dir, old), filepath.Join(t.dir, name)); err != nil {
		return err
	}
	t.files[key] = name
	t.queue = append(t.queue, key)
	t.version[0].Add(1)
	t.retry = time.Time{}
	t.delay = 0
	b.pending.Store(t, true)
	return nil
}
