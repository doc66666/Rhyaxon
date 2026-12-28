package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Project metadata can be used with a local owner's file tools. This does
// not change the credential and hidden-file rules of shared workspaces.
func localPart(name string) bool {
	switch strings.ToLower(name) {
	case ".local", ".obsidian", ".github", ".vscode", ".idea":
		return true
	}
	return validPart(name)
}

// LocalTarget binds an absolute path supplied to an owner file tool. Use the
// ordinary Workspace implementation for validation, backups and atomic edits.
// Keep paths inside the existing workspace relative so task ownership and
// acceptance checks also apply to absolute spellings of those paths.
func (w *Workspace) LocalTarget(raw string) (*Workspace, string, error) {
	p := filepath.Clean(filepath.FromSlash(raw))
	if !filepath.IsAbs(p) || strings.HasPrefix(filepath.ToSlash(raw), "//") {
		return nil, "", errors.New("请使用本机绝对路径")
	}
	if rel, err := filepath.Rel(w.Path(), p); err == nil && filepath.IsLocal(rel) {
		return w, filepath.ToSlash(rel), nil
	}
	volume := filepath.VolumeName(p)
	parts := strings.Split(strings.TrimPrefix(filepath.ToSlash(p[len(volume):]), "/"), "/")
	base := volume + string(filepath.Separator)
	if p == base {
		v, err := Open(base)
		return v, ".", err
	}
	for i, name := range parts {
		if !localPart(name) || !filepath.IsLocal(name) {
			return nil, "", errors.New("本机路径含隐藏、凭据或受保护文件")
		}
		if i == len(parts)-1 {
			break
		}
		next := filepath.Join(base, name)
		info, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return nil, "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, "", errors.New("本机路径含链接或非目录")
		}
		base = next
	}
	local, err := Open(base)
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(local.Path(), p)
	if err != nil || !filepath.IsLocal(rel) {
		local.Close()
		return nil, "", errors.New("本机目录已变化")
	}
	local.local = true
	return local, filepath.ToSlash(rel), nil
}
