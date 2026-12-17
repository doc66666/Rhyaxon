// Package workspace implements the local capabilities available to an execution
// Axon. All model input is untrusted, including paths in apparently local files.
package workspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

type Workspace struct {
	root *os.Root
	mu   sync.Mutex
}

func Open(dir string) (*Workspace, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	return &Workspace{root: root}, nil
}
func (w *Workspace) Close() error { return w.root.Close() }
func (w *Workspace) Path() string { return w.root.Name() }

type Args struct {
	Path    string `json:"path"`
	Query   string `json:"query"`
	Start   int    `json:"start"`
	Text    string `json:"text"`
	Old     string `json:"old"`
	Command string `json:"command"`
}
type Action struct {
	Tool      string
	Directory string
	Args      Args
	// Only trusted code can set this precondition and approval requirement.
	before     [32]byte
	after      [32]byte
	exists     bool
	restricted bool
	Reason     string
	Preview    string
}

// Only the creating invocation's task may revise an unchanged output.
// Protected code, explicit user files and deletions keep their normal gates.
func (a Action) Revision(previous string) (string, bool) {
	if a.Tool != "write_file" && a.Tool != "edit_file" || a.restricted || protected.MatchString(filepath.ToSlash(a.Args.Path)) {
		return "", false
	}
	if a.exists && (previous == "" || previous != hex.EncodeToString(a.before[:])) {
		return "", false
	}
	return hex.EncodeToString(a.after[:]), true
}

func (a Action) Label() string {
	if a.Tool == "run_command" {
		return "run_command"
	}
	return a.Tool + " · " + a.Args.Path
}

var sensitive = regexp.MustCompile(`(?i)(^\.|^node_modules$|^vendor$|^credentials?|^secrets?|^id_(rsa|ed25519)|token|password|api[._-]?key|^desktop\.ini$|\.(env|pem|pfx|p12|key|kdbx|dpapi|exe|dll|lnk|url|reg|gguf|sqlite|db)$)`)
var protected = regexp.MustCompile(`(?i)(^|/)(web|scripts|cmd|internal)(/|$)|(^|/)(dockerfile|makefile|package(-lock)?\.json|go\.(mod|sum))$|\.(bat|cmd|ps1|psm1|vbs|sh|js|mjs|cjs|html?|svg|hta|wsf|py|css|ya?ml|toml)$`)
var credential = regexp.MustCompile(`(?i)(sk-[a-z0-9_-]{12,}|-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:api[_-]?key|passwd|password|access[_-]?token|secret)\s*["']?\s*[:=]\s*["']?[a-z0-9/+_.=-]{8,})`)

func Redact(text string) string { return credential.ReplaceAllString(text, "[已隐藏凭据]") }

func validPart(p string) bool {
	return p != "" && !sensitive.MatchString(p) && !strings.ContainsAny(p, ":~\x00\r\n") && !strings.HasSuffix(p, " ") && !strings.HasSuffix(p, ".")
}
func (w *Workspace) Exists(path string) bool {
	path, err := w.clean(path, false)
	if err != nil {
		return false
	}
	_, err = w.root.Stat(path)
	return err == nil
}
func (w *Workspace) clean(path string, dir bool) (string, error) {
	if (path == "" || path == ".") && dir {
		return ".", nil
	}
	path = strings.ReplaceAll(path, "\\", "/")
	if !fs.ValidPath(path) || !filepath.IsLocal(path) {
		return "", errors.New("请使用工作区内的相对路径")
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if !validPart(part) {
			return "", errors.New("拒绝访问隐藏目录、凭据或受保护文件")
		}
		st, err := w.root.Lstat(strings.Join(parts[:i+1], "/"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || st.Mode()&fs.ModeSymlink != 0 {
			return "", errors.New("无法访问或路径包含链接")
		}
	}
	return filepath.FromSlash(path), nil
}

const maxBytes = 512 << 10

func (w *Workspace) read(path string) ([]byte, fs.FileMode, error) {
	f, err := w.root.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxBytes {
		return nil, 0, errors.New("仅支持 512 KiB 内的普通文本文件")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(b) > maxBytes || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, 0, errors.New("文件过大或不是 UTF-8 文本")
	}
	return b, st.Mode().Perm(), nil
}

func (w *Workspace) Prepare(tool string, args Args) (Action, error) {
	a := Action{Tool: tool, Args: args}
	if tool == "run_command" {
		if len(strings.TrimSpace(args.Command)) == 0 || len(args.Command) > 4096 || strings.ContainsRune(args.Command, 0) || Redact(args.Command) != args.Command {
			return a, errors.New("命令为空、过长或疑似含密钥")
		}
		if _, local := w.query(args.Command); !local {
			a.Reason = "系统命令以当前用户权限运行，可访问工作区外文件和网络。命令输出会交给模型。"
		}
		a.Preview = args.Command
		return a, nil
	}
	path, err := w.clean(args.Path, tool == "list_files" || tool == "search_text" || tool == "make_dir")
	if err != nil {
		return a, err
	}
	a.Args.Path = path
	switch tool {
	case "list_files", "search_text", "read_file":
		return a, nil
	case "make_dir":
		return a, nil
	case "write_file", "edit_file", "trash_file":
	default:
		return a, errors.New("未知工具")
	}
	if len(args.Text) > maxBytes || len(args.Old) > maxBytes || !utf8.ValidString(args.Text) || credential.MatchString(args.Text) || credential.MatchString(args.Old) {
		return a, errors.New("输入过长或包含敏感内容")
	}
	old, mode, err := w.read(path)
	if err == nil {
		a.exists = true
		a.before = sha256.Sum256(old)
		if credential.Match(old) {
			return a, errors.New("文件可能含有凭据，禁止自动修改")
		}
	} else if !errors.Is(err, fs.ErrNotExist) || tool != "write_file" {
		return a, err
	}
	if protected.MatchString(filepath.ToSlash(path)) || mode&0111 != 0 {
		a.restricted = true
		a.Reason = "修改可执行代码、运行时或配置文件"
	}
	switch tool {
	case "trash_file":
		a.Reason = "文件将移出原位置，可从本地备份恢复"
		a.Preview = "移入回收区 · " + path
	case "write_file":
		if a.exists && !bytes.Equal(old, []byte(args.Text)) {
			a.Reason = "覆盖已有文件，执行前保存原件"
		}
		a.Preview = args.Text
	case "edit_file":
		if args.Old == "" || bytes.Count(old, []byte(args.Old)) != 1 {
			return a, errors.New("old 必须在文件中精确出现一次")
		}
		if len(args.Old) > 4096 || len(args.Text) > 8192 || len(args.Old)*2 > len(old) {
			a.Reason = "改动范围较大，执行前保存原件"
		}
		if len(old)-len(args.Old)+len(args.Text) > maxBytes {
			return a, errors.New("修改后文件过大")
		}
		a.Preview = "原文\n" + args.Old + "\n替换为\n" + args.Text
	}
	if tool == "write_file" {
		a.after = sha256.Sum256([]byte(args.Text))
	}
	if tool == "edit_file" {
		a.after = sha256.Sum256(bytes.Replace(old, []byte(args.Old), []byte(args.Text), 1))
	}
	return a, nil
}

func (w *Workspace) Execute(ctx context.Context, a Action, approved bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if a.Reason != "" && !approved {
		return "", errors.New("用户未批准，停止该操作")
	}
	if a.Tool == "run_command" {
		if output, local := w.query(a.Args.Command); local {
			return output, nil
		}
		if !approved {
			return "", errors.New("命令需要确认")
		}
		dir := w.Path()
		if a.Directory != "" {
			path, err := w.clean(a.Directory, true)
			if err != nil {
				return "", err
			}
			if err = w.root.MkdirAll(path, 0755); err != nil {
				return "", err
			}
			dir = filepath.Join(dir, path)
		}
		return run(ctx, dir, a.Args.Command)
	}
	path := a.Args.Path
	switch a.Tool {
	case "list_files", "search_text":
		return w.scan(ctx, a)
	case "read_file":
		data, _, err := w.read(path)
		if err != nil {
			return "", err
		}
		lines := strings.Split(Redact(string(data)), "\n")
		start := max(0, a.Args.Start-1)
		if start >= len(lines) {
			return "已到文件末尾", nil
		}
		return bounded(strings.Join(lines[start:min(len(lines), start+120)], "\n"), 8000), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if a.Tool == "make_dir" {
		if err := w.root.MkdirAll(path, 0755); err != nil {
			return "", err
		}
		return "目录已就绪 " + path, nil
	}
	curr, err := w.Prepare(a.Tool, a.Args)
	if err != nil {
		return "", err
	}
	if a.before != curr.before || a.exists != curr.exists || curr.restricted != a.restricted || curr.Reason != a.Reason {
		return "", errors.New("文件已变化，需要重新读取")
	}
	data := []byte(a.Args.Text)
	mode := fs.FileMode(0644)
	note := ""
	if a.exists {
		prev, m, err := w.read(path)
		if err != nil || sha256.Sum256(prev) != a.before {
			return "", errors.New("文件版本已变化")
		}
		// The provider can repeat a write within a single tool batch. Only
		// skip it after rechecking the current bytes under the workspace lock.
		if a.Tool == "write_file" && bytes.Equal(prev, data) {
			return "文件内容完全相同，未重复写入 " + path, nil
		}
		mode = m
		backup := filepath.Join(".rhyax-history", nonce(), path)
		if err := w.root.MkdirAll(filepath.Dir(backup), 0700); err != nil {
			return "", err
		}
		if err := w.root.WriteFile(backup, prev, 0600); err != nil {
			return "", err
		}
		note = " · 原件 " + backup
		if a.Tool == "edit_file" {
			data = bytes.Replace(prev, []byte(a.Args.Old), data, 1)
		}
		if a.Tool == "trash_file" {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if err := w.root.Remove(path); err != nil {
				return "", err
			}
			return "已移入回收区" + note, nil
		}
	}
	dir := filepath.Dir(path)
	if err := w.root.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	tmp := filepath.Join(dir, ".rhyax-"+nonce())
	if err := w.root.WriteFile(tmp, data, mode); err != nil {
		return "", err
	}
	defer w.root.Remove(tmp)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !a.exists {
		// Exclusive publish. Never replace a concurrently created file.
		if err := w.root.Link(tmp, path); err != nil {
			return "", err
		}
	} else if err := w.root.Rename(tmp, path); err != nil {
		return "", err
	}
	// Count the published bytes, including the unchanged parts of an edit.
	// This lets an agent check a length requirement without invoking a shell.
	total, visible, han := 0, 0, 0
	for _, r := range string(data) {
		total++
		if !unicode.IsSpace(r) {
			visible++
		}
		if unicode.Is(unicode.Han, r) {
			han++
		}
	}
	return fmt.Sprintf("已写入 %s · %d 字节 · 全文 %d 字符，非空白 %d，汉字 %d%s", path, len(data), total, visible, han, note), nil
}

func (w *Workspace) scan(ctx context.Context, a Action) (string, error) {
	var lines []string
	dir := filepath.ToSlash(a.Args.Path)
	search := a.Tool == "search_text"
	query := strings.ToLower(strings.TrimSpace(a.Args.Query))
	if search && query == "" {
		return "", errors.New("请指定搜索词")
	}
	seen := 0
	err := fs.WalkDir(w.root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == dir {
				return err
			}
			return nil
		}
		if p == dir {
			return nil
		}
		seen++
		if seen > 800 || len(lines) >= 120 {
			lines = append(lines, "… 已截断")
			return fs.SkipAll
		}
		if !validPart(d.Name()) || d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !search {
			if d.IsDir() {
				lines = append(lines, p+"/")
				return fs.SkipDir
			}
			lines = append(lines, p)
			return nil
		}
		if d.IsDir() {
			return nil
		}
		b, _, err := w.read(filepath.FromSlash(p))
		if err != nil {
			return nil
		}
		for i, s := range strings.Split(Redact(string(b)), "\n") {
			if strings.Contains(strings.ToLower(s), query) {
				lines = append(lines, fmt.Sprintf("%s:%d %s", p, i+1, bounded(s, 180)))
				if len(lines) >= 120 {
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "无匹配项", nil
	}
	return bounded(strings.Join(lines, "\n"), 6000), nil
}

func bounded(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
func nonce() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
