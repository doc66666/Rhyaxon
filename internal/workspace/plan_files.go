package workspace

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

// Preserve the existing string encoding for source and use tagged bytes for
// binary assets so JSON never replaces invalid UTF-8 with U+FFFD.
type ProjectFiles map[string]string

var ErrProjectTimeout = errors.New("沙箱运行超时，请检查命令是否在等待输入或未能退出")

// Keep coordinator, peer index, and cached source budgets aligned.
const (
	MaxProjectBytes   = AssetLimit
	MaxProjectEntries = 16384
	MaxBundle         = AssetLimit
)

type binaryAsset struct {
	Data []byte `json:"base64"`
}

func (f ProjectFiles) MarshalJSON() ([]byte, error) {
	if f == nil {
		return []byte("null"), nil
	}
	parts := make(map[string]any, len(f))
	for name, content := range f {
		if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
			parts[name] = binaryAsset{[]byte(content)}
		} else {
			parts[name] = content
		}
	}
	return json.Marshal(parts)
}

func (f *ProjectFiles) UnmarshalJSON(raw []byte) error {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return err
	}
	if parts == nil {
		*f = nil
		return nil
	}
	files := make(ProjectFiles, len(parts))
	for name, v := range parts {
		if len(v) > 0 && v[0] == '"' {
			var text string
			if err := json.Unmarshal(v, &text); err != nil {
				return err
			}
			files[name] = text
			continue
		}
		var asset binaryAsset
		if err := json.Unmarshal(v, &asset); err != nil || asset.Data == nil {
			return errors.New("工程资源格式不正确")
		}
		files[name] = string(asset.Data)
	}
	*f = files
	return nil
}

var filePart = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{M}\p{N}_. -]*$`)

func (f ProjectFiles) Validate() error {
	if len(f) > MaxProjectEntries {
		return errors.New("工程文件过多")
	}
	seen := map[string]string{}
	total := 0
	for name, text := range f {
		total += len(text)
		if total > MaxProjectBytes || credential.MatchString(text) {
			return errors.New("工程文件大小或内容不符合传输要求")
		}
		if !fs.ValidPath(name) || !filepath.IsLocal(name) || len(name) > 4096 {
			return errors.New("请使用工程内的相对文件名")
		}
		prefix := ""
		for _, p := range strings.Split(name, "/") {
			if !filePart.MatchString(p) || !validPart(p) || !filepath.IsLocal(p) || strings.EqualFold(p, "node_modules") {
				return errors.New("工程路径无效")
			}
			prefix += p
			key := strings.ToLower(prefix)
			if seen[key] != "" && seen[key] != prefix {
				return errors.New("工程文件大小写冲突")
			}
			if _, ok := f[prefix]; ok && prefix != name {
				return errors.New("文件与目录冲突")
			}
			seen[key] = prefix
			prefix += "/"
		}
	}
	return nil
}

func (f ProjectFiles) Merge(g ProjectFiles) error {
	for k := range g {
		if _, ok := f[k]; ok {
			return fmt.Errorf("多个步骤写入同名文件 %s", k)
		}
	}
	maps.Copy(f, g)
	return f.Validate()
}
func (f ProjectFiles) Names() []string { return slices.Sorted(maps.Keys(f)) }

// ProjectArgs splits literal arguments (including quoted empty values).
// No interpolation, command substitution or shell redirection is performed.
func ProjectArgs(command string) ([]string, error) {
	var words []string
	for {
		command = strings.TrimLeftFunc(command, unicode.IsSpace)
		if command == "" {
			return words, nil
		}
		if q := command[0]; q == '\'' || q == '"' {
			var word strings.Builder
			i := 1
			for i < len(command) && command[i] != q {
				if q == '"' && command[i] == '\\' && i+1 < len(command) && (command[i+1] == '"' || command[i+1] == '\\') {
					i++
				}
				word.WriteByte(command[i])
				i++
			}
			if i == len(command) {
				return nil, errors.New("命令参数引号没有闭合")
			}
			words = append(words, word.String())
			command = command[i+1:]
			continue
		}
		i := strings.IndexFunc(command, unicode.IsSpace)
		if i < 0 {
			return append(words, command), nil
		}
		words = append(words, command[:i])
		command = command[i:]
	}
}

// Fresh sandbox per invocation, scheme-independent read-only project tree.
// Writes happen exclusively via the owner's validated write_file tool.
func (f ProjectFiles) Run(ctx context.Context, command string) (string, int, error) {
	if err := f.Validate(); err != nil {
		return "", -1, err
	}
	args, e := ProjectArgs(command)
	if e != nil {
		return "", -1, e
	}
	if len(args) < 2 {
		return "", -1, errors.New("无效的工程命令")
	}
	switch args[0] {
	case "go", "python", "python3":
		var err error
		args, err = f.nativeCommand(args)
		if err != nil {
			return "", -1, err
		}
	case "node":
		if len(args) == 2 && args[1] == "--test" {
			break
		}
		entry := 1
		if args[1] == "--test" || args[1] == "--check" {
			if len(args) != 3 {
				return "", -1, errors.New("请指定单个检查文件")
			}
			entry = 2
		}
		name := strings.TrimPrefix(args[entry], "./")
		if _, ok := f[name]; !ok || !slices.Contains([]string{".js", ".cjs", ".mjs"}, path.Ext(name)) {
			return "", -1, errors.New("只能运行已交付的 JavaScript 文件")
		}
		args[entry] = name
	default:
		return "", -1, errors.New("仅支持已获准的工程命令")
	}
	dir, err := os.MkdirTemp("", "rhyax-project-")
	if err != nil {
		return "", -1, err
	}
	defer os.RemoveAll(dir)
	for name, text := range f {
		if err = writeStage(dir, "tasks/work/"+name, []byte(text)); err != nil {
			return "", -1, err
		}
	}
	if len(f) == 0 {
		return "", -1, errors.New("工程尚无文件")
	}
	view := sandbox.View{Root: dir, Home: "work", Review: true, ProjectTool: args[0]}
	if args[0] == "node" && args[1] == "--test" {
		// The Node 22 Linux image only accepts the experimental spelling.
		// Node 24 also supports it, keeping both sandboxes single-process.
		args = append([]string{"node", "--test", "--experimental-test-isolation=none", "--test-reporter=tap"}, args[2:]...)
	}
	// AppContainer can stall inside synchronous child_process even if a JS
	// timeout is specified. Keep one runtime per isolated command and return
	// an immediate permission error for subprocesses. The OS sandbox remains
	// mandatory for every invocation, including the coordinator's final test.

	if args[0] == "node" {
		args = append([]string{"node", "--permission", "--allow-fs-read=."}, args[1:]...)
	}
	if args[0] == "go" {
		err := view.PrepareProjectGo(ctx)
		if err != nil {
			return "", -1, fmt.Errorf("准备 Go 工程环境失败：%w", err)
		}
	}
	out, code, err := view.RunProject(ctx, args)
	if err != nil {
		return "", -1, err
	}
	out = strings.NewReplacer(dir, "<project>", filepath.ToSlash(dir), "<project>", strings.ReplaceAll(dir, `\`, `\\`), "<project>").Replace(out)
	if (args[0] == "python" || args[0] == "python3") && strings.HasPrefix(out, "Failed to find real location of ") {
		// The Windows launcher may report its private staging path at startup.
		if line, tail, ok := strings.Cut(out, "\n"); ok && strings.Contains(line, "sandbox-sdk") {
			out = tail
		}
	}
	if len(out) > 16000 {
		out = strings.ToValidUTF8(out[:8000]+"\n…\n"+out[len(out)-8000:], "�")
	}
	return Redact(out), code, nil
}

func (w *Workspace) SaveProject(f ProjectFiles) (string, error) {
	if err := f.Validate(); err != nil {
		return "", err
	}
	dir := "sinan-" + strings.ToLower(rand.Text()[:14])
	stage := "." + dir + ".partial"
	if err := w.root.Mkdir(stage, 0700); err != nil {
		return "", err
	}
	// No partially written project should be visible under a delivery name.
	installed := false
	defer func() {
		if !installed {
			_ = w.root.RemoveAll(stage)
		}
	}()
	dest, err := w.root.OpenRoot(stage)
	if err != nil {
		return "", err
	}
	defer func() {
		if dest != nil {
			_ = dest.Close()
		}
	}()
	for name, text := range f {
		if err = dest.MkdirAll(path.Dir(name), 0700); err != nil {
			return "", err
		}
		file, err := dest.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		_, writeErr := file.WriteString(text)
		if err = errors.Join(writeErr, file.Close()); err != nil {
			return "", err
		}
	}
	if err = dest.Close(); err != nil {
		return "", err
	}
	dest = nil
	if err = w.root.Rename(stage, dir); err != nil {
		return "", err
	}
	installed = true
	return dir, nil
}
