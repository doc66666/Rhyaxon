package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

// The scheduler supplies the mounts. The command cannot specify a host path.
type TaskMounts struct {
	Local           bool
	Inputs          map[string][]byte
	Outputs, Images []string
	Cwd             string
	Home            string
	Roots           []string
	Project         string
	Modules         map[string]string
	Review          bool
}
type ShellEdit struct {
	Raw        []byte
	Path, Text string
	before     [32]byte
	existed    bool
}

func (s ShellEdit) Matches(a Action) bool {
	return a.Tool == "write_file" && filepath.ToSlash(a.Args.Path) == s.Path && a.exists == s.existed && a.before == s.before
}

type ShellResult struct {
	Images []string
	Output string
	Code   int
	Edits  []ShellEdit
}

func writeStage(root, rel string, data []byte) error {
	name := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0600)
}

func walkSources(ctx context.Context, w *Workspace, dir string, localTask bool, visit func(string, []byte) error) error {
	count, total := 0, 0
	if _, err := w.clean(dir, true); err != nil {
		return err
	}
	return fs.WalkDir(w.root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == dir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		count++
		if !localTask && (count > 4096 || total > 24<<20) {
			return errors.New("任务文件数量或大小超出沙箱限制")
		}
		if (p != dir && !validPart(d.Name())) || d.Name() == "node_modules" || d.Name() == "target" || d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		local, err := w.clean(p, false)
		if err != nil {
			return err
		}
		var data []byte
		if localTask {
			data, _, err = w.readBytes(local)
		} else {
			data, _, err = w.read(local)
		}
		if localTask && err != nil {
			return fmt.Errorf("无法同步 %s: %w", p, err)
		}
		if err != nil || credential.Match(data) {
			return nil
		}
		total += len(data)
		return visit(p, data)
	})
}

// Directory inputs preserve relative structure. Validate the root before walking.
func (w *Workspace) InputTree(ctx context.Context, dir string, visit func(string, []byte) error) error {
	p, err := w.clean(dir, true)
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	root := filepath.ToSlash(p)
	return walkSources(ctx, w, root, true, func(name string, data []byte) error {
		return visit(strings.TrimPrefix(name, root+"/"), data)
	})
}

// Expose private module manifests for debugging. Frozen tests remain hidden
// during implementation. A review can also inspect the assembled project.
func (w *Workspace) stageProject(root string, m TaskMounts) error {
	if m.Project == "" {
		return nil
	}
	var names []string
	if len(m.Modules) > 0 {
		work := "go 1.25.0\n\nuse (\n"
		for name, owner := range m.Modules {
			if !moduleName.MatchString(name) || !slices.Contains(m.Roots, owner) {
				return errors.New("模块权限无效")
			}
			names = append(names, name)
			work += "\t./" + owner + "/" + name + "\n"
			if err := writeStage(root, "tasks/"+owner+"/"+name+"/go.mod", []byte("module project.local/"+name+"\n\ngo 1.25.0\n")); err != nil {
				return err
			}
		}
		if err := writeStage(root, "tasks/go.work", []byte(work+")\n")); err != nil {
			return err
		}
		if !m.Review {
			return nil
		}
	}
	slices.Sort(names)
	// SnapshotProject checks the exact order of generated go.work. Read the
	// known manifests by module name; the runtime's actual checks remain separate.
	if len(names) == 0 {
		pkg, err := w.SnapshotGo(m.Project)
		if err != nil {
			return err
		}
		for name, b := range pkg.src {
			if err = writeStage(root, "project/"+name, b); err != nil {
				return err
			}
		}
		return writeStage(root, "project/go.mod", []byte("module project.local/target\n\ngo 1.25.0\n"))
	}
	manifests, err := projectFiles(names)
	if err != nil {
		return err
	}
	for _, name := range append(names, "acceptance") {
		pkg, err := w.SnapshotGo(m.Project + "/" + name)
		if err != nil {
			return err
		}
		for file, b := range pkg.src {
			manifests[name+"/"+file] = b
		}
	}
	for name, b := range manifests {
		if err = writeStage(root, "project/"+name, b); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) RunTask(ctx context.Context, m TaskMounts, command string) (ShellResult, error) {
	var result ShellResult
	start := ""
	if m.Cwd != "" && m.Cwd != "." {
		switch {
		case m.Local && !m.Review && m.Project == "" && len(m.Modules) == 0 && os.PathSeparator == '\\' && filepath.IsAbs(m.Cwd):
			start = filepath.Clean(m.Cwd)
		case m.Cwd == "project" && m.Project != "" && (m.Review || len(m.Modules) == 0):
			start = "project"
		case slices.Contains(m.Roots, m.Cwd):
			start = "tasks/" + m.Cwd
		default:
			return result, errors.New("启动目录只允许当前任务成员目录或已授权的 project")
		}
	}
	if !slices.Contains(m.Roots, m.Home) || len(m.Roots) > 4 {
		return result, errors.New("无效的任务成员")
	}
	for _, dir := range m.Roots {
		parts := strings.Split(dir, "/")
		if len(parts) != 2 || !fs.ValidPath(dir) || !validPart(parts[0]) || !validPart(parts[1]) || !filepath.IsLocal(dir) {
			return result, errors.New("无效的任务目录")
		}
	}
	tmp, err := os.MkdirTemp("", "rhyax-task-")
	if err != nil {
		return result, fmt.Errorf("%w: %w", sandbox.ErrUnavailable, err)
	}
	defer os.RemoveAll(tmp)
	before := map[string][32]byte{}
	for _, dir := range m.Roots {
		if err = os.MkdirAll(filepath.Join(tmp, "tasks", dir), 0700); err != nil {
			return result, fmt.Errorf("%w: %w", sandbox.ErrUnavailable, err)
		}
		err = walkSources(ctx, w, dir, m.Local && dir == m.Home, func(p string, b []byte) error {
			if dir == m.Home {
				before[p] = sha256.Sum256(b)
			}
			return writeStage(tmp, "tasks/"+p, b)
		})
		if err != nil {
			return result, err
		}
	}
	if err = m.prepareAssets(tmp, before); err != nil {
		return result, err
	}
	if err = w.stageProject(tmp, m); err != nil {
		return result, err
	}
	v := sandbox.View{Local: m.Local && !m.Review && m.Project == "" && len(m.Modules) == 0, Root: tmp, Home: m.Home, Review: m.Review, Start: start}
	output, code, err := v.Run(ctx, command)
	if err != nil {
		return result, err
	}
	result.Code = code
	result.Output = fmt.Sprintf("exit %d\n%s", code, bounded(Redact(strings.ReplaceAll(output, tmp, "<sandbox>")), 6000))
	if m.Review || code != 0 {
		return result, nil
	}
	// No child processes remain. Reopen with os.Root so even newly created
	// links cannot be used as a source of host files. Never mirror deletions.
	work, err := Open(filepath.Join(tmp, "tasks"))
	if err != nil {
		return result, err
	}
	defer work.Close()
	total := 0
	err = walkSources(ctx, work, m.Home, m.Local, func(p string, b []byte) error {
		rel := strings.TrimPrefix(p, m.Home+"/")
		if m.transient(rel) || slices.Contains(m.Outputs, rel) || slices.Contains(m.Images, rel) {
			return nil
		}
		digest, exists := before[p]
		if exists && digest == sha256.Sum256(b) {
			return nil
		}
		if len(m.Modules) > 0 {
			rel := strings.TrimPrefix(p, m.Home+"/")
			mod, _, _ := strings.Cut(rel, "/")
			if m.Modules[mod] != m.Home || !ProjectSource([]string{mod}, rel) {
				return nil
			}
		}
		if path.Base(p) == "go.work.sum" {
			return nil
		}
		total += len(b)
		if !m.Local && (len(result.Edits) >= 16 || total > 2<<20) {
			return errors.New("命令生成过多文件，未写回。请将构建产物写入临时目录")
		}
		edit := ShellEdit{Path: p, before: digest, existed: exists}
		if m.Local {
			edit.Raw = b
		} else {
			edit.Text = string(b)
		}
		result.Edits = append(result.Edits, edit)
		return nil
	})
	if err == nil {
		err = m.collectAssets(work, &result, before)
	}
	return result, err
}
