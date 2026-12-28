package workspace

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// FileView pins the selected directory while an HTTP transfer is in flight.
// Closing or switching the original workspace cannot redirect an active import.
func (w *Workspace) FileView() (*Workspace, error) {
	root, err := w.root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	return &Workspace{root: root}, nil
}

// DeliveryDigest refers to the exact bytes supplied to a successful file tool.
// A shell invocation or a path mentioned in a model response is never sufficient.
func (a Action) DeliveryDigest() string {
	if a.Tool != "write_file" && a.Tool != "edit_file" {
		return ""
	}
	return hex.EncodeToString(a.after[:])
}

func (w *Workspace) Delivery(path, digest string) ([]byte, error) {
	path, err := w.clean(path, false)
	if err != nil {
		return nil, err
	}
	b, _, err := w.readBytes(path)
	if err != nil {
		return nil, err
	}
	d := sha256.Sum256(b)
	if digest != hex.EncodeToString(d[:]) {
		return nil, errors.New("文件版本已变化")
	}
	return b, nil
}

// Import creates a new regular file under the active workspace, never overwrites
// a same-name file, and never accepts a caller-supplied directory.
func (w *Workspace) Import(name string, src io.Reader) (string, error) {
	if len(name) > 180 || !validPart(name) || strings.ContainsAny(name, "/\\") || !filepath.IsLocal(name) {
		return "", errors.New("请更换文件名")
	}
	path, err := w.clean("收件箱/"+rand.Text()+"-"+name, false)
	if err != nil {
		return "", err
	}
	if err = w.root.MkdirAll("收件箱", 0700); err != nil {
		return "", err
	}
	f, err := w.root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, src)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = w.root.Remove(path)
		return "", err
	}
	return filepath.ToSlash(path), nil
}
