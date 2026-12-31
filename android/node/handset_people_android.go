//go:build android && mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// User actions on the private phone pipe. No station operation is forwarded
// from a model or remote peer. The full local ID and pairing epoch are checked
// on every write, even after returning from the system picker.
type phonePeopleRequest struct {
	Op, Node, Peer, Epoch, Key, Text, ID, Origin, Digest, Target string
	Round                                                        int
	Inherit                                                      bool
	Files                                                        []string
	Before                                                       int
	Mine                                                         bool
	Payload                                                      json.RawMessage
}

type phoneContact struct {
	Node    string `json:"node"`
	Ref     string `json:"ref"`
	Name    string `json:"name"`
	Epoch   string `json:"epoch"`
	Online  bool   `json:"online"`
	Pending bool   `json:"pending"`
	Route   string `json:"route"`
	Family  string `json:"family,omitempty"`
	Sample  any    `json:"sample,omitempty"`
	Version uint64 `json:"version"`
	Unread  uint64 `json:"unread"`
}

func handsetPeople(ctx context.Context, s *station, raw json.RawMessage) (any, error) {
	var q phonePeopleRequest
	invalid := errors.New("联系状态已变化，请刷新后重试")
	if decodeLocal(raw, &q) != nil || q.Node != s.host.Node || s.leaving.Load() {
		return nil, invalid
	}
	switch q.Op {
	case "list", "show", "hide", "code", "revoke", "lookup", "add":
		a := request{Op: "contacts." + q.Op, ID: s.host.Node, Material: q.Text}
		if q.Op == "add" {
			a.Payload = q.Payload
		}
		return s.action(ctx, a)
	case "invite", "acceptContact", "complete":
		return s.action(ctx, request{Op: q.Op, Payload: q.Payload})
	case "diagnostics":
		reported := map[string]uint64{}
		if w := s.link.(*meshLink).WANStatus(); w != nil {
			for key, value := range map[string]uint64{"pathTrials": w.PathTrials, "pathPromotions": w.PathPromotions, "pathRollbacks": w.PathRollbacks, "interactiveRelays": w.InteractiveRelays} {
				if value > 0 {
					reported[key] = value
				}
			}
		}
		return reported, nil
	case "inbox":
		n, err := s.action(ctx, request{Op: "network", ID: "visible"})
		if err != nil {
			return nil, err
		}
		net := n.(localNetwork)
		pending := s.link.(*meshLink).HandsetPendingContacts()
		rows := []phoneContact{}
		for _, p := range net.Peers {
			epoch, _ := s.chatPeer(p.Node, true)
			if epoch == "" || p.ChatEpoch != epoch {
				continue
			}
			rows = append(rows, phoneContact{p.Node, mobileRef(p.Node), p.DisplayName, epoch, p.Online || p.Connected, pending[p.Node], p.Route, p.DirectFamily, p.Sample, p.ChatVersion, p.Incoming - min(p.ReadCount, p.Incoming)})
		}
		return rows, nil
	case "jobs":
		payload, _ := json.Marshal(coopCommand{Text: q.Text})
		return s.action(ctx, request{Op: "coop.list", Payload: payload})
	case "pause", "resume", "stop", "exit", "decline", "addNote", "next", "replace", "jobFile", "fetch", "site":
		return phoneJob(ctx, s, q)
	case "history", "send", "save", "retry", "delegate", "profile":
	default:
		return nil, invalid
	}
	epoch, _ := s.chatPeer(q.Peer, true)
	if q.Epoch == "" || epoch != q.Epoch {
		return nil, invalid
	}
	t, err := s.chatRoom(q.Peer, q.Epoch, true)
	if err != nil {
		return nil, invalid
	}
	switch q.Op {
	case "history":
		n := t.incoming.Load()
		page, err := t.page(false, q.Before)
		if err == nil && q.Before == 0 && n > t.readCount.Load() {
			if t.markRead(int(n), "") == nil {
				s.mirrorReadChanged()
			}
		}
		return page, err
	case "send":
		if err := phoneSubmitChat(s, t, q); err != nil {
			return nil, err
		}
		return true, nil
	case "retry":
		return true, s.chat.retry(t, q.ID)
	case "profile":
		return s.action(ctx, request{Op: "coop.profile", Peer: q.Peer})
	case "delegate":
		// Simple delegates run on the recipient. A joint job would require the
		// originating handset to run an executor, which it intentionally lacks.
		if strings.TrimSpace(q.Text) == "" || len(q.Text) > 8000 {
			return nil, errors.New("请填写委托要求（最多 8000 字节）")
		}
		data, _ := json.Marshal(coopCommand{Mode: "simple", Goal: q.Text, Parties: []coopParty{{Peer: q.Peer}}})
		return s.action(ctx, request{Op: "coop.start", Payload: data})
	case "save":
		if !mobileMessageKey.MatchString(q.Key) {
			return nil, invalid
		}
		f, err := t.attachment(q.ID, q.Mine)
		if err != nil {
			return nil, invalid
		}
		path, err := s.fetchChat(ctx, t, f, q.Mine)
		if err != nil {
			return nil, errors.New("暂时无法下载，请在双方在线时重试")
		}
		if _, err = s.chatRoom(q.Peer, q.Epoch, true); err != nil {
			return nil, invalid
		}
		src, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer src.Close()
		dst, err := os.OpenFile(filepath.Join(os.TempDir(), "received-"+q.Key), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, errors.New("无法创建附件副本")
		}
		n, err := io.Copy(dst, src)
		if closeErr := dst.Close(); err != nil || closeErr != nil || n != f.Bytes {
			os.Remove(dst.Name())
			return nil, errors.New("未能完整读取附件")
		}
		return true, nil
	}
	return nil, invalid
}

// Stream the original bytes to the same multipart handler as the desktop,
// which enforces aggregate size, metadata, hash and message-id checks.
func phoneSubmitChat(s *station, t *chatThread, q phonePeopleRequest) error {
	if len(q.Text) > 128<<10 || !mobileMessageKey.MatchString(q.Key) {
		return errors.New("请检查消息正文和长度（最多 128 KiB）")
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	r := httptest.NewRequest("POST", "/api/chat?id="+q.Key, pr)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	done := make(chan error, 1)
	go func() {
		err := mw.WriteField("text", q.Text)
		for _, id := range q.Files {
			if err != nil {
				break
			}
			meta, src, e := rhyax.ContactPick(t.epoch, id)
			if e != nil {
				err = e
				break
			}
			var dest io.Writer
			dest, err = mw.CreateFormFile("file", meta.Name)
			if err == nil {
				_, err = io.Copy(dest, src)
			}
			src.Close()
		}
		if err == nil {
			err = mw.Close()
		}
		pw.CloseWithError(err)
		done <- err
	}()
	err := s.submitChat(httptest.NewRecorder(), r, t)
	pr.Close()
	if sendErr := <-done; err != nil || sendErr != nil {
		return errors.New("未能发送，请检查配对、文件名和附件大小（合计最多 64 MiB）")
	}
	return nil
}
