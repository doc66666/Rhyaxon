package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	yamux "github.com/libp2p/go-yamux/v5"
)

// A directory entry is a user-issued, reusable CONTACT invitation. No
// address book, IP hints, device capabilities or owner's subnet offer.
type ContactCard struct {
	Name      string     `json:"name"`
	Invite    Invitation `json:"invite"`
	Signature []byte     `json:"signature"`
}

func contactNameOK(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 64 && strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) < 0
}
func (c ContactCard) preimage() []byte {
	var b bytes.Buffer
	writeString(&b, "rhyaxon/contact-card/v1")
	writeString(&b, c.Name)
	writeBytes(&b, c.Invite.Signature)
	return b.Bytes()
}
func (c ContactCard) Valid(now time.Time) bool {
	i := c.Invite
	return contactNameOK(c.Name) && i.JoinerAudience == "member" && len(i.Inviter.Addresses) == 0 && now.Before(i.ExpiresAt) && CheckInvitation(i, now) == nil && ed25519.Verify(i.Inviter.PublicKey, c.preimage(), c.Signature)
}

type directoryRequest struct {
	Action string
	Card   *ContactCard `json:",omitempty"`
}
type directoryReply struct {
	Cards []ContactCard
	Self  *ContactCard
}

func (h *lighthouse) directory(from *reservation, stream io.ReadWriter) {
	var q directoryRequest
	if from.trial != nil || json.NewDecoder(io.LimitReader(stream, 8192)).Decode(&q) != nil {
		return
	}
	now := time.Now()
	if q.Action == "show" && (q.Card == nil || !bytes.Equal(q.Card.Invite.Inviter.PublicKey, from.key) || !q.Card.Valid(now)) {
		return
	}
	var reply directoryReply
	h.mu.Lock()
	if h.members[string(from.key)] != from || !now.Before(from.expires) {
		h.mu.Unlock()
		return
	}
	switch q.Action {
	case "show":
		from.card = q.Card
	case "hide":
		from.card = nil
	case "list":
		for _, r := range h.members {
			if r != from && r.card != nil && r.trial == nil && now.Before(r.expires) && now.Before(r.card.Invite.ExpiresAt) {
				reply.Cards = append(reply.Cards, *r.card)
			}
		}
	default:
		h.mu.Unlock()
		return
	}
	if from.card != nil && now.Before(from.card.Invite.ExpiresAt) {
		reply.Self = from.card
	}
	h.mu.Unlock()
	_ = json.NewEncoder(stream).Encode(reply)
}

type savedCode struct {
	Code   string      `json:"code"`
	Card   ContactCard `json:"card"`
	Server []byte      `json:"server"`
}
type contactBoard struct {
	sync.Mutex
	public *ContactCard
	server []byte
}

func (n *Node) newCard(name string, public bool) (*ContactCard, error) {
	if !contactNameOK(name) {
		return nil, errors.New("请输入 1 到 64 个字的显示名称")
	}
	inv, err := n.CreateInvitation(entryTTL, "member")
	if err != nil {
		return nil, err
	}
	inv.Inviter.Addresses = nil
	inv.Signature = ed25519.Sign(n.identity.PrivateKey, invitationPreimage(*inv))
	card := &ContactCard{Name: name, Invite: *inv}
	card.Signature = ed25519.Sign(n.identity.PrivateKey, card.preimage())
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	n.pending[inv.ID] = *inv
	if n.autoReply == nil {
		n.autoReply = make(map[string]bool)
	}
	n.autoReply[inv.ID] = true
	if public {
		delete(n.pending, n.publicOffer)
		delete(n.autoReply, n.publicOffer)
		n.publicOffer = inv.ID
	} else if err := n.saveContactsLocked(""); err != nil {
		delete(n.pending, inv.ID)
		delete(n.autoReply, inv.ID)
		return nil, err
	}
	return card, nil
}
func directoryCall(ctx context.Context, s *yamux.Session, q directoryRequest) (directoryReply, error) {
	var out directoryReply
	if s == nil {
		return out, errors.New("正在连接灯塔")
	}
	ctx, stop := context.WithTimeout(ctx, lightHandshake)
	defer stop()
	stream, err := s.OpenStream(ctx)
	if err != nil {
		return out, err
	}
	defer stream.Close()
	end, _ := ctx.Deadline()
	_ = stream.SetDeadline(end)
	if _, err = stream.Write([]byte{lightDirectory}); err == nil {
		err = json.NewEncoder(stream).Encode(q)
	}
	if err == nil {
		err = json.NewDecoder(io.LimitReader(stream, 2<<20)).Decode(&out)
	}
	if err != nil {
		return directoryReply{}, err
	}
	return out, nil
}

// Only the primary registration may advertise the card. Never copy
// visibility to a backup or a replacement lighthouse.
func (l *lightClient) relist(ctx context.Context, s *yamux.Session) {
	n := l.w.node
	if l != l.w.lights[0] {
		return
	}
	n.board.Lock()
	defer n.board.Unlock()
	if c := n.board.public; c != nil && c.Valid(n.now()) && bytes.Equal(l.access().PublicKey, n.board.server) && s == l.current() {
		_, _ = directoryCall(ctx, s, directoryRequest{"show", c})
	}
}

type ContactView struct {
	Cards   []ContactCard `json:"cards"`
	Public  *ContactCard  `json:"public,omitempty"`
	Private *savedCode    `json:"private,omitempty"`
	Status  string        `json:"status"`
}

func (n *Node) Contacts(ctx context.Context, file, op, name string) (ContactView, error) {
	n.board.Lock()
	defer n.board.Unlock()
	var view ContactView
	a, err := readLight(file)
	if err != nil {
		return view, errors.New("请先接入灯塔")
	}
	path := filepath.Join(n.cfg.Dir, "contact-code.json")
	var saved savedCode
	data, _ := os.ReadFile(path)
	if decodeStrict(data, &saved) == nil && saved.Card.Valid(n.now()) && bytes.Equal(saved.Server, a.PublicKey) && bytes.Equal(saved.Card.Invite.Inviter.PublicKey, n.identity.PublicKey) && n.activeContact(saved.Card.Invite.ID) {
		view.Private = &saved
	}
	if op == "code" && view.Private == nil {
		c, err := n.newCard(name, false)
		if err != nil {
			return view, err
		}
		key := make([]byte, 16)
		_, err = rand.Read(key)
		if err == nil {
			box, e := boxFor(key)
			if e != nil {
				err = e
			} else {
				slot := sumEntry(key)
				body, _ := json.Marshal(c)
				_, err = callEntry(ctx, file, entryRequest{Op: "publish", Slot: slot, Until: c.Invite.ExpiresAt, Body: box.Seal(nil, nil, body, slot)})
			}
		}
		saved = savedCode{entryCode("CT1-", key), *c, a.PublicKey}
		if err == nil {
			err = writeJSONAtomic(path, saved, 0600)
		}
		if err != nil {
			n.CancelOwnInvitation(c.Invite.ID)
			return view, err
		}
		view.Private = &saved
	}
	if op == "revoke" && view.Private != nil {
		if !n.CancelOwnInvitation(saved.Card.Invite.ID) {
			return view, errors.New("无法撤销联系码")
		}
		_ = os.Remove(path)
		view.Private = nil
		if k, e := decodeCode(saved.Code, "CT1-", 16); e == nil {
			_, _ = callEntry(ctx, file, entryRequest{Op: "cancel", Slot: sumEntry(k)})
		}
	}
	if op == "hide" || !bytes.Equal(n.board.server, a.PublicKey) {
		n.hideCard()
	}
	// A transient disconnect must not remove the user's off switch.
	if card := n.board.public; card != nil && card.Valid(n.now()) && n.activeContact(card.Invite.ID) {
		view.Public = card
	}
	w := n.publicNet()
	if w == nil || len(w.lights) == 0 || !bytes.Equal(w.lights[0].access().PublicKey, a.PublicKey) {
		view.Status = "offline"
		return view, nil
	}
	l := w.lights[0]
	session := l.current()
	if session == nil {
		view.Status = "offline"
		return view, nil
	}
	if op == "show" || op == "hide" {
		var card *ContactCard
		if op == "show" {
			card, err = n.newCard(name, true)
			if err != nil {
				return view, err
			}
			n.board.public = card
			n.board.server = bytes.Clone(a.PublicKey)
		}
		if _, err = directoryCall(ctx, session, directoryRequest{op, card}); err != nil {
			n.hideCard()
			view.Public = nil
			view.Status = "unavailable"
			return view, nil
		}
	}
	view.Public = n.board.public
	if view.Public != nil && (!view.Public.Valid(n.now()) || !n.activeContact(view.Public.Invite.ID)) {
		view.Public = nil
	}
	reply, err := directoryCall(ctx, session, directoryRequest{Action: "list"})
	if err != nil {
		view.Status = "unavailable"
		return view, nil
	}
	view.Status = "ready"
	view.Public = nil
	if c := reply.Self; c != nil && c.Valid(n.now()) && bytes.Equal(c.Invite.Inviter.PublicKey, n.identity.PublicKey) && n.activeContact(c.Invite.ID) {
		view.Public = c
	}
	for _, c := range reply.Cards {
		if c.Valid(n.now()) && c.Invite.Inviter.Subject != n.identity.Subject && !bytes.Equal(c.Invite.Inviter.PublicKey, n.identity.PublicKey) {
			view.Cards = append(view.Cards, c)
		}
	}
	slices.SortFunc(view.Cards, func(a, b ContactCard) int {
		if cmp := strings.Compare(a.Name, b.Name); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Invite.Inviter.Node, b.Invite.Inviter.Node)
	})
	return view, nil
}
func (n *Node) activeContact(id string) bool {
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	return n.autoReply[id] && n.pending[id].JoinerAudience == "member"
}
func (n *Node) hideCard() {
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	delete(n.pending, n.publicOffer)
	delete(n.autoReply, n.publicOffer)
	n.publicOffer = ""
	n.board.public = nil
	n.board.server = nil
}
func ReadContact(ctx context.Context, file, code string) (ContactCard, error) {
	var c ContactCard
	k, err := decodeCode(code, "CT1-", 16)
	if err != nil {
		return c, err
	}
	slot := sumEntry(k)
	reply, err := callEntry(ctx, file, entryRequest{Op: "view", Slot: slot})
	if err != nil {
		return c, err
	}
	box, err := boxFor(k)
	if err != nil {
		return c, err
	}
	body, err := box.Open(nil, nil, reply.Body, slot)
	if err != nil || decodeStrict(body, &c) != nil || !c.Valid(time.Now()) {
		return ContactCard{}, errors.New("联系码已失效")
	}
	return c, nil
}
