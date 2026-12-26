package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// A delivery commits only after the recipient has the bytes. Asking for the
// first missing block also handles a lost response or a sender restart.
const chatBlock = 128 << 10

type chatDelivery struct {
	Room    string      `json:"room,omitempty"`
	Message chatMessage `json:"message"`
	Index   int         `json:"index,omitempty"`
	Offset  int64       `json:"offset,omitempty"`
	Data    []byte      `json:"data,omitempty"`
}
type chatAck struct {
	ID     string
	State  string
	Index  int
	Offset int64
}

func (s *station) deliverChat(ctx context.Context, t *chatThread, m chatMessage) (result error) {
	var progress []*transferProgress
	for _, f := range m.Attachments {
		progress = append(progress, s.transfers.start(t.epoch+"/send/"+f.ID, t.peer, f.Name, "发送", f.Bytes))
	}
	defer func() {
		for _, p := range progress {
			p.finish(result)
		}
	}()

	peer, op := t.peer, "directory.chat.deliver"
	packet := chatDelivery{Message: m}
	if strings.HasPrefix(peer, "@") {
		room, ok := s.mirrorRoom(peer, t.epoch)
		if !ok {
			return c.ErrDenied
		}
		peer, op, packet.Room = room.via, "directory.chat.owner.submit", room.Key
	}
	// Keep compatibility with installed text-only receivers.
	if packet.Room == "" && len(m.Attachments) == 0 {
		var id string
		if err := s.host.Call(ctx, s.link, peer, bridge.Share{Task: "directory"}, "directory.chat", m, &id); err != nil {
			return err
		}
		if id != m.ID {
			return c.ErrOffline
		}
		return nil
	}
	for {
		if packet.Room != "" {
			if r, ok := s.mirrorRoom(t.peer, t.epoch); !ok || r.via != peer {
				return c.ErrOffline
			}
		} else if current, _ := s.chatPeer(peer, true); current != t.epoch {
			return c.ErrDenied
		}
		var ack chatAck
		if err := s.host.Call(ctx, s.link, peer, bridge.Share{Task: "directory"}, op, packet, &ack); err != nil {
			return err
		}
		if ack.ID != m.ID {
			return c.ErrConflict
		}
		switch ack.State {
		case "sent":
			return nil
		case "out":
			return c.ErrBusy
		case "failed":
			return c.ErrDenied
		case "need":
		default:
			return c.ErrInvalid
		}
		if ack.Index < 0 || ack.Index >= len(m.Attachments) || ack.Offset < 0 || ack.Offset%chatBlock != 0 ||
			len(packet.Data) > 0 && (ack.Index < packet.Index || ack.Index == packet.Index && ack.Offset <= packet.Offset) {
			return c.ErrInvalid
		}
		f := m.Attachments[ack.Index]
		for _, p := range progress[:ack.Index] {
			p.finish(nil)
		}
		progress[ack.Index].advance(ack.Offset)
		if ack.Offset >= f.Bytes {
			return c.ErrInvalid
		}
		file, err := os.Open(t.blob(f))
		if err != nil {
			return err
		}
		packet.Index, packet.Offset = ack.Index, ack.Offset
		packet.Data = make([]byte, min(chatBlock, f.Bytes-ack.Offset))
		_, err = file.ReadAt(packet.Data, ack.Offset)
		file.Close()
		if err != nil {
			return err
		}
	}
}

func (s *station) acceptDelivery(t *chatThread, p c.Principal, raw []byte, relay bool) (response any, result error) {
	var q chatDelivery
	if decodeLocal(raw, &q) != nil || !validMessage(q.Message) || !relay && q.Room != "" || len(q.Data) > chatBlock {
		return nil, c.ErrInvalid
	}
	m := q.Message
	ack := chatAck{ID: m.ID, State: "sent"}
	t.stage.Lock()
	defer t.stage.Unlock()
	// Only digests from a validated manifest can name staged content.
	for i, f := range m.Attachments {
		path := t.blob(f)
		if info, err := os.Stat(path); err == nil && info.Size() == f.Bytes {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		part := path + ".incoming"
		progress := s.transfers.incoming(t.epoch+"/recv/"+f.ID, t.peer, f.Name, f.Bytes)
		defer func() {
			if result != nil {
				progress.finish(result)
			}
		}()
		var offset int64
		if info, err := os.Stat(part); err == nil {
			offset = min(info.Size(), f.Bytes)
			if offset < f.Bytes {
				offset -= offset % chatBlock
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		progress.advance(offset)
		if offset < f.Bytes && (len(q.Data) == 0 || q.Index != i || q.Offset != offset) {
			ack.State, ack.Index, ack.Offset = "need", i, offset
			return ack, nil
		}
		file, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		if err = file.Truncate(offset); err == nil && offset < f.Bytes {
			if int64(len(q.Data)) != min(chatBlock, f.Bytes-offset) {
				file.Close()
				return nil, c.ErrInvalid
			}
			_, err = file.WriteAt(q.Data, offset)
			offset += int64(len(q.Data))
		}
		if err == nil && offset == f.Bytes {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		progress.advance(offset)
		if offset < f.Bytes {
			ack.State, ack.Index, ack.Offset = "need", i, offset
			return ack, nil
		}
		if !validChatBlob(part, f) {
			os.Remove(part)
			return nil, c.ErrConflict
		}
		if err = os.Rename(part, path); err != nil {
			return nil, err
		}
		progress.finish(nil)
	}
	if relay {
		if !s.chatAllowed(p.Node) {
			return nil, c.ErrDenied
		}
		if err := s.chat.append(t, chatEntry{chatMessage: m, From: s.host.Owner, Mine: true}); err != nil {
			return nil, err
		}
		t.Lock()
		entry, err := t.readLocked(coopSum([]any{0, true, m.ID}))
		t.Unlock()
		ack.State = entry.State
		return ack, err
	}
	return ack, s.chat.append(t, chatEntry{chatMessage: m, From: p.Subject})
}

func validChatBlob(path string, f chatFile) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(h, file)
	return err == nil && n == f.Bytes && hex.EncodeToString(h.Sum(nil)) == f.Digest
}
