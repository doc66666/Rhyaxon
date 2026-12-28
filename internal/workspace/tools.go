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

	"github.com/doc66666/Rhyaxon/internal/redact"
)

type Workspace struct {
	root  *os.Root
	local bool
	mu    sync.Mutex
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

func (a Args) data() []byte {
	if a.Raw != nil {
		return a.Raw
	}
	return []byte(a.Text)
}
func (w *Workspace) previous(path string, a Args) ([]byte, fs.FileMode, error) {
	if a.Raw != nil {
		return w.readBytes(path)
	}
	return w.read(path)
}

type Args struct {
	Raw     []byte `json:"-"`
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

var sensitive = regexp.MustCompile(`(?i)(^\.|^node_modules$|^vendor$|^credentials?|^secrets?|^id_(rsa|ed25519)|^(?:access[._-]?|auth[._-]?)?tokens?(?:[._-]|$)|password|api[._-]?key|^desktop\.ini$|\.(env|pem|pfx|p12|key|kdbx|dpapi|exe|dll|lnk|url|reg|gguf)$)`)
var protected = regexp.MustCompile(`(?i)(^|/)(web|scripts|cmd|internal)(/|$)|(^|/)(dockerfile|makefile|package(-lock)?\.json|go\.(mod|sum))$|\.(bat|cmd|ps1|psm1|vbs|sh|js|mjs|cjs|html?|svg|hta|wsf|py|css|ya?ml|toml)$`)
var credential = redact.Credential

func Redact(text string) string { return redact.Text(text) }

func validPart(p string) bool {
	return p != "" && !sensitive.MatchString(p) && !strings.ContainsAny(p, ":\x00\r\n") && !strings.HasSuffix(p, " ") && !strings.HasSuffix(p, ".")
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
		if !validPart(part) && !(w.local && localPart(part)) {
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

const maxBytes = AssetLimit

func (w *Workspace) read(path string) ([]byte, fs.FileMode, error) {
	f, err := w.root.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxBytes {
		return nil, 0, errors.New("请传入普通文本文件，超过 64 MiB 可用脚本分段处理")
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
	if args.Raw != nil && (tool != "write_file" || len(args.Raw) > AssetLimit || credential.Match(args.Raw)) {
		return a, errors.New("无效或受保护的二进制内容")
	}
	old, mode, err := w.previous(path, args)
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
		if a.exists && !bytes.Equal(old, args.data()) {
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
		a.after = sha256.Sum256(args.data())
	}
	if tool == "edit_file" {
		a.after = sha256.Sum256(bytes.Replace(old, []byte(args.Old), args.data(), 1))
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
		return textPage(Redact(string(data)), a.Args.Start), nil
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
	data := a.Args.data()
	mode := fs.FileMode(0644)
	note := ""
	if a.exists {
		prev, m, err := w.previous(path, a.Args)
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
	if a.Args.Raw != nil {
		return fmt.Sprintf("已写入 %s，%d 字节", path, len(data)) + note, nil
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

// Line numbers refer to display lines, splitting only exceptionally long records.
// A cursor always advances, even for a single minified line.
func textPage(s string, start int) string {
	const width = 8000
	var out strings.Builder
	line := 1
	first := max(1, start)
	for {
		row, rest, more := strings.Cut(s, "\n")
		for {
			n := 0
			end := len(row)
			for i := range row {
				if n == width {
					end = i
					break
				}
				n++
			}
			if line >= first {
				if line > first && (line-first >= 120 || utf8.RuneCountInString(out.String())+n+1 > width) {
					return out.String() + fmt.Sprintf("\n[后续内容用 start=%d]", line)
				}
				if line > first {
					out.WriteByte('\n')
				}
				out.WriteString(row[:end])
			}
			line++
			if end == len(row) {
				break
			}
			row = row[end:]
		}
		if !more {
			break
		}
		s = rest
	}
	if first >= line {
		return "已到文件末尾"
	}
	return out.String()
}

func (w *Workspace) scan(ctx context.Context, a Action) (string, error) {
	var lines []string
	dir := filepath.ToSlash(a.Args.Path)
	search := a.Tool == "search_text"
	query := strings.ToLower(strings.TrimSpace(a.Args.Query))
	if search && query == "" {
		return "", errors.New("请指定搜索词")
	}
	seen, skipped, size := 0, 0, 0
	start := max(0, a.Args.Start)
	add := func(line string) error {
		if seen < start {
			seen++
			return nil
		}
		n := utf8.RuneCountInString(line) + 1
		if len(lines) >= 120 || (len(lines) > 0 && size+n > 7600) {
			lines = append(lines, fmt.Sprintf("[下页用 start=%d]", seen))
			return fs.SkipAll
		}
		size += n
		lines = append(lines, line)
		seen++
		return nil
	}
	err := fs.WalkDir(w.root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == dir {
				return err
			}
			skipped++
			return nil
		}
		if p == dir {
			return nil
		}
		if (!validPart(d.Name()) && !(w.local && d.IsDir() && localPart(d.Name()))) || d.Type()&fs.ModeSymlink != 0 {
			skipped++
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if search {
				return nil
			}
			if err := add(p + "/"); err != nil {
				return err
			}
			return fs.SkipDir
		}
		if !search {
			return add(p)
		}
		if !d.Type().IsRegular() {
			skipped++
			return nil
		}
		b, _, err := w.read(filepath.FromSlash(p))
		if err != nil {
			skipped++
			return nil
		}
		i := 0
		for s := range strings.SplitSeq(Redact(string(b)), "\n") {
			i++
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lower := strings.ToLower(s)
			if at := strings.Index(lower, query); at >= 0 {
				pos := max(0, utf8.RuneCountInString(lower[:at])-80)
				excerpt := s
				if pos > 0 {
					excerpt = "…" + string([]rune(s)[pos:])
				}
				if err := add(fmt.Sprintf("%s:%d %s", p, i, bounded(excerpt, 240))); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if skipped > 0 {
		lines = append(lines, fmt.Sprintf("[未覆盖 %d 项，包括不可读、非文本或受保护的项目]", skipped))
	}
	if len(lines) == 0 {
		if start > 0 {
			return "已到列表末尾", nil
		}
		return "无匹配项", nil
	}
	return strings.Join(lines, "\n"), nil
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
