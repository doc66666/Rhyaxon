package workspace

import (
	"context"
	"crypto/rand"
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
	"time"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

// A bundle consists solely of UTF-8 source. No symlinks, filenames from
// archives, package installs or executable bits cross the network.
type ProjectFiles map[string]string

var ErrProjectTimeout = errors.New("沙箱运行超时，请在同一进程内测试，示例请单独用 node 文件名 运行")

const MaxBundle = 2 << 20

var filePart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

func (f ProjectFiles) Validate() error {
	if len(f) > 96 {
		return errors.New("工程文件过多")
	}
	seen := map[string]string{}
	total := 0
	for name, text := range f {
		total += len(text)
		if total > 1<<20 || len(text) > 256<<10 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || Redact(text) != text {
			return errors.New("工程文件大小或内容不符合传输要求")
		}
		if !fs.ValidPath(name) || !filepath.IsLocal(name) || len(name) > 180 || !slices.Contains([]string{".js", ".cjs", ".mjs", ".json", ".md", ".txt", ".csv"}, path.Ext(name)) {
			return errors.New("仅支持项目内的 Node.js 源码、测试和文本资料")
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

// Fresh sandbox per invocation, scheme-independent read-only project tree.
// Writes happen exclusively via the owner's validated write_file tool.
func (f ProjectFiles) Run(ctx context.Context, command string) (string, int, error) {
	if err := f.Validate(); err != nil {
		return "", -1, err
	}
	args := strings.Fields(command)
	if len(args) < 2 || len(args) > 3 || args[0] != "node" {
		return "", -1, errors.New("请使用 node --test、node --check 文件名 或 node 文件名")
	}
	if !(len(args) == 2 && args[1] == "--test") {
		if len(args) == 3 && args[1] != "--test" && args[1] != "--check" {
			return "", -1, errors.New("不支持此参数")
		}
		name := strings.TrimPrefix(args[len(args)-1], "./")
		if _, ok := f[name]; !ok || !slices.Contains([]string{".js", ".cjs", ".mjs"}, path.Ext(name)) {
			return "", -1, errors.New("只能运行已交付的 JavaScript 文件")
		}
		args[len(args)-1] = name
	}
	dir, err := os.MkdirTemp("", "rhyax-node-")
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
	view := sandbox.View{Root: dir, Home: "work", Review: true}
	if args[1] == "--test" {
		args = append([]string{"node", "--test", "--test-isolation=none", "--test-reporter=tap"}, args[2:]...)
	}
	// AppContainer can stall inside synchronous child_process even if a JS
	// timeout is specified. Keep one runtime per isolated command and return
	// an immediate permission error for subprocesses. The OS sandbox remains
	// mandatory for every invocation, including the coordinator's final test.
	args = append([]string{"node", "--permission", "--allow-fs-read=."}, args[1:]...)
	run, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, code, err := view.Run(run, strings.Join(args, " "))
	if run.Err() != nil && ctx.Err() == nil {
		return "", -1, ErrProjectTimeout
	}
	if err != nil {
		return "", -1, err
	}
	out = strings.NewReplacer(dir, "<project>", filepath.ToSlash(dir), "<project>", strings.ReplaceAll(dir, `\`, `\\`), "<project>").Replace(out)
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
	if err := w.root.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	dest, err := w.root.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer dest.Close()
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
	return dir, nil
}
