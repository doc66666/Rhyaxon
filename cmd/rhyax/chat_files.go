package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// A peer can read only an attachment in a message addressed to that exact
// pairing. Neither filenames nor caller-supplied digests are paths or grants.
type chatChunk struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
}

func chatFilename(name string) bool {
	return name != "" && len(name) <= 240 && utf8.ValidString(name) && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\\:") && strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}
func validMessage(m chatMessage) bool {
	if !messageID.MatchString(m.ID) || !utf8.ValidString(m.Text) || len(m.Text) > 128<<10 || len(m.Attachments) == 0 && strings.TrimSpace(m.Text) == "" {
		return false
	}
	var size int64
	for i, f := range m.Attachments {
		if f.ID != m.ID+"."+strconv.Itoa(i) || !chatFilename(f.Name) || !chatDigest.MatchString(f.Digest) || f.Bytes < 0 || f.Bytes > bridge.MaxFile {
			return false
		}
		size += f.Bytes
	}
	meta, _ := json.Marshal(m)
	// A delivery frame also carries a base64-encoded block.
	return size <= bridge.MaxFile && len(meta) <= 256<<10 && (len(m.Attachments) == 0 || len(meta) <= 192<<10)
}

func (t *chatThread) attachment(id string, mine bool) (chatFile, error) {
	message, _, _ := strings.Cut(id, ".")
	t.Lock()
	defer t.Unlock()
	e, err := t.readLocked(coopSum([]any{0, mine, message}))
	if err == nil && e.Mine == mine && validMessage(e.chatMessage) {
		for _, f := range e.Attachments {
			if f.ID == id {
				return f, nil
			}
		}
	}
	return chatFile{}, c.ErrDenied
}
func (t *chatThread) blob(f chatFile) string { return filepath.Join(t.dir, "files", f.Digest) }
func (t *chatThread) chunk(q chatChunk) ([]byte, error) {
	return t.fileChunk(q, true)
}
func (t *chatThread) fileChunk(q chatChunk, mine bool) ([]byte, error) {
	f, err := t.attachment(q.ID, mine)
	if err != nil {
		return nil, err
	}
	if q.Offset < 0 || q.Offset >= f.Bytes || q.Offset%bridge.ChunkSize != 0 {
		return nil, c.ErrInvalid
	}
	file, err := os.Open(t.blob(f))
	if err != nil {
		return nil, c.ErrNotFound
	}
	defer file.Close()
	buf := make([]byte, min(bridge.ChunkSize, f.Bytes-q.Offset))
	_, err = file.ReadAt(buf, q.Offset)
	return buf, err
}

func (s *station) fetchChat(ctx context.Context, t *chatThread, f chatFile, mine bool) (string, error) {
	if strings.HasPrefix(t.peer, "@") {
		room, ok := s.mirrorRoom(t.peer, t.epoch)
		if !ok {
			return "", c.ErrDenied
		}
		return s.fetchChatFrom(ctx, t, f, mine, &room)
	}
	return s.fetchChatFrom(ctx, t, f, mine, nil)
}
func (s *station) fetchChatFrom(ctx context.Context, t *chatThread, f chatFile, mine bool, copy *chatRoom) (target string, result error) {
	path := t.blob(f)
	if validChatBlob(path, f) {
		return path, nil
	}
	if copy == nil && mine {
		return "", c.ErrNotFound
	}
	if _, busy := t.downloads.LoadOrStore(path, true); busy {
		return "", c.ErrBusy
	}
	defer t.downloads.Delete(path)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	// A cancelled fetch resumes at a complete chunk boundary. A corrupt partial
	// is discarded only after checking the digest of the entire file.
	part := path + ".part"
	file, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	offset := min(info.Size(), f.Bytes)
	if offset < f.Bytes {
		offset -= offset % bridge.ChunkSize
	}
	if err = file.Truncate(offset); err != nil {
		return "", err
	}
	digest := sha256.New()
	if _, err = io.Copy(digest, file); err != nil {
		return "", err
	}
	progress := s.transfers.start(t.epoch+"/fetch/"+f.ID, t.peer, f.Name, "接收", f.Bytes)
	defer func() { progress.finish(result) }()
	for offset < f.Bytes {
		progress.advance(offset)
		var data []byte
		if copy != nil {
			if !s.chatAllowed(copy.via) {
				return "", c.ErrDenied
			}
			err = s.ownerCall(ctx, copy.via, "file", chatFileRequest{Room: copy.Key, Mine: mine, Chunk: chatChunk{f.ID, offset}}, &data)
		} else {
			if current, _ := s.chatPeer(t.peer, true); current != t.epoch {
				return "", c.ErrDenied
			}
			err = s.host.Call(ctx, s.link, t.peer, bridge.Share{Task: "directory"}, "directory.chat.read", chatChunk{f.ID, offset}, &data)
		}
		if err != nil {
			return "", err
		}

		if int64(len(data)) != min(bridge.ChunkSize, f.Bytes-offset) {
			return "", c.ErrInvalid
		}
		if _, err = file.Write(data); err != nil {
			return "", err
		}
		digest.Write(data)
		offset += int64(len(data))
	}
	if err = file.Close(); err != nil {
		return "", err
	}
	if hex.EncodeToString(digest.Sum(nil)) != f.Digest {
		os.Remove(part)
		return "", c.ErrConflict
	}
	return path, os.Rename(part, path)
}

// Stage the entire local submission before publishing any item to the outbox.
func (s *station) submitChat(w http.ResponseWriter, r *http.Request, t *chatThread) error {
	r.Body = http.MaxBytesReader(w, r.Body, bridge.MaxFile+(512<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		return c.ErrInvalid
	}
	m := chatMessage{ID: r.URL.Query().Get("id")}
	if !messageID.MatchString(m.ID) {
		return c.ErrInvalid
	}
	var staged []string
	defer func() {
		for _, name := range staged {
			os.Remove(name)
		}
	}()
	total := int64(0)
	metaBytes := 0
	for {
		p, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return c.ErrInvalid
		}
		if p.FormName() == "text" {
			raw, err := io.ReadAll(io.LimitReader(p, (128<<10)+1))
			if err != nil || len(raw) > 128<<10 {
				return c.ErrInvalid
			}
			m.Text = string(raw)
			continue
		}
		if p.FormName() != "file" || !chatFilename(p.FileName()) {
			return c.ErrInvalid
		}
		dir := filepath.Join(t.dir, "files")
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(dir, ".upload-*")
		if err != nil {
			return err
		}
		staged = append(staged, tmp.Name())
		digest := sha256.New()
		n, err := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(p, bridge.MaxFile-total+1))
		if err == nil {
			err = tmp.Sync()
		}
		if closeErr := tmp.Close(); err != nil || closeErr != nil || n+total > bridge.MaxFile {
			return c.ErrInvalid
		}
		total += n
		f := chatFile{m.ID + "." + strconv.Itoa(len(m.Attachments)), p.FileName(), n, hex.EncodeToString(digest.Sum(nil))}
		raw, _ := json.Marshal(f)
		metaBytes += len(raw)
		if metaBytes > 256<<10 {
			return c.ErrInvalid
		}
		m.Attachments = append(m.Attachments, f)
	}
	if !validMessage(m) {
		return c.ErrInvalid
	}
	if _, err := s.chatRoom(t.peer, t.epoch, true); err != nil {
		return c.ErrDenied
	}
	for i, name := range staged {
		path := t.blob(m.Attachments[i])
		if _, err = os.Stat(path); err != nil {
			if err = os.Rename(name, path); err != nil {
				return err
			}
		}
	}
	return s.chat.append(t, chatEntry{chatMessage: m, Mine: true, From: s.host.Owner})
}

func (s *station) chatAPI(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind, op := q.Get("kind"), q.Get("op")
	// Custom header also protects multipart submits from simple cross-site forms.
	if r.Header.Get("X-Rhyaxon-Chat") != "1" || kind != "direct" && kind != "nodes" || kind == "nodes" && op != "history" {
		respond(w, nil, c.ErrDenied)
		return
	}
	t, err := s.chatRoom(q.Get("peer"), q.Get("epoch"), kind == "direct")
	if err != nil {
		respond(w, nil, err)
		return
	}
	switch op {
	case "read":
		n, _ := strconv.Atoi(q.Get("count"))
		err := t.markRead(n, "")
		if err == nil {
			s.mirrorReadChanged()
		}
		respond(w, true, err)
	case "retry":
		respond(w, true, s.chat.retry(t, q.Get("id")))
	case "history":
		before, _ := strconv.Atoi(q.Get("before"))
		page, err := t.page(kind == "nodes", before)
		respond(w, page, err)
	case "send":
		err = s.submitChat(w, r, t)
		respond(w, err == nil, err)
	case "file":
		mine := q.Get("mine") == "true"
		f, err := t.attachment(q.Get("id"), mine)
		if err != nil {
			respond(w, nil, err)
			return
		}
		path, err := s.fetchChat(r.Context(), t, f, mine)
		if err != nil {
			respond(w, nil, err)
			return
		}
		if _, err := s.chatRoom(t.peer, t.epoch, true); err != nil {
			respond(w, nil, c.ErrDenied)
			return
		}
		src, err := os.Open(path)
		if err != nil {
			respond(w, nil, err)
			return
		}
		defer src.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename=message.bin")
		w.Header().Set("Content-Length", fmt.Sprint(f.Bytes))
		io.Copy(w, src)
	default:
		respond(w, nil, c.ErrUnsupported)
	}
}
