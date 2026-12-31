package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

var errHandoff = errors.New("上轮成果缺失、已变更或无法校验，请恢复原件或取消继承后重新发起")

type coopFile struct {
	Name, Hash string
	Size       int
}

var coopBlocks = regexp.MustCompile("(?ms)^```(csv|json|txt|markdown|svg|html|go|py|ts|js|sql|xml|yaml)\\s*\\r?\\n(.*?)^```")

// Only decode inert inline payloads. Never follow an external or local path
// supplied by a model. Preserve literal '+' in CSV numbers and formulas.
var coopInline = regexp.MustCompile(`(?i)\(data:(text/csv|text/plain|application/json|image/png|image/jpeg|image/webp)(;charset=utf-8)?(;base64)?,([^\r\n)]+)\)`)

func (s *station) coopDeliverLocked(j *coopJob) {
	base := s.coop.dir
	if base == "" {
		return
	}
	dir := filepath.Join(base, "deliveries", j.Spec.ID)
	if os.MkdirAll(dir, 0700) != nil {
		j.Reason = "无法创建交付目录"
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		j.Reason = "无法打开交付目录"
		return
	}
	defer root.Close()
	write := func(name, text string) {
		f, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return
		}
		_, e = io.WriteString(f, text)
		if x := f.Close(); e == nil && x == nil {
			j.Files = append(j.Files, coopFile{name, fmt.Sprintf("%x", sha256.Sum256([]byte(text))), len(text)})
		}
	}
	if len(j.Files) > 0 {
		return
	}
	write("result.md", j.Answer)
	j.Answer = coopInline.ReplaceAllStringFunc(j.Answer, func(raw string) string {
		m := coopInline.FindStringSubmatch(raw)
		if len(j.Files) >= 16 || len(m) != 5 {
			return raw
		}
		kind := strings.ToLower(m[1])
		text, e := url.PathUnescape(m[4])
		if e != nil {
			return raw
		}
		if m[3] != "" {
			binary, err := base64.StdEncoding.DecodeString(text)
			if err != nil {
				return raw
			}
			text = string(binary)
		}
		if len(text) == 0 {
			return raw
		}
		if strings.HasPrefix(kind, "image/") {
			if http.DetectContentType([]byte(text)) != kind {
				return raw
			}
		} else if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			return raw
		}
		ext := map[string]string{"text/csv": "csv", "text/plain": "txt", "application/json": "json", "image/png": "png", "image/jpeg": "jpg", "image/webp": "webp"}[kind]
		name := "result-" + strconv.Itoa(len(j.Files)) + "." + ext
		count := len(j.Files)
		write(name, text)
		if len(j.Files) == count {
			return raw
		}
		return "（见附件 " + name + "）"
	})
	for i, m := range coopBlocks.FindAllStringSubmatch(j.Answer, 12) {
		ext := m[1]
		if ext == "markdown" {
			ext = "md"
		}
		write("part-"+strconv.Itoa(i+1)+"."+ext, m[2])
	}
	if len(j.Files) == 0 {
		j.Reason = "文件未保存，仍可查看文本结果"
	}
}

func (s *station) coopPath(id, name string) (string, coopFile, error) {
	s.coop.Lock()
	defer s.coop.Unlock()
	j := s.coop.state.Jobs[id]
	if j == nil || !filepath.IsLocal(id) || filepath.Base(id) != id || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return "", coopFile{}, c.ErrDenied
	}
	files := slices.Concat(j.Files, j.Versions)
	idx := slices.IndexFunc(files, func(f coopFile) bool { return f.Name == name })
	if idx < 0 {
		return "", coopFile{}, c.ErrDenied
	}
	return filepath.Join(s.coop.dir, "deliveries", id), files[idx], nil
}
func readCoopFile(dir string, f coopFile) ([]byte, error) {
	if !filepath.IsLocal(f.Name) || filepath.Base(f.Name) != f.Name {
		return nil, c.ErrDenied
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	raw, err := root.ReadFile(f.Name)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != f.Hash {
		return nil, c.ErrConflict
	}
	return raw, nil
}

// A new round gets only the published result, never hidden versions, peer
// attachments, paths in prose or an entire task directory. Freeze the bytes in
// the new job so a retry cannot silently pick up a different local file.
func (s *station) inheritOutputs(j, prev *coopJob) error {
	if prev.Phase != "done" {
		// An interrupted round may be reassigned before producing any files.
		for _, h := range prev.Inherited {
			raw, err := s.output(prev.Spec.ID, h)
			if err != nil {
				return err
			}
			if err := s.cacheOutput(j.Spec.ID, h, raw); err != nil {
				return err
			}
		}
		j.Inherited = slices.Clone(prev.Inherited)
		j.HandoffNames = slices.Clone(prev.HandoffNames)
		return nil
	}
	if !validCoopID.MatchString(prev.Spec.ID) {
		return c.ErrDenied
	}
	dir := filepath.Join(s.coop.dir, "deliveries", prev.Spec.ID)
	for _, f := range prev.Files {
		if slices.ContainsFunc(prev.Attachments, func(a coopAttachment) bool { return a.Local == f.Name }) {
			continue
		}
		body, err := readCoopFile(dir, f)
		if err != nil {
			return errHandoff
		}
		raw, h, err := (rhyax.StepFiles{f.Name: body}).Pack()
		if err != nil {
			return errHandoff
		}
		if err := s.cacheOutput(j.Spec.ID, h, raw); err != nil {
			return err
		}
		j.Inherited = append(j.Inherited, h)
		j.HandoffNames = append(j.HandoffNames, f.Name)
	}
	return nil
}

func (s *station) coopDownload(w http.ResponseWriter, r *http.Request) {
	dir, f, err := s.coopPath(r.URL.Query().Get("id"), r.URL.Query().Get("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	raw, err := readCoopFile(dir, f)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename="+f.Name)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(raw)
}
func (s *station) revealCoop(id, name string) error {
	dir, _, err := s.coopPath(id, name)
	if err != nil {
		return err
	}
	program := "xdg-open"
	switch runtime.GOOS {
	case "windows":
		program = filepath.Join(os.Getenv("SystemRoot"), "explorer.exe")
	case "darwin":
		program = "open"
	}
	if strings.TrimSpace(dir) == "" {
		return c.ErrInvalid
	}
	cmd := exec.Command(program, dir)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

type coopAttachment struct {
	ID, Peer, Name string
	Share          bridge.Share
	Local          string
}

func (s *station) shareCoop(ctx context.Context, id, name string, raw []byte) (bridge.Share, error) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[id]
	if j == nil || j.Spec.Origin == s.host.Node || j.Phase != "done" || len(raw) == 0 || len(name) > 200 || !filepath.IsLocal(name) || filepath.Base(name) != name {
		b.Unlock()
		return bridge.Share{}, c.ErrDenied
	}
	peer, pin := j.Spec.Origin, j.OriginPin
	b.Unlock()
	if s.coopEpoch(peer) != pin {
		return bridge.Share{}, c.ErrDenied
	}
	share, err := s.host.Share(ctx, peer, "file", name, false, raw)
	if err != nil {
		return bridge.Share{}, err
	}
	a := coopAttachment{ID: id, Name: name, Peer: s.host.Node, Share: share}
	if err = s.coopCall(ctx, peer, pin, "attach", a, nil); err != nil {
		s.host.Revoke(share.ID)
		return bridge.Share{}, err
	}
	return share, nil
}
func (s *station) coopReceiveOffer(p c.Principal, pin string, raw []byte) (bool, error) {
	var a coopAttachment
	if len(raw) > 4096 || decodeLocal(raw, &a) != nil || a.Peer != p.Node || a.Local != "" || len(a.Name) > 200 || !filepath.IsLocal(a.Name) || filepath.Base(a.Name) != a.Name {
		return false, c.ErrInvalid
	}
	sh := a.Share
	if sh.Kind != "file" || sh.Peer != s.host.Node || sh.ID == "" || sh.Task != sh.ID || sh.Artifact == nil || sh.Artifact.Ref != sh.ID || sh.Artifact.Bytes < 1 || sh.Artifact.Bytes > bridge.MaxFile || sh.Profile != nil || sh.Project {
		return false, c.ErrInvalid
	}
	b := &s.coop
	b.Lock()
	defer b.Unlock()
	j := b.state.Jobs[a.ID]
	if j == nil || j.Phase != "done" || j.Spec.Origin != s.host.Node {
		return false, c.ErrDenied
	}
	i := slices.IndexFunc(j.Spec.Parties, func(m coopParty) bool { return m.Peer == p.Node })
	if i < 0 || pin != j.Pins[i] {
		return false, c.ErrDenied
	}
	for _, old := range j.Attachments {
		if old.Share.ID == sh.ID {
			return true, nil
		}
	}
	if len(j.Attachments) >= 32 {
		return false, c.ErrBusy
	}
	j.Attachments = append(j.Attachments, a)
	return true, b.change(j)
}
func (s *station) fetchCoop(ctx context.Context, id, key string) (string, error) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[id]
	if j == nil {
		b.Unlock()
		return "", c.ErrDenied
	}
	index := slices.IndexFunc(j.Attachments, func(a coopAttachment) bool { return a.Share.ID == key })
	if index < 0 {
		b.Unlock()
		return "", c.ErrDenied
	}
	a := j.Attachments[index]
	if a.Local != "" {
		b.Unlock()
		return a.Local, nil
	}
	i := slices.IndexFunc(j.Spec.Parties, func(m coopParty) bool { return m.Peer == a.Peer })
	if i < 0 || j.Pins[i] != s.coopEpoch(a.Peer) {
		b.Unlock()
		return "", c.ErrDenied
	}
	b.Unlock()
	peer, ok := s.link.Identity(a.Peer)
	if !ok {
		return "", c.ErrDenied
	}
	receipt, err := s.host.Receive(ctx, s.link, peer, a.Share)
	if err != nil {
		return "", err
	}
	peer.TaskID = receipt.TaskID
	f, err := s.host.Inbox.OpenCommitted(ctx, peer, receipt.Operation)
	if err != nil {
		return "", err
	}
	defer f.Close()
	ext := strings.ToLower(filepath.Ext(a.Name))
	if !slices.Contains([]string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".mp4", ".pdf", ".csv", ".txt", ".md", ".json", ".zip", ".html", ".mp3"}, ext) {
		ext = ".bin"
	}
	dir := filepath.Join(b.dir, "deliveries", id)
	file, err := os.CreateTemp(dir, "attachment-*"+ext)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, sum), io.LimitReader(f, bridge.MaxFile+1))
	closeErr := file.Close()
	if err != nil || closeErr != nil || size != a.Share.Artifact.Bytes || fmt.Sprintf("%x", sum.Sum(nil)) != a.Share.Artifact.SHA256 {
		os.Remove(file.Name())
		return "", c.ErrInvalid
	}
	b.Lock()
	defer b.Unlock()
	if old := j.Attachments[index].Local; old != "" {
		os.Remove(file.Name())
		return old, nil
	}
	name := filepath.Base(file.Name())
	j.Attachments[index].Local = name
	j.Files = append(j.Files, coopFile{name, a.Share.Artifact.SHA256, int(size)})
	return name, b.change(j)
}
