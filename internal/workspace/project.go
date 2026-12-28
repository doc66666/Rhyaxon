package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const SuitePath = "acceptance/spec_test.go"
const maxProjectFiles = 80

var supplementPath = regexp.MustCompile(`^acceptance/update_[1-9][0-9]*_test\.go$`)

// A supplement has its own immutable filename and digest. An interrupted
// installation may only replay byte-for-byte identical, approved source.
func (w *Workspace) InstallSupplement(ctx context.Context, dir, name, source string) error {
	if !supplementPath.MatchString(name) || dir == "." || dir == "" {
		return errors.New("无效的补充验收文件")
	}
	a, err := w.Prepare("write_file", Args{Path: dir + "/" + name, Text: source})
	if err != nil {
		return err
	}
	if a.exists && a.before != a.after {
		return errors.New("补充验收文件已存在且内容不同")
	}
	_, err = w.Execute(ctx, a, false)
	return err
}

var moduleName = regexp.MustCompile("^[a-z][a-z0-9]{1,29}$")

// Only the runtime creates module manifests. Never import arbitrary go.work,
// go.mod, replace directives or user build configuration into the compiler.
func projectFiles(modules []string) (map[string][]byte, error) {
	// Each module needs a manifest and at least one source file. Reserve
	// go.work, the acceptance manifest and the frozen suite as well.
	if len(modules) < 2 {
		return nil, errors.New("多模块项目至少需要两个业务模块")
	}
	if len(modules) > (maxProjectFiles-3)/2 {
		return nil, errors.New("模块清单和源码超出项目文件上限")
	}
	files := map[string][]byte{}
	work := "go 1.25.0\n\nuse (\n"
	for _, m := range append(slices.Clone(modules), "acceptance") {
		if !moduleName.MatchString(m) || !token.IsIdentifier(m) || !validPart(m) || !filepath.IsLocal(m) || protected.MatchString(m) || m == "testdata" || m == "main" || files[m+"/go.mod"] != nil {
			return nil, fmt.Errorf("非法或重复模块名 %q", m)
		}
		work += "\t./" + m + "\n"
		files[m+"/go.mod"] = []byte("module project.local/" + m + "\n\ngo 1.25.0\n")
	}
	files["go.work"] = []byte(work + ")\n")
	return files, nil
}

func projectSnapshot(modules []string, files map[string][]byte) (*GoSnapshot, error) {
	s := &GoSnapshot{src: files, Tests: map[string]string{}, modules: modules}
	total := 0
	for name, b := range files {
		total += len(b)
		if total > 2<<20 || len(files) > maxProjectFiles || len(b) > maxBytes || credential.Match(b) || testOverride.Match(b) || bytes.Contains(b, []byte("//go:")) || bytes.Contains(b, []byte("// +build")) {
			return nil, errors.New("项目文件过大、含凭据、测试入口或编译指令")
		}
		s.names = append(s.names, name)
	}
	slices.Sort(s.names)
	h := sha256.New()
	for _, name := range s.names {
		hash := fmt.Sprintf("%x", sha256.Sum256(files[name]))
		fmt.Fprintf(h, "%s\x00%s\n", name, hash)
		if name == SuitePath || supplementPath.MatchString(name) || !strings.HasSuffix(name, ".go") {
			s.Tests[name] = hash
		}
	}
	s.Digest = fmt.Sprintf("%x", h.Sum(nil))
	return s, nil
}

// MatchesDelivery also checks the source directory. The published project
// alone cannot detect edits to an owner's files during a model review.
func (s *GoSnapshot) MatchesDelivery(name string, owner *GoSnapshot, digest string) bool {
	if owner == nil || digest == "" {
		return false
	}
	accounted := 0
	for _, local := range owner.names {
		if local == "debug_test.go" {
			continue
		}
		rel := name + "/" + local
		src, ok := s.src[rel]
		if !ok || !ProjectSource(s.modules, rel) || !bytes.Equal(src, owner.src[local]) {
			return false
		}
		accounted++
	}
	for _, rel := range s.names {
		if strings.HasPrefix(rel, name+"/") && ProjectSource(s.modules, rel) {
			accounted--
		}
	}
	if accounted != 0 {
		return false
	}
	debug, err := s.DebugSnapshot(name, owner)
	return err == nil && debug != nil && debug.Digest == digest
}

// DebugSnapshot compiles only the module's own tests with the published
// implementation and its transitive imports. Never expose independent test
// bodies or execute a worker-supplied shell command. The digest includes
// debug_test.go, imported code and manifests, but not unrelated modules.
func (s *GoSnapshot) DebugSnapshot(name string, owner *GoSnapshot) (*GoSnapshot, error) {
	if !slices.Contains(s.modules, name) || owner == nil {
		return nil, errors.New("模块不属于当前交付")
	}
	test := owner.src["debug_test.go"]
	if len(test) == 0 {
		return nil, nil
	}
	files, err := projectFiles(s.modules)
	if err != nil {
		return nil, err
	}
	files[name+"/debug_test.go"] = test
	need := map[string]bool{name: true}
	queue := []string{name}
	imports := func(src []byte) {
		f, _ := parser.ParseFile(token.NewFileSet(), "module.go", src, parser.ImportsOnly)
		if f == nil {
			return
		}
		for _, i := range f.Imports {
			path, _ := strconv.Unquote(i.Path.Value)
			mod, local := strings.CutPrefix(path, "project.local/")
			if local && !need[mod] && slices.Contains(s.modules, mod) {
				need[mod] = true
				queue = append(queue, mod)
			}
		}
	}
	imports(test)
	for i := 0; i < len(queue); i++ {
		for _, path := range s.names {
			if strings.HasPrefix(path, queue[i]+"/") && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				files[path] = s.src[path]
				imports(s.src[path])
			}
		}
	}
	snap, err := projectSnapshot([]string{name}, files)
	if err != nil {
		return nil, err
	}
	snap.debugModule = name
	return snap, nil
}

// Probe compiles the generated tests against disposable API skeletons.
func Probe(modules []string, stubs map[string]string, suite string) (*GoSnapshot, error) {
	files, err := projectFiles(modules)
	if err != nil {
		return nil, err
	}
	for _, m := range modules {
		files[m+"/stub.go"] = []byte(stubs[m])
	}
	if suite != "" {
		files[SuitePath] = []byte(suite)
	}
	return projectSnapshot(modules, files)
}

// InstallProject is replayable after a restart. Existing files must be exact
// matches to the already approved draft. Never overwrite workspace content.
func (w *Workspace) InstallProject(dir string, modules []string, suite string) error {
	if w == nil || dir == "." || dir == "" {
		return errors.New("自主项目需要工作区内的新目录")
	}
	files, err := projectFiles(modules)
	if err != nil {
		return err
	}
	files[SuitePath] = []byte(suite)
	if _, err = projectSnapshot(modules, files); err != nil {
		return err
	}
	if _, err = w.clean(dir, true); err != nil {
		return err
	}
	if err = w.root.MkdirAll(dir, 0755); err != nil {
		return err
	}
	err = fs.WalkDir(w.root.FS(), dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == dir {
			return err
		}
		rel := strings.TrimPrefix(name, dir+"/")
		if d.IsDir() && files[rel+"/go.mod"] != nil {
			return nil
		}
		if d.Type().IsRegular() && files[rel] != nil {
			b, _, err := w.read(name)
			if err == nil && bytes.Equal(b, files[rel]) {
				return nil
			}
		}
		return errors.New("自主开发需要空目录，已有内容不会覆盖")
	})
	if err != nil {
		return err
	}
	for name, b := range files {
		target, err := w.clean(dir+"/"+name, false)
		if err != nil {
			return err
		}
		if err = w.root.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		f, err := w.root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if errors.Is(err, fs.ErrExist) {
			got, _, readErr := w.read(target)
			if readErr == nil && bytes.Equal(got, b) {
				continue
			}
		}
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		closed := f.Close()
		if err != nil {
			return err
		}
		if closed != nil {
			return closed
		}
	}
	return nil
}

func (w *Workspace) SnapshotProject(dir string, modules []string) (*GoSnapshot, error) {
	if len(modules) == 0 {
		return w.SnapshotGo(dir)
	}
	if w == nil {
		return nil, errors.New("工作区未绑定")
	}
	files, err := projectFiles(modules)
	if err != nil {
		return nil, err
	}
	for name, expected := range files {
		p, err := w.clean(dir+"/"+name, false)
		if err != nil {
			return nil, err
		}
		data, _, err := w.read(p)
		if err != nil || !bytes.Equal(data, expected) {
			return nil, fmt.Errorf("项目配置 %s 被改动或缺失", name)
		}
	}
	for _, m := range append(slices.Clone(modules), "acceptance") {
		pkg, err := w.SnapshotGo(dir + "/" + m)
		if err != nil {
			return nil, err
		}
		for name, data := range pkg.src {
			rel := m + "/" + name
			if rel != SuitePath && !supplementPath.MatchString(rel) && !ProjectSource(modules, rel) {
				return nil, fmt.Errorf("验收范围外的源文件 %s", rel)
			}
			files[rel] = data
		}
	}
	if files[SuitePath] == nil {
		return nil, errors.New("自主验收套件缺失")
	}
	return projectSnapshot(modules, files)
}

func ProjectSource(modules []string, rel string) bool {
	return fs.ValidPath(rel) && slices.Contains(modules, path.Dir(rel)) && goName.MatchString(path.Base(rel)) && !strings.HasSuffix(strings.ToLower(rel), "_test.go")
}

// A module owner may keep a private regression suite alongside their code.
// These files are never published as business logic or acceptance evidence.
func DebugSource(module, rel string) bool {
	return moduleName.MatchString(module) && rel == module+"/debug_test.go"
}

// Publish one validated snapshot of each assigned module after the barrier.
// Workers never write the integration directory. Replace only a file which
// still matches the last runtime publication, or an identical replay.
func (w *Workspace) Assemble(ctx context.Context, dir string, modules []string, owners map[string]string, previous map[string]string) (map[string]string, error) {
	if _, err := projectFiles(modules); err != nil {
		return nil, err
	}
	planned := []Action{}
	hashes := map[string]string{}
	size := 0
	for _, mod := range modules {
		owner, ok := owners[mod]
		if !ok || owner == "" || !fs.ValidPath(owner) {
			return nil, errors.New("模块缺少任务目录")
		}
		snapshot, err := w.SnapshotGo(owner + "/" + mod)
		if err != nil {
			return nil, err
		}
		for _, name := range snapshot.names {
			rel := mod + "/" + name
			if DebugSource(mod, rel) {
				continue
			}
			b := snapshot.src[name]
			size += len(b)
			if !ProjectSource(modules, rel) || size > 2<<20 || len(hashes) >= 80 {
				return nil, errors.New("不允许汇集该业务文件")
			}
			hashes[rel] = fmt.Sprintf("%x", sha256.Sum256(b))
			a, err := w.Prepare("write_file", Args{Path: dir + "/" + rel, Text: string(b)})
			if err != nil {
				return nil, err
			}
			if a.exists {
				current := fmt.Sprintf("%x", a.before)
				if current == hashes[rel] {
					continue
				}
				if current != previous[rel] {
					return nil, fmt.Errorf("交付目录 %s 有外部改动，未覆盖", rel)
				}
			}
			planned = append(planned, a)
		}
		existing, err := w.SnapshotGo(dir + "/" + mod)
		if err != nil {
			return nil, err
		}
		for _, name := range existing.names {
			if hashes[mod+"/"+name] == "" {
				return nil, fmt.Errorf("交付目录有未纳入本轮的源码 %s/%s", mod, name)
			}
		}
	}
	for name := range previous {
		if hashes[name] == "" {
			return nil, fmt.Errorf("原工作目录缺少已交付的 %s", name)
		}
	}
	for _, a := range planned {
		if _, err := w.Execute(ctx, a, true); err != nil {
			return nil, err
		}
	}
	return hashes, nil
}
