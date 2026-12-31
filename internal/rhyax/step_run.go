package rhyax

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// The same lifecycle applies to planner, worker and reviewer. An input receipt
// proves transfer of the bundle, not that a user clicked the final download.
const StepAttachmentFlow = "步骤通过 files 交接完整附件清单，修订清单会替换本步旧版。依赖文件已由运行时传输并校验，任务汇总成功后工作台自动生成聊天下载入口。"

type stepReceipt struct {
	Files  []string `json:"files"`
	SHA256 string   `json:"bundleSHA256"`
}

// Each own-device step has a private working directory, independent of remote
// IDs and of the chat session. Only declared outputs become portable.
type StepRun struct {
	Space             *workspace.Workspace
	Node, DisplayName string
	Kind              string
	Checks            []string
	Inputs            map[string]string
	receipts          map[string]stepReceipt
	previous          *stepReceipt
	failed            bool
	lastProblem       string
	lastCount         int
}
type StepReport struct {
	Status string   `json:"status"`
	Result string   `json:"result"`
	Files  []string `json:"files"`
}

func (e *Engine) SupportsStepTools() bool {
	_, ok := e.currentModel().(*ChatModel)
	return ok && e.CanRunSteps()
}
func (e *Engine) CanRunSteps() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.localFiles && e.space != nil && !e.stopped
}
func (e *Engine) NewStepRun(kind string) (*StepRun, error) {
	return e.stepDirectory(kind, false)
}
func (e *Engine) stepDirectory(kind string, replica bool) (*StepRun, error) {
	e.mu.Lock()
	if e.space == nil || (!replica && !e.localFiles) || e.stopped {
		e.mu.Unlock()
		return nil, errors.New("当前设备没有工作目录")
	}
	base := e.space.Path()
	e.mu.Unlock()
	dir, err := os.MkdirTemp(base, "axon-")
	if err != nil {
		return nil, err
	}
	w, err := workspace.Open(dir)
	if err != nil {
		return nil, err
	}
	return &StepRun{Space: w, Kind: kind, Inputs: map[string]string{}}, nil
}
func (s *StepRun) Environment() string {
	props := map[string]any{"executingDevice": map[string]string{"node": s.Node, "displayName": s.DisplayName}, "os": runtime.GOOS, "cwd": s.Space.Path(), "inputs": s.Inputs, "delivery": s.Kind}
	if len(s.receipts) > 0 {
		props["verifiedInputs"] = s.receipts
	}
	if s.previous != nil {
		props["previousVersionInCwd"] = s.previous
	}
	if s.Kind != "swarm" {
		props["attachmentFlow"] = StepAttachmentFlow
	}
	env, _ := json.Marshal(props)
	if s.Kind == "swarm" {
		return "\n执行环境 " + string(env) + "。交接文件时在本轮决策 JSON 中附 files 相对路径数组。"
	}
	return "\n执行环境 " + string(env) + "。实际操作后以 JSON 交接 " + `{"status":"done 或 blocked","result":"结果、验证依据或具体障碍","files":["需要交接的相对文件或目录"]}` + "。验收未通过用 blocked。"
}

// Some adapters serialize a swarm decision as a function call bearing
// the action name. Translate its wire shape only. Normal report checks,
// coordinator validation, target grants and deduplication still apply.
func swarmWireAction(s *StepRun, f functionCall) bool {
	if s.Kind == "swarm" {
		switch f.Name {
		case "gather", "handoff", "find", "complete", "escalate":
			return true
		}
	}
	return false
}
func (s *StepRun) decisionCall(f functionCall) (string, bool) {
	if !swarmWireAction(s, f) {
		return "", false
	}
	var args map[string]json.RawMessage
	if json.Unmarshal([]byte(f.Arguments), &args) != nil || args == nil {
		return "", true
	}
	name, _ := json.Marshal(f.Name)
	if action, ok := args["action"]; ok && string(action) != string(name) {
		return "", true
	}
	args["action"] = name
	raw, err := json.Marshal(args)
	if err != nil {
		return "", true
	}
	if _, err = s.Report(string(raw)); err != nil {
		return "", true
	}
	return string(raw), true
}

func (s *StepRun) invoke(ctx context.Context, f functionCall) (string, error) {
	var args workspace.Args
	if err := json.Unmarshal([]byte(f.Arguments), &args); err != nil {
		return "", err
	}
	space := s.Space
	if f.Name != "run_command" && filepath.IsAbs(args.Path) {
		target, rel, err := space.LocalTarget(args.Path)
		if err != nil {
			return "", err
		}
		if target != space {
			defer target.Close()
		}
		space, args.Path = target, rel
	}
	a, err := space.Prepare(f.Name, args)
	if err != nil {
		return "", err
	}
	out, err := space.Execute(ctx, a, true)
	if f.Name == "run_command" {
		s.failed = err != nil || strings.HasPrefix(out, "exit ") && !strings.HasPrefix(out, "exit 0\n")
		if !s.failed && strings.HasPrefix(out, "exit 0\n") {
			s.Checks = append(s.Checks, fmt.Sprintf("%x · %s", sha256.Sum256([]byte(args.Command)), clip(workspace.Redact(out), 360)))
		}
	}
	return out, err
}
func (s *StepRun) Report(text string) (StepReport, error) {
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(text), "```json"), "```"))
	var d StepReport
	// Repair only a terminal report. Never reconstruct a routing action.
	if !json.Valid([]byte(text)) && strings.HasSuffix(text, "\"") {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(text+"}"), &fields) == nil {
			var status, action string
			_ = json.Unmarshal(fields["action"], &action)
			_ = json.Unmarshal(fields["status"], &status)
			key := ""
			if s.Kind == "swarm" && action == "complete" && len(fields) == 2 {
				key = "text"
			}
			if s.Kind != "swarm" && (status == "done" || status == "blocked") {
				key = "result"
			}
			var body string
			if key != "" && json.Unmarshal(fields[key], &body) == nil && strings.TrimSpace(body) != "" {
				fields[key], _ = json.Marshal("输出格式异常，已恢复正文。\n\n" + body)
				encoded, _ := json.Marshal(fields)
				text = string(encoded)
			}
		}
	}
	if s.Kind == "swarm" {
		var decision struct {
			Action string
			Text   string
			Files  []string
		}
		if json.Unmarshal([]byte(text), &decision) != nil || decision.Action == "" || strings.TrimSpace(decision.Text) == "" {
			return d, errors.New("缺少本轮蜂群决策")
		}
		if decision.Action == "complete" && s.failed {
			return d, errors.New("末次操作失败，请核对结果")
		}
		return StepReport{Status: "done", Result: text, Files: decision.Files}, nil
	}
	if json.Unmarshal([]byte(text), &d) != nil || strings.TrimSpace(d.Result) == "" || (d.Status != "done" && d.Status != "blocked") {
		return d, errors.New("尚未提交本步结果，请继续执行或说明阻碍")
	}
	if d.Status == "blocked" {
		return d, nil
	}
	if s.Kind == "files" && len(d.Files) == 0 {
		return d, errors.New("缺少交付文件")
	}
	if (s.Kind == "action" || s.Kind == "verify") && (len(s.Checks) == 0 || s.failed) {
		return d, errors.New("缺少成功执行记录")
	}
	if s.failed {
		return d, errors.New("上一次命令未成功，请核实")
	}
	return d, nil
}

func (e *Engine) ReadStepFiles(dir string, names []string, want string) ([]byte, error) {
	e.mu.Lock()
	ok := e.space != nil && filepath.Dir(dir) == e.space.Path() && (strings.HasPrefix(filepath.Base(dir), "axon-") || strings.HasPrefix(filepath.Base(dir), "sinan-"))
	e.mu.Unlock()
	if !ok {
		return nil, errors.New("交付目录无效")
	}
	w, err := workspace.Open(dir)
	if err != nil {
		return nil, err
	}
	defer w.Close()
	step := StepRun{Space: w}
	files, err := step.Collect(names)
	if err != nil {
		return nil, err
	}
	data, digest, err := files.Pack()
	if err != nil {
		return nil, err
	}
	if digest != want {
		return nil, errors.New("上游文件在交接后已改变")
	}
	return data, nil
}

type StepFiles map[string][]byte

func (f StepFiles) nonempty() bool {
	for _, b := range f {
		if len(b) > 0 {
			return true
		}
	}
	return false
}
func (f StepFiles) Pack() ([]byte, string, error) {
	if len(f) == 0 {
		return nil, "", errors.New("交付目录没有文件")
	}
	if !f.nonempty() {
		return nil, "", errors.New("交付内容全部为空")
	}
	data, err := json.Marshal(f)
	if err != nil || len(data) > workspace.MaxBundle {
		return nil, "", errors.New("交付包超出当前传输容量")
	}
	return data, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

// An action receipt is independent of its optional attachments. Validate the
// action first, then package only actual artifacts inside this invocation.
// Never guess a path from prose or widen the share to an external directory.
func (s *StepRun) CollectDelivery(paths []string) (StepFiles, []string, error) {
	if (s.Kind != "action" && s.Kind != "verify" && s.Kind != "swarm") || len(s.Checks) == 0 || s.failed {
		f, err := s.Collect(paths)
		return f, nil, err
	}
	root, err := os.OpenRoot(s.Space.Path())
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	var valid, omitted []string
	for _, name := range paths {
		p := filepath.Clean(name)
		if filepath.IsAbs(p) {
			if rel, e := filepath.Rel(s.Space.Path(), p); e == nil {
				p = rel
			}
		}
		if filepath.IsLocal(p) && fs.ValidPath(filepath.ToSlash(p)) {
			if info, e := root.Lstat(p); e == nil && (info.IsDir() || info.Mode().IsRegular()) {
				valid = append(valid, p)
				continue
			}
		}
		omitted = append(omitted, workspace.Redact(name))
	}
	if len(valid) == 0 {
		return nil, omitted, nil
	}
	f, err := s.Collect(valid)
	return f, omitted, err
}

func (s *StepRun) Collect(paths []string) (StepFiles, error) {
	root, err := os.OpenRoot(s.Space.Path())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files := StepFiles{}
	left := int64(workspace.MaxBundle)
	for _, name := range paths {
		name = filepath.ToSlash(filepath.Clean(name))
		if !fs.ValidPath(name) || !filepath.IsLocal(name) {
			return nil, errors.New("交付路径应在当前任务目录内")
		}
		err = fs.WalkDir(root.FS(), name, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if strings.EqualFold(d.Name(), ".git") || strings.EqualFold(d.Name(), ".rhyax-history") {
					return fs.SkipDir
				}
				return nil
			}
			if _, ok := files[p]; ok {
				return nil
			}
			if !d.Type().IsRegular() {
				return errors.New("只交接普通文件")
			}
			h, err := root.Open(p)
			if err != nil {
				return err
			}
			defer h.Close()
			b, err := io.ReadAll(io.LimitReader(h, left+1))
			if err != nil {
				return err
			}
			left -= int64(len(b))
			if left < 0 {
				return errors.New("交付包超过传输容量")
			}
			files[p] = b
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}
func (s *StepRun) Import(id string, data []byte, digest string) error {
	if len(data) > workspace.MaxBundle || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return errors.New("文件交接摘要不一致")
	}
	var files StepFiles
	if json.Unmarshal(data, &files) != nil || len(files) == 0 {
		return errors.New("文件交接内容无效")
	}
	if !files.nonempty() {
		return errors.New("交付内容全部为空")
	}
	dir := "input-" + rand.Text()
	if id == "" {
		dir = "."
	}
	r, err := os.OpenRoot(s.Space.Path())
	if err != nil {
		return err
	}
	defer r.Close()
	for _, p := range files.Names() {
		if !fs.ValidPath(p) || !filepath.IsLocal(p) || strings.Contains(p, "\\") {
			return errors.New("交付路径无效")
		}
		name := filepath.Join(dir, p)
		if err := r.MkdirAll(filepath.Dir(name), 0755); err != nil {
			return err
		}
		h, err := r.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return err
		}
		_, err = h.Write(files[p])
		ce := h.Close()
		if err != nil {
			return err
		}
		if ce != nil {
			return ce
		}
	}
	receipt := stepReceipt{Files: files.Names(), SHA256: digest}
	if id != "" {
		s.Inputs[id] = dir
		if s.receipts == nil {
			s.receipts = map[string]stepReceipt{}
		}
		s.receipts[id] = receipt
	} else {
		s.previous = &receipt
	}
	return nil
}
func (f StepFiles) Names() []string {
	var paths []string
	for p := range f {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	return paths
}

// RecordStepFiles publishes the very bytes verified by the planner. Never
// convert binary files to text or regenerate them from the final answer.
func (e *Engine) RecordStepFiles(task, dir string, names []string, digest string) error {
	data, err := e.ReadStepFiles(dir, names, digest)
	if err != nil {
		return err
	}
	var files StepFiles
	if err = json.Unmarshal(data, &files); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped || e.space == nil || e.space.Path() != filepath.Dir(dir) {
		return errors.New("交付时工作目录已更换")
	}
	// Index the complete set in one pass. Keep stable IDs on a replay.
	base := filepath.Base(dir) + "/"
	pending := make(map[string]string, len(files))
	for name, data := range files {
		key := base + name
		if workspace.Redact(key) == key {
			pending[key] = fmt.Sprintf("%x", sha256.Sum256(data))
		}
	}
	e.state.Deliveries = slices.DeleteFunc(e.state.Deliveries, func(d Delivery) bool {
		if d.Root != e.state.Workspace {
			return false
		}
		h, ok := pending[d.Path]
		if !ok {
			return false
		}
		if h == d.Digest && d.Task == task {
			delete(pending, d.Path)
			return false
		}
		return true
	})
	for _, name := range files.Names() {
		if h, ok := pending[base+name]; ok {
			e.state.Deliveries = append(e.state.Deliveries, Delivery{ID: rand.Text(), Task: task, Path: base + name, Root: e.state.Workspace, Digest: h, At: time.Now().UnixMilli()})
		}
	}
	if key := e.state.StepOrigins[task]; key != nil {
		delete(key, digest)
		if len(key) == 0 {
			delete(e.state.StepOrigins, task)
		}
	}
	if err = e.commit(); err != nil {
		e.rollback()
	}
	return err
}

// Remember a producer path privately. It is not a published delivery yet.
// Index it only after the coordinator confirms the task and exact digest.
func (e *Engine) RememberStepOrigin(task, dir, digest string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped || task == "" || digest == "" || e.space == nil || filepath.Dir(dir) != e.space.Path() || !strings.HasPrefix(filepath.Base(dir), "axon-") {
		return errors.New("交付原件不在当前工作目录")
	}
	if e.state.StepOrigins == nil {
		e.state.StepOrigins = map[string]map[string]string{}
	}
	if e.state.StepOrigins[task] == nil {
		e.state.StepOrigins[task] = map[string]string{}
	}
	e.state.StepOrigins[task][digest] = dir
	if err := e.commit(); err != nil {
		e.rollback()
		return err
	}
	return nil
}

// ImportStepCopy only installs inert, digest-bound artifacts in a fresh
// directory. Receiving a project must not require a local execution lane.
func (e *Engine) ImportStepCopy(task string, data []byte, digest string) (string, []string, error) {
	if len(data) > workspace.MaxBundle || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return "", nil, errors.New("文件交接摘要不一致")
	}
	var files StepFiles
	if json.Unmarshal(data, &files) != nil || len(files) == 0 {
		return "", nil, errors.New("文件交接内容无效")
	}
	names := files.Names()
	release := e.beginInstall(task)
	defer release()
	// A crash can occur after recording the files but before the desk journal
	// is committed. Reuse only an exact, still readable copy from this task.
	e.mu.Lock()
	var dirs []string
	origin := e.state.StepOrigins[task][digest]
	for _, d := range e.state.Deliveries {
		if d.Task != task || d.Root != e.state.Workspace {
			continue
		}
		prefix, rel, ok := strings.Cut(filepath.ToSlash(d.Path), "/")
		if ok && rel == names[0] && strings.HasPrefix(prefix, "axon-") {
			dirs = append(dirs, filepath.Join(d.Root, prefix))
		}
	}
	e.mu.Unlock()
	for _, dir := range dirs {
		if _, err := e.ReadStepFiles(dir, names, digest); err == nil {
			return dir, names, nil
		}
	}
	if origin != "" {
		if _, err := e.ReadStepFiles(origin, names, digest); err == nil {
			if err = e.RecordStepFiles(task, origin, names, digest); err != nil {
				return "", nil, err
			}
			return origin, names, nil
		}
	}
	run, err := e.stepDirectory("", true)
	if err != nil {
		return "", nil, err
	}
	dir := run.Space.Path()
	err = run.Import("", data, digest)
	run.Space.Close()
	if err != nil {
		return "", nil, err
	}
	if err = e.RecordStepFiles(task, dir, names, digest); err != nil {
		return "", nil, err
	}
	return dir, names, nil
}
