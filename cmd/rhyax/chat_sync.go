package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// A route identifies the original external pairing. Only confirmed owner
// links carry replicas. They are never advertised as routable mesh peers.
type chatRoute struct {
	Key, Peer, Subject string
	Path               []string
	Count              int
	Tip                string
	Read               string `json:",omitempty"`
}
type chatRoom struct {
	chatRoute
	via    string
	thread *chatThread
}
type chatMirrors struct {
	hints   map[string]roomHint
	mu      sync.Mutex
	sources map[string]chatSource
	busy    map[string]bool
	offline map[string]bool
	next    map[string]time.Time
}
type chatSource struct {
	Epoch string
	Rooms []chatRoute
}
type chatPageRequest struct {
	Room  string
	After int
	Tip   string
}
type chatDelta struct {
	Items []chatEntry
	After int
	Tip   string
}
type chatFileRequest struct {
	Room  string
	Mine  bool
	Chunk chatChunk
}

func (s *station) chatGrants() map[string]string {
	s.desk.mu.Lock()
	defer s.desk.mu.Unlock()
	if len(s.desk.state.Chat) == 0 {
		return nil
	}
	epochs := s.ownerEpochs()
	for node, pin := range epochs {
		if pin == "" || s.desk.state.Chat[node] != pin {
			delete(epochs, node)
		}
	}
	return epochs
}
func (s *station) chatAllowed(peer string) bool { return s.chatGrants()[peer] != "" }
func (s *station) grantChat(peer string, on bool) error {
	pin := s.ownerEpochs()[peer]
	if pin == "" {
		return c.ErrDenied
	}
	d := &s.desk
	d.mu.Lock()
	err := d.update(func(st *deskState) {
		if st.Chat == nil {
			st.Chat = map[string]string{}
		}
		if on {
			st.Chat[peer] = pin
		} else {
			delete(st.Chat, peer)
		}
	})
	d.mu.Unlock()
	if err == nil && !on {
		s.dropChatSource(peer, pin)
	}
	return err
}

func (s *station) sourceFile(peer, pin string) string {
	return filepath.Join(s.chat.dir, "sync-"+s.chatEpoch(peer, pin)+".json")
}
func (s *station) dropChatSource(peer, pin string) {
	b := &s.chat.mirrors
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sources[peer].Epoch == pin {
		delete(b.sources, peer)
	}
	delete(b.next, peer)
	os.Remove(s.sourceFile(peer, pin))
}
func (s *station) restoreMirrors() {
	b := &s.chat.mirrors
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sources = map[string]chatSource{}
	b.next = map[string]time.Time{}
	b.busy = map[string]bool{}
	b.offline = map[string]bool{}
	for id, pin := range s.chatGrants() {
		data, err := os.ReadFile(s.sourceFile(id, pin))
		var src chatSource
		if err != nil || json.Unmarshal(data, &src) != nil || src.Epoch != pin {
			continue
		}
		b.sources[id] = src
		for _, r := range src.Rooms {
			_, _ = s.mirrorThread(r.Key)
		}
	}
}
func (s *station) saveChatSource(peer, pin string, rooms []chatRoute) error {
	b := &s.chat.mirrors
	b.mu.Lock()
	defer b.mu.Unlock()
	if s.chatGrants()[peer] != pin {
		return c.ErrDenied
	}
	src := chatSource{pin, slices.Clone(rooms)}
	if coopSum(src) == coopSum(b.sources[peer]) {
		return nil
	}
	if err := os.MkdirAll(s.chat.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.chat.dir, ".sync-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(src); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || os.Rename(f.Name(), s.sourceFile(peer, pin)) != nil {
		return c.ErrConflict
	}
	b.sources[peer] = src
	for _, route := range src.Rooms {
		if t, err := s.mirrorThread(route.Key); err == nil {
			t.Lock()
			if len(t.queue) > 0 {
				s.chat.pending.Store(t, true)
			}
			t.Unlock()
		}
	}
	return nil
}
func (s *station) mirrorThread(key string) (*chatThread, error) {
	if !chatDigest.MatchString(key) {
		return nil, c.ErrInvalid
	}
	return s.chat.open("@"+key, s.chatEpoch("mirror", key))
}

// Pick one path per original conversation, preferring the shortest. A
// disconnected device retains the last authorized snapshot for offline use.
func (s *station) mirrorRooms() map[string]chatRoom {
	allowed := s.chatGrants()
	rooms := map[string]chatRoom{}
	b := &s.chat.mirrors
	b.mu.Lock()
	defer b.mu.Unlock()
	for peer, src := range b.sources {
		if src.Epoch == "" || allowed[peer] != src.Epoch {
			continue
		}
		for _, r := range src.Rooms {
			if old, ok := rooms[r.Key]; ok {
				if b.offline[old.via] != b.offline[peer] {
					if b.offline[peer] {
						continue
					}
				} else if len(old.Path) < len(r.Path) || len(old.Path) == len(r.Path) && old.via < peer {
					continue
				}
			}
			if t, err := s.mirrorThread(r.Key); err == nil {
				rooms[r.Key] = chatRoom{r, peer, t}
			}
		}
	}
	return rooms
}
func (s *station) mirrorRoom(peer, epoch string) (chatRoom, bool) {
	r, ok := s.mirrorRooms()[strings.TrimPrefix(peer, "@")]
	return r, ok && r.thread.peer == peer && r.thread.epoch == epoch
}
func (s *station) shareableRooms(to string) map[string]chatRoom {
	rooms := s.mirrorRooms()
	for key, r := range rooms {
		if slices.Contains(r.Path, to) {
			delete(rooms, key)
		}
	}
	for _, p := range s.link.localPeers().Peers {
		if p.Subject == s.host.Owner {
			continue
		}
		epoch, who := s.chatPeer(p.Node, true)
		if epoch == "" {
			continue
		}
		t, err := s.chat.open(p.Node, epoch)
		if err != nil {
			continue
		}
		rooms[epoch] = chatRoom{chatRoute{Key: epoch, Peer: p.Node, Subject: who.Subject, Path: []string{s.host.Node}}, "", t}
	}
	return rooms
}

func (s *station) ownerCall(ctx context.Context, peer, op string, in, out any) error {
	pin := s.chatGrants()[peer]
	if pin == "" {
		return c.ErrDenied
	}
	err := s.host.Call(ctx, s.link, peer, bridge.Share{Task: "directory"}, "directory.chat.owner."+op, in, out)
	if s.chatGrants()[peer] != pin {
		return c.ErrDenied
	}
	return err
}
func (s *station) ownerChatRPC(ctx context.Context, p c.Principal, r c.Request) (any, error) {
	if p.Subject != s.host.Owner || p.Audience != "own-device" || !s.chatAllowed(p.Node) || len(r.Arguments) > 384<<10 {
		return nil, c.ErrDenied
	}
	if r.Capability == "directory.chat.owner.rooms" {
		var known string
		if len(r.Arguments) > 0 && (decodeLocal(r.Arguments, &known) != nil || len(known) > 64) {
			return nil, c.ErrInvalid
		}
		list := s.roomList(p.Node)
		if known == coopSum(list) {
			return []chatRoute(nil), nil
		}
		return list, nil
	}
	var ref struct{ Room string }
	if json.Unmarshal(r.Arguments, &ref) != nil {
		return nil, c.ErrInvalid
	}
	var t *chatThread
	if v, ok := s.chat.threads.Load(ref.Room); ok {
		direct := v.(*chatThread)
		if current, _ := s.chatPeer(direct.peer, true); current == ref.Room && current != "" {
			t = direct
		}
	} else if room, ok := s.mirrorRooms()[ref.Room]; ok && !slices.Contains(room.Path, p.Node) {
		t = room.thread
	}
	if t == nil {
		return nil, c.ErrDenied
	}
	switch r.Capability {
	case "directory.chat.owner.read":
		var q struct{ Room, Key string }
		if decodeLocal(r.Arguments, &q) != nil || !chatDigest.MatchString(q.Key) {
			return nil, c.ErrInvalid
		}
		return true, t.markRead(0, q.Key)
	case "directory.chat.owner.page":
		var q chatPageRequest
		if decodeLocal(r.Arguments, &q) != nil || q.After < 0 {
			return nil, c.ErrInvalid
		}
		t.Lock()
		defer t.Unlock()
		// A restored sender may rebuild a different commit order. Replay with
		// message-ID deduplication rather than skipping an unknown prefix.
		if q.After > len(t.published) || q.After > 0 && t.tips[q.After-1] != q.Tip {
			q.After = 0
		}
		delta := chatDelta{After: q.After, Tip: q.Tip}
		size := 0
		for _, key := range t.published[q.After:] {
			e, err := t.readLocked(key)
			if err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(e)
			size += len(raw)
			if size > 320<<10 || len(delta.Items) >= 48 {
				break
			}
			delta.Items = append(delta.Items, e)
			delta.Tip = t.tips[delta.After]
			delta.After++
		}
		return delta, nil
	case "directory.chat.owner.file":
		var q chatFileRequest
		if decodeLocal(r.Arguments, &q) != nil {
			return nil, c.ErrInvalid
		}
		key, _, _ := strings.Cut(q.Chunk.ID, ".")
		t.Lock()
		item, err := t.readLocked(coopSum([]any{0, q.Mine, key}))
		t.Unlock()
		if err != nil || q.Mine && item.State != "sent" {
			return nil, c.ErrDenied
		}
		block, err := t.fileChunk(q.Chunk, q.Mine)
		if errors.Is(err, c.ErrNotFound) && !q.Mine {
			// Pre-upgrade manifests may lack a local blob. Repair on demand
			// without withholding the remainder of the conversation.
			f, look := t.attachment(q.Chunk.ID, false)
			if look == nil {
				if _, repair := s.fetchChat(ctx, t, f, false); repair == nil && s.chatAllowed(p.Node) {
					return t.fileChunk(q.Chunk, false)
				}
			}
		}
		return block, err
	case "directory.chat.owner.submit":
		return s.acceptDelivery(t, p, r.Arguments, true)
	}
	return nil, c.ErrUnsupported
}

func (s *station) validRoute(v chatRoute, source string) bool {
	owner, id, ok := strings.Cut(v.Peer, "/")
	if !ok || id == "" || owner == "" || owner != v.Subject || owner == s.host.Owner || len(v.Peer) > 256 || !chatDigest.MatchString(v.Key) || v.Read != "" && !chatDigest.MatchString(v.Read) ||
		len(v.Path) == 0 || v.Path[len(v.Path)-1] != source || v.Count < 0 || v.Count > 0 && !chatDigest.MatchString(v.Tip) {
		return false
	}
	seen := map[string]bool{s.host.Node: true}
	for _, hop := range v.Path {
		if !strings.HasPrefix(hop, s.host.Owner+"/") || seen[hop] {
			return false
		}
		seen[hop] = true
	}
	return true
}

func (s *station) syncChat(ctx context.Context, peer string) error {
	pin := s.chatGrants()[peer]
	if pin == "" {
		return c.ErrDenied
	}
	b := &s.chat.mirrors
	b.mu.Lock()
	last := b.sources[peer]
	b.mu.Unlock()
	known := ""
	if last.Epoch == pin {
		previous := make([]chatRoute, 0, len(last.Rooms))
		for _, v := range last.Rooms {
			if len(v.Path) > 1 {
				v.Path = v.Path[:len(v.Path)-1]
				previous = append(previous, v)
				if t, err := s.mirrorThread(v.Key); err == nil {
					t.Lock()
					marker := t.markerLocked()
					t.Unlock()
					if marker != "" && marker != v.Read {
						var ok bool
						_ = s.ownerCall(ctx, peer, "read", struct{ Room, Key string }{v.Key, marker}, &ok)
					}
				}
			}
		}
		known = coopSum(previous)
	}
	var routes []chatRoute
	err := s.ownerCall(ctx, peer, "rooms", known, &routes)
	b.mu.Lock()
	b.offline[peer] = err != nil
	b.mu.Unlock()
	if err != nil {
		if errors.Is(err, c.ErrDenied) {
			s.dropChatSource(peer, pin)
		}
		return err
	}
	if routes == nil {
		return nil
	}
	cursors := map[string]chatRoute{}
	if last.Epoch == pin {
		for _, v := range last.Rooms {
			cursors[v.Key] = v
		}
	}
	list := make([]chatRoute, 0, len(routes))
	seen := map[string]bool{}
	for _, v := range routes {
		if !s.validRoute(v, peer) || seen[v.Key] {
			return c.ErrInvalid
		}
		seen[v.Key] = true
		old := cursors[v.Key]
		if old.Key != "" && (old.Subject != v.Subject || old.Peer != v.Peer) {
			return c.ErrConflict
		}
		v.Path = append(slices.Clone(v.Path), s.host.Node)
		v.Count, v.Tip, v.Read = old.Count, old.Tip, old.Read
		list = append(list, v)
	}
	if err := s.saveChatSource(peer, pin, list); err != nil {
		return err
	}
	var firstErr error
	for i, want := range routes {
		cur := &list[i]
		// Wait until the corresponding message is actually present on this
		// device. Incomplete pages are retried at the next digest exchange.
		if want.Read != "" && want.Read != cur.Read {
			if t, err := s.mirrorThread(cur.Key); err == nil && t.markRead(0, want.Read) == nil {
				cur.Read = want.Read
				if err := s.saveChatSource(peer, pin, list); err != nil {
					return err
				}
			}
		}
		if cur.Count == want.Count && cur.Tip == want.Tip {
			continue
		}
		room, ok := s.mirrorRooms()[cur.Key]
		if !ok || room.Subject != cur.Subject || room.Peer != cur.Peer {
			continue
		}
		// Another authorized path may be ahead of the preferred reply path.
		// If its entire prefix is already local, just advance its cursor.
		room.via = peer
		t := room.thread
		t.Lock()
		have := want.Count > 0 && want.Count <= len(t.tips) && t.tips[want.Count-1] == want.Tip
		t.Unlock()
		if have {
			cur.Count, cur.Tip = want.Count, want.Tip
			if err := s.saveChatSource(peer, pin, list); err != nil {
				return err
			}
			continue
		}
		// Bound one pass, so a large backlog cannot monopolize other contacts.
		for batch := 0; batch < 8 && cur.Tip != want.Tip; batch++ {
			var delta chatDelta
			if err := s.ownerCall(ctx, peer, "page", chatPageRequest{cur.Key, cur.Count, cur.Tip}, &delta); err != nil {
				firstErr = err
				break
			}
			if len(delta.Items) == 0 || delta.After < len(delta.Items) || !chatDigest.MatchString(delta.Tip) {
				firstErr = c.ErrInvalid
				break
			}
			if err := s.importChat(ctx, room, delta.Items); err != nil {
				firstErr = err
				break
			}
			cur.Count, cur.Tip = delta.After, delta.Tip
			if want.Read != "" && want.Read != cur.Read && t.markRead(0, want.Read) == nil {
				cur.Read = want.Read
			}
			if err := s.saveChatSource(peer, pin, list); err != nil {
				return err
			}
			if cur.Count >= want.Count {
				break
			}
		}
		if cur.Count < want.Count && firstErr == nil {
			// The bounded page batch stopped before the published tip.
			// Do not mark its digest complete.
			firstErr = c.ErrGap
		}
	}
	return firstErr
}

func (s *station) importChat(ctx context.Context, r chatRoom, items []chatEntry) error {
	for _, e := range items {
		if !validMessage(e.chatMessage) || e.Task != "" || e.At <= 0 || e.Mine && (e.From != s.host.Owner || e.State != "sent") || !e.Mine && (e.From != r.Subject || e.State != "") {
			return c.ErrInvalid
		}
		for _, f := range e.Attachments {
			if _, err := s.fetchChatFrom(ctx, r.thread, f, e.Mine, &r); err != nil && !errors.Is(err, c.ErrNotFound) {
				return err
			}
		}
		if !s.chatAllowed(r.via) {
			return c.ErrDenied
		}
		if err := s.chat.append(r.thread, e); err != nil {
			return err
		}
	}
	return nil
}

func (s *station) roomList(peer string) []chatRoute {
	rooms := s.shareableRooms(peer)
	list := make([]chatRoute, 0, len(rooms))
	for _, v := range rooms {
		item := v.chatRoute
		t := v.thread
		t.Lock()
		item.Read = t.markerLocked()
		item.Count = len(t.published)
		item.Tip = ""
		if item.Count > 0 {
			item.Tip = t.tips[item.Count-1]
		}
		t.Unlock()
		list = append(list, item)
	}
	slices.SortFunc(list, func(a, b chatRoute) int { return strings.Compare(a.Key, b.Key) })

	return list
}
func (s *station) chatSummary(peer string) string {
	list := s.roomList(peer)
	if len(list) == 0 {
		return "-"
	}
	return coopSum(list)
}

type roomHint struct {
	epoch, digest, applied string
	revision               uint64
	at                     time.Time
}

func (s *station) roomHint(peer, epoch, digest string) {
	b := &s.chat.mirrors
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hints == nil {
		b.hints = map[string]roomHint{}
	}
	old := b.hints[peer]
	if old.epoch != epoch {
		old = roomHint{epoch: epoch}
	}
	if old.digest != digest {
		delete(b.next, peer)
	}
	old.at = time.Now()
	old.digest = digest
	b.hints[peer] = old
}

// Advance read markers without waiting for the periodic legacy refresh.
// An in-flight fetch of an earlier marker cannot retire this change.
func (s *station) mirrorReadChanged() {
	b := &s.chat.mirrors
	b.mu.Lock()
	defer b.mu.Unlock()
	for peer, h := range b.hints {
		if len(b.sources[peer].Rooms) == 0 {
			continue
		}
		h.revision++
		h.applied = ""
		delete(b.next, peer)
		b.hints[peer] = h
	}
}
func (s *station) wakeMirrors(ctx context.Context) {
	b := &s.chat.mirrors
	grants := s.chatGrants()
	b.mu.Lock()
	defer b.mu.Unlock()
	for peer := range b.hints {
		if grants[peer] == "" {
			delete(b.hints, peer)
		}
	}
	for peer, pin := range grants {
		if b.busy[peer] || time.Now().Before(b.next[peer]) {
			continue
		}
		hint, ok := b.hints[peer]
		// Allow the first heartbeat to supply its digest before querying legacy peers.
		if !ok && b.next[peer].IsZero() {
			b.next[peer] = time.Now().Add(12 * time.Second)
			continue
		}
		fresh := ok && hint.epoch == pin && time.Since(hint.at) < 55*time.Second
		if fresh && hint.digest == "-" && len(b.sources[peer].Rooms) == 0 {
			continue
		}
		if fresh && hint.digest != "" && hint.applied == hint.digest && time.Since(b.next[peer]) < 45*time.Second {
			continue
		}
		b.busy[peer] = true
		go func() {
			err := s.syncChat(ctx, peer)
			b.mu.Lock()
			defer b.mu.Unlock()
			b.busy[peer] = false
			cur := b.hints[peer]
			if cur.epoch != hint.epoch || cur.digest != hint.digest || cur.revision != hint.revision {
				return
			}
			delay := 2 * time.Second
			if err != nil {
				delay = 8 * time.Second
			} else if fresh {
				cur.applied = hint.digest
				b.hints[peer] = cur
			}
			b.next[peer] = time.Now().Add(delay)
		}()
	}
}
