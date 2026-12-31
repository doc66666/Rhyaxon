package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/sandbox"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type Model interface {
	Name() string
	Generate(context.Context, Input) (string, error)
}

type Input struct {
	toolImages      *[]string
	localFiles      bool
	attachmentPaths []string
	recentIssues    string
	receipt         *turnReceipt
	drafts          []string
	scheduleChoices []Choice
	projectTurn     *ProjectTurn
	planPrompt      string
	delegatedTools  *DelegatedTools
	external        []ExternalTool
	selection       *mcpSelection
	mcpSession      *mcpSession
	mcpScope        [32]byte
	contextOverride int
	patrol          *operationPatrol
	Simple          bool
	fastWriter      bool
	Network, Health string

	onProgress                             func()
	compactRecent                          func(string, []string) (string, error)
	lastTool                               *toolObservation
	debugInProgress                        func() bool
	evidence                               bool
	Unsandboxed                            bool
	Home                                   string
	Space                                  string
	Inspect                                bool
	continuation                           *continuation
	TaskID, Lead, Coordination             string
	PlanningTeam                           bool
	ReportFirst                            bool
	Capabilities                           CapabilityPort
	desk                                   CapabilityPort
	Coordinate                             func(context.Context, functionCall) error
	ReadyToVerify                          func() bool
	MultiProject                           bool
	DebugModule                            string
	Acceptance                             bool
	dispatchOnly                           bool
	Step                                   string
	Targets                                []string
	Snapshots                              []string
	Guidance                               string
	Preference, Output                     string
	WorkMethods                            string
	Quote                                  *Exchange
	Usage                                  *Usage
	Role, Goal, Context, Roster, Workspace string
	Images                                 []string
	Compact                                func(string) (string, error)
	Stream                                 func(string)
	Tool                                   func(context.Context, functionCall) (string, error)
}

type job struct {
	unpublished           map[string]string
	toolImages            []string
	plan                  *PlanLane
	delivery              bool
	debugFailed           bool
	debugReceipt          string
	reworkMerge           bool
	preflight             bool
	reviewFailure         string
	repeatedCases         []TestSpec
	reviewRules           []Criterion
	contradiction         string
	guides                []string
	scope                 *taskSpace
	inspectFiles, missing []string
	ownedModules          []string
	chatLog               continuation
	completedText         string
	lastTool              toolObservation
	parked                bool
	dispute               string
	teamVersion           int
	teamContext           string
	decisions             []Dispute
	initialProject        bool
	verify                *verificationJob
	modules               []string
	goDir, checkedDigest  string
	checkedModules        []ModuleCheck
	stale                 bool
	review                bool
	previewAt             time.Time
	interrupt             context.CancelFunc
	seen                  int
	finishing             bool
	declined              bool
	instructions          string
	effects               map[string]effect
	suggestion            string
	outputs               map[string]string
	timer                 bool
	session, key, message string
	epoch                 int
	input                 Input
	ctx                   context.Context
	cancel                context.CancelFunc
	parents, tags, images []string
	turn                  *pool.Turn
	gate                  chan bool
	accepted              bool
}

// The manager and workers share a single commit point, never a model lock.
// Only a bounded number of actual inference calls exist, regardless of how many
// sessions, pending messages and suspended actors the manager is tracking.
type Engine struct {
	// Serialize installs for a single task, never unrelated tasks or chat.
	publishing      map[string]chan struct{}
	localFiles      bool
	localFileMu     sync.Mutex
	externalWriters map[string]*job
	chatMCP         mcpSession
	rounds          map[roundKey]roundTranscript
	network, health string
	patrol          time.Time
	lastFallback    int
	retriever       c.MemoryRetriever
	vectorQuery     VectorQuery
	workMethods     func(context.Context, string) string
	capabilities    CapabilityPort
	externalTools   func() []ExternalTool
	taskDesk        func(string) CapabilityPort
	ranking         bool
	prepared        *rankedMemory
	reclaiming      bool
	reclaimAfter    time.Time
	probeSandbox    func(context.Context) error
	owned           bool
	days, recallDay string
	recalled        []*Message
	quit            chan struct{}
	subnet          chan SubnetNotice
	checked         uint64
	retryAt         int64
	mu              sync.Mutex
	state           State
	view            []byte
	console         []byte
	consoleFiles    []Delivery
	changed         chan struct{}
	path            string
	modelMu         sync.RWMutex
	model           Model
	planSlots       int
	delegates       delegationPool
	running         map[string]*job
	stopped         bool
	wg              sync.WaitGroup
	space           *workspace.Workspace
	preview         Preview
	stream          chan struct{}
	pool            *pool.Store
	media, temp     string
}

func New(path string, model Model) (*Engine, error) {
	return NewWithWorkspace(path, model, nil)
}

func NewWithWorkspace(path string, model Model, w *workspace.Workspace) (*Engine, error) {
	return NewAt(path, model, w, false)
}

func NewAt(path string, model Model, w *workspace.Workspace, explicit bool) (*Engine, error) {
	return newAt(path, model, w, explicit, false)
}

// NewLocalAt is the loopback application. Embedded engines retain their
// caller-managed approval policy. Sessions received from peers never inherit it.
func NewLocalAt(path string, model Model, w *workspace.Workspace, explicit bool) (*Engine, error) {
	return newAt(path, model, w, explicit, true)
}
func newAt(path string, model Model, w *workspace.Workspace, explicit, localFiles bool) (*Engine, error) {
	if model == nil {
		return nil, errors.New("missing model")
	}
	s, err := load(path)
	if err != nil {
		return nil, err
	}
	base := path
	temp := ""
	if path == "" {
		temp, err = os.MkdirTemp("", "rhyax-runtime-")
		if err != nil {
			return nil, err
		}
		base = temp + "/state"
	}
	p, err := pool.Open(base + ".pool.git")
	if err != nil {
		return nil, err
	}
	p.Join(s.Sessions[0].ID, s.Legacy)
	owned := false
	if explicit && w != nil {
		s.Root = w.Path()
	}
	if s.Root != "" && !explicit {
		w, err = workspace.Open(s.Root)
		if err != nil {
			return nil, fmt.Errorf("工作目录不可用，请通过 -Workspace 重新指定: %w", err)
		}
		owned = true
	}
	s.Model = model.Name()
	s.Provider = "OpenAI 兼容"
	s.WorkerModel = s.Model
	s.Effort = ""
	s.Workspace = ""
	if w != nil {
		s.Workspace = w.Path()
	}
	for _, t := range s.Timers {
		if r := t.Relay; r != nil {
			if r.Legacy != nil && len(r.Members) == 0 {
				r.Legacy.Round = 1
				r.Members = []Contribution{*r.Legacy}
				r.Legacy = nil
			}
			if r.Root != s.Workspace {
				r.Paused, r.Reason = true, "请切回创建任务时的工作目录"
			} else if r.Phase == "working" || len(s.Sessions[0].helpers(t)) > 0 {
				r.Paused, r.Reason = true, "服务已重启，请核对已有产物后恢复"
			}
		}
	}
	if m, ok := model.(*ChatModel); ok {
		s.WorkerModel = m.worker
		if m.deep {
			s.Provider = "DeepSeek"
			s.Effort = m.effort
		}
		if m.bundled {
			s.Provider = "本地模型"
		}
	}
	e := &Engine{localFiles: localFiles, pool: p, media: base + ".media", temp: temp, state: s, path: path, model: model, running: make(map[string]*job), changed: make(chan struct{}), space: w, stream: make(chan struct{})}
	e.days = base + ".days"
	e.probeSandbox = sandbox.Probe
	e.owned = owned
	e.quit = make(chan struct{})
	e.subnet = make(chan SubnetNotice, 32)
	e.mu.Lock()
	e.reviewLegacySchedules()
	err = e.commit()
	e.mu.Unlock()
	if err != nil {
		e.Close()
		return nil, err
	}
	// A read-only review can restart immediately. Preserve its release flag
	// and the clock cursor, even if we crashed between rounds.
	e.mu.Lock()
	err = e.maintenance(time.Now(), true)
	e.mu.Unlock()
	if err != nil {
		e.Close()
		return nil, err
	}
	e.wg.Add(1)
	go e.clockLoop()
	return e, nil
}

// FreeSlots is a point-in-time hint. It never reserves a worker.
func (e *Engine) FreeSlots() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.freeLocked()
}

// Capacity distinguishes a busy worker that can accept queued work from a
// directory-only node. Zero in the saved settings means no admission limit.
func (e *Engine) Capacity() (free int, queueable, unlimited bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	free = e.freeLocked()
	return free, free == 0 && e.acceptsLocked(), free > 0 && e.state.AxonLimit == 0
}
func (e *Engine) acceptsLocked() bool {
	m, ok := e.currentModel().(interface{ NetworkOnly() bool })
	return !e.stopped && (!ok || !m.NetworkOnly())
}
func (e *Engine) saturated(n int) bool {
	return e.state.AxonLimit > 0 && n >= e.state.AxonLimit
}
func (e *Engine) freeLocked() int {
	if !e.acceptsLocked() {
		return 0
	}
	if e.state.AxonLimit == 0 {
		return int(^uint(0) >> 1)
	}
	free := e.state.AxonLimit - e.planSlots
	for _, j := range e.running {
		if j.message == "" && j.verify == nil && j.dispute == "" && !j.preflight && !j.review && j.gate == nil && !j.parked {
			free--
		}
	}
	return max(free, 0)
}

// Snapshot bytes are immutable. SSE consumers subscribe to a version, so slow
// browsers coalesce notifications rather than delaying dispatch.
func (e *Engine) Snapshot() ([]byte, uint64, <-chan struct{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.view, e.state.Version, e.changed
}

func (e *Engine) rollback() {
	e.state = State{}
	if err := json.Unmarshal(e.view, &e.state); err != nil {
		panic(err)
	}
}

func (e *Engine) commit() error {
	e.syncFlows()
	e.state.Version++
	data, err := json.Marshal(e.state)
	if err == nil {
		err = save(e.path, data)
	}
	if err != nil {
		return fmt.Errorf("保存本地状态失败: %w", err)
	}
	e.view = data
	e.pruneTranscripts(time.Now())
	e.console = nil
	e.consoleFiles = nil
	close(e.changed)
	e.changed = make(chan struct{})
	e.drainCleanup()
	return nil
}

func (e *Engine) Send(c Command) (string, error) {
	return e.send(c, nil)
}

// SendTracked keeps a CLI waiter attached to its own turn even if another
// terminal or the desktop submits an identical message at the same time.
func (e *Engine) SendTracked(c Command) (string, error) {
	var request string
	_, err := e.send(c, &request)
	return request, err
}

func (e *Engine) send(c Command, request *string) (string, error) {
	if len(c.Images) > 0 {
		if c.Op != "chat" && c.Op != "steer" {
			return "", errors.New("附件只允许随消息提交")
		}
		if m, ok := e.currentModel().(*ChatModel); ok && m.bundled {
			return "", errors.New("当前本地文本模型不支持图片，请连接视觉模型")
		}
	}
	ranked := e.rank(c)
	images, err := e.storeImages(c.Images)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return "", errors.New("服务已停止")
	}
	if c.AttachmentRoot != "" && c.AttachmentRoot != e.state.Workspace {
		return "", errors.New("工作目录已变化，请重新添加附件")
	}
	if c.Session == "" {
		c.Session = e.owner().ID
	}
	if c.Session != e.owner().ID && c.Op != "approve" && c.Op != "reject" {
		return "", errors.New("仅限当前用户")
	}
	if c.Op == "approve" || c.Op == "reject" {
		return e.decideTool(c)
	}
	e.prepared = ranked
	defer func() { e.prepared = nil }()
	var previous int
	if request != nil && c.Op == "chat" {
		previous = len(e.owner().Messages)
	}
	id, err := e.command(c, images)
	if err != nil {
		e.rollback()
		return "", err
	}
	if c.Op == "workspace" {
		return id, nil
	}
	if request != nil && c.Op == "chat" {
		for i, m := range e.owner().Messages {
			if i >= previous && m.Role == "user" {
				*request = m.ID
				break
			}
		}
	}
	if err = e.schedule(); err != nil {
		return "", err
	}
	return id, nil
}

func (e *Engine) Close() {
	e.mu.Lock()
	select {
	case <-e.quit:
		e.mu.Unlock()
		return
	default:
		close(e.quit)
	}
	e.stopped = true
	e.drainDelegations()
	clear(e.rounds)
	for _, j := range e.running {
		j.cancel()
	}
	e.mu.Unlock()
	e.wg.Wait()
	if e.owned && e.space != nil {
		e.space.Close()
	}
	if e.temp != "" {
		os.RemoveAll(e.temp)
	}
}

func (e *Engine) schedule() error {
	var launch, stop []*job
	var wake []*job
	var resume []*job
	fore, bg := 0, e.planSlots
	reviewing := false
	verifying := false
	designing := false
	arbitrating := false
	for _, j := range e.running {
		if j.preflight || j.review || j.verify != nil || j.dispute != "" {
			arbitrating = arbitrating || j.dispute != ""
			reviewing = reviewing || j.review
			verifying = verifying || j.verify != nil && !j.verify.design
			designing = designing || j.verify != nil && j.verify.design
			t := e.project(j.key)
			if t == nil || t.Relay.Paused || j.epoch != t.Relay.Epoch {
				stop = append(stop, j)
			}
			continue
		}
		if j.message != "" {
			fore++
			continue
		}
		a := e.state.session(j.session).axon(j.key)
		if a == nil || a.Epoch != j.epoch {
			stop = append(stop, j)
		}
		if j.gate == nil && !j.parked {
			bg++
		}
	}
	for _, j := range e.running {
		if j.gate == nil || e.saturated(bg) {
			continue
		}
		a := e.state.session(j.session).axon(j.key)
		if a != nil && a.Epoch == j.epoch && a.Status == "accepted" {
			a.Status = "running"
			resume = append(resume, j)
			bg++
		}
	}
	// Resume suspended attempts before admitting new background work. They
	// own their Git turns but consume no worker slot while awaiting a ruling.
	for _, j := range e.running {
		if !j.parked || e.saturated(bg) {
			continue
		}
		a := e.state.session(j.session).axon(j.key)
		t := e.project(j.input.TaskID)
		if a != nil && a.Epoch == j.epoch && t != nil && !t.Relay.Paused && t.Relay.Team != nil && t.Relay.Team.Pending == nil {
			wake = append(wake, j)
			bg++
		}
	}
	// Lead planning and review never queue ahead of user chat.
	for _, t := range e.state.Timers {
		r := t.Relay
		if r == nil || r.Paused {
			continue
		}
		if r.Root != e.state.Workspace {
			e.blockRelay(t, "请切回创建任务时的工作目录")
			continue
		}
		if r.Phase != "waiting" && !(Manager{}).ensureLead(e, t) {
			continue
		}
		if r.Phase == "draining" {
			e.resumeSingle(t)
			continue
		}
		if r.Urgent && !r.probed && r.Round == 0 && r.Phase != "waiting" && e.space != nil {
			if e.running[t.ID] == nil {
				launch = append(launch, &job{key: t.ID, epoch: r.Epoch, session: e.owner().ID, preflight: true})
			}
			continue
		}
		if r.Team != nil && r.Team.Pending != nil {
			if !arbitrating && e.running[t.ID] == nil {
				if j := e.arbitrationJob(t); j != nil {
					launch = append(launch, j)
					arbitrating = true
				}
			}
			continue
		}
		if r.Phase == "ready" {
			e.assignRound(t)
		}
		// Completion is a level-triggered barrier. It never interrupts a
		// member, and no verification can observe a partially written round.
		if len(e.owner().helpers(t)) > 0 || e.owner().workingFor(t.ID) != nil || e.running[r.Owner] != nil {
			continue
		}
		// Restored projects must pass the same independent checks as new ones.
		cursor := e.deliveredThrough(t)
		pendingDelivery := e.needsDelivery(t)
		if a := r.Acceptance; a != nil && a.Auto && r.Round > 0 && r.Phase == "review" && !pendingDelivery && a.Latest.Passed() && !r.needsDebugRepair() {
			strength := a.Latest.Strength
			if strength == nil || strength.ProbeVersion != workspace.CurrentProbeVersion || a.needsExtraCases(e.requirements(t)) || a.Probe != nil || a.Draft != "" {
				r.Phase = "verify"
			} else if len(strength.Survived)+len(strength.Inconclusive) > 0 {
				e.blockRelay(t, "仍有反例待核实，未标记完成")
				continue
			}
		}
		if a := r.Acceptance; r.Phase == "verify" && e.running[t.ID] == nil && a != nil {
			v := &verificationJob{dir: a.Dir, locked: a.Locked, plan: a.Plan, draft: a.Draft, design: a.Auto && a.Plan == nil}
			if a.Auto && a.Plan != nil && a.Locked != nil && a.Draft == "" && a.ContractGap == "" && len(r.Inbox) > 0 {
				v.added = uncoveredUpdates(a.Plan, e.requirementsThrough(t, cursor))
				v.design = len(v.added) > 0
			}
			v.supplement = a.Supplement
			v.challenge = a.Auto && a.Plan != nil && r.Round > 0 && !pendingDelivery
			if v.challenge && a.Probe != nil && !v.design && a.Draft == "" {
				v.design = true
				v.gaps = a.Probe
				v.focused = len(a.FocusedRisks) > 0
				v.added = e.requirements(t)
			}
			if a.Plan != nil && r.Round > 0 {
				v.owners = scopeFor(t, r.Owner).Source
				v.published = a.Published
				if a.Auto && r.Fallback == "" && len(r.Members) > 0 && len(r.History) == r.Round {
					v.recheck = true
					v.round = r.Round
					for i := len(r.History) - 1; i >= 0; i-- {
						if checks := r.History[i].Debug; len(checks) > 0 {
							v.prior = slices.Clone(checks)
							break
						}
					}
				}
			}
			if v.design && designing || !v.design && verifying {
				continue
			}
			if v.design {
				designing = true
				v.required = e.requirementsThrough(t, cursor)
				if v.plan != nil && len(r.Inbox) > 0 && r.Team != nil {
					for _, decision := range r.Team.Decisions {
						v.rulings = append(v.rulings, decision.Ruling)
					}
				}
			} else {
				verifying = true
			}
			launch = append(launch, &job{key: t.ID, epoch: r.Epoch, session: e.owner().ID, verify: v, input: Input{TaskID: t.ID, Lead: r.Owner, Output: r.Owner, Preference: e.preference(r.Owner)}})
		}
		if r.Phase == "review" && !reviewing && e.running[t.ID] == nil {
			if r.Round > 0 && len(r.History) == r.Round {
				h := &r.History[r.Round-1]
				h.Members = r.roundMembers()
				h.Team = r.Team.snapshot()
			}
			if j := e.reviewJob(t); j != nil {
				launch = append(launch, j)
				reviewing = true
			}
		}
	}
	for _, x := range e.state.Sessions {
		if fore < 1 {
			for _, m := range x.Messages {
				if !m.Pending {
					continue
				}
				agenda, drafts, choices := e.scheduleSnapshot(x, m.ID)
				var recent string
				if x == e.owner() {
					recent = e.recentChatIssues(time.Now())
				}
				j := &job{key: m.ID, message: m.ID, session: x.ID, images: m.Images, input: Input{Role: "chat", Network: e.network, Health: e.health, Goal: m.Text, Workspace: e.state.Workspace, Context: e.foregroundContext(x, m), Roster: e.roster(x, m.Candidates) + agenda, drafts: drafts, scheduleChoices: choices, recentIssues: recent, Preference: e.preference("front"), Targets: m.Candidates}}
				launch = append(launch, j)
				fore++
				break
			}
		}
		for _, a := range x.Axons {
			if e.saturated(bg) {
				break
			}
			if a.Status != "queued" || e.running[a.ID] != nil || e.waitingForImports(x, a) {
				continue
			}
			a.Status = "running"
			a.Epoch++
			pref := ""
			if x.Peer == "" {
				pref = e.preference(a.ID)
				if a.Timer != "" {
					pref = e.preference("timer")
				}
			}
			var excerpt string
			// Reuse the bounded owner conversation for a new local handoff. A
			// pinned version, quote or resumed branch already has its own history.
			if x == e.owner() && a.Timer == "" && a.Relay == "" && !a.Local && a.Quote == "" && a.RunQuote == nil && len(a.Parents) == 0 && !pool.HasSelector(a.Goal) && x.messageByID(a.Request) != nil {
				excerpt = workspace.Redact(e.dialogWindow(x, a.Request, a.Goal, true))
			}
			if x == e.owner() && a.Timer == "" && len(e.recalled) > 0 && !pool.HasSelector(a.Goal) &&
				anyText(a.Goal, "暂存", "调回", "调取", "载入", "找回", e.recallDay) {
				excerpt = e.recalledContext(a.Goal)
			}
			if a.Error != "" && a.Relay == "" {
				excerpt += "\n正在恢复暂停的工作。先核对上次记录和最新文件，接着未完成部分执行。不要重放已完成的操作或重新使用审批。"
				a.Error = ""
			}
			step := ""
			role := "execute"
			if a.Advisory {
				role = "member"
			}
			goDir := ""
			initialProject := false
			var modules []string
			home := a.ID + "/" + a.Request
			lead := ""
			var scope *taskSpace
			var owned []string
			parents := a.Parents
			merge := false
			if t := e.project(a.Relay); t != nil {
				if heads := t.Relay.dependencyHeads(a); len(heads) > 0 {
					parents = e.pool.ReworkParents(x.ID, a.Parents[0], heads)
					merge = len(parents) > 1
				}
				scope = scopeFor(t, a.ID)
				home = scope.Home
				lead = t.Relay.Owner
				step = t.Relay.instruction()
				if t.Relay.Acceptance != nil {
					goDir = t.Relay.Acceptance.Dir
					modules = t.Relay.Acceptance.Plan.names()
					initialProject = len(modules) > 0 && t.Relay.Round == 1
				}
				for _, name := range modules {
					if scope.Source[name] == scope.Home {
						owned = append(owned, name)
					}
				}
				if a.Advisory {
					c := t.Relay.member(a.ID)
					if c == nil || c.Request != a.Request {
						a.Status = "failed"
						e.blockRelay(t, "协作分工缺失")
						continue
					}
					step = "你的工作：" + c.Step + "\n主负责人的步骤仅供协调：" + clip(t.Relay.Step, 800)
					if len(modules) > 0 {
						step += "\n" + t.Relay.Acceptance.instructions()
					}
					if t.Relay.Team != nil && t.Relay.Team.ReportFirst {
						step += "用户要求先上报再裁决。对于用户指出且尚无裁决的冲突，应首先用 raise_conflict 上报，主任务草稿不能替代裁决。"
					}
				} else if len(t.Relay.Members) > 0 {
					for _, c := range t.Relay.Members {
						step += "\n成员 " + c.Worker + " 负责 " + c.Step
					}
				}
				if len(owned) > 1 && !scope.Unsandboxed {
					step += "\n你本人负责的模块按依赖顺序为 " + strings.Join(owned, "、") + "。先完成这些模块的实现，再为每个模块分别补齐自测。可用一条 go test -v 命令同时验证多个自有模块。用 read_file 读取其他模块的文件，勿在当前目录拼接其他成员的路径。"
				}
			}
			launch = append(launch, &job{key: a.ID, epoch: a.Epoch, session: x.ID, parents: parents, reworkMerge: merge, tags: a.Tags, images: a.Images, timer: a.Timer != "", goDir: goDir, modules: modules, initialProject: initialProject, scope: scope, ownedModules: owned,
				input: Input{Role: role, Home: home, Space: scope.describe(), TaskID: a.Relay, Lead: lead, Goal: a.Goal, Step: step, Workspace: e.state.Workspace, Quote: x.exchange(a.Quote), Preference: pref, Output: a.ID, Context: excerpt, MultiProject: len(modules) > 0}})
			project := e.project(a.Relay)
			if a.RunQuote != nil {
				launch[len(launch)-1].input.Quote = a.RunQuote
			}
			launch[len(launch)-1].input.Simple = project == nil || project.Relay.Simple
			launch[len(launch)-1].input.Unsandboxed = a.Unsandboxed || scope != nil && scope.Unsandboxed
			if len(owned) == 1 && !scope.Unsandboxed {
				launch[len(launch)-1].input.DebugModule = owned[0]
			}
			bg++
		}
	}
	// Do not change live workers until a durable version exists.
	if err := e.commit(); err != nil {
		e.rollback()
		return err
	}
	for _, j := range stop {
		j.cancel()
	}
	for _, j := range wake {
		j.parked = false
	}
	for _, j := range resume {
		j.gate <- j.accepted
		j.gate = nil
	}
	// Wake once after the inbox and any invalidated approval are durable.
	for _, j := range e.running {
		if j.interrupt == nil || j.gate != nil {
			continue
		}
		a := e.state.session(j.session).axon(j.key)
		if a != nil && a.Epoch == j.epoch && e.superseded(j, a) {
			j.interrupt()
		}
	}
	for _, j := range launch {
		if m, ok := e.currentModel().(*ChatModel); ok {
			j.input.contextOverride = e.state.ContextWindows[m.windowKey()]
		}
		j.input.localFiles = e.localFiles && j.session == e.owner().ID && j.plan == nil && j.input.projectTurn == nil && j.input.planPrompt == ""
		if j.input.assetAccess() && !j.timer && j.input.TaskID == "" && len(attachedPaths(j.input.Goal)) == 0 {
			j.input.attachmentPaths = e.owner().recentInputs(j.input.Home)
		}
		e.takeTranscript(j)
		// Jobs are owned by the Axon. Individual transports, probes and
		// renewable execution leases have their own lifetimes.
		j.ctx, j.cancel = context.WithCancel(context.Background())
		e.running[j.key] = j
		e.wg.Add(1)
		go e.run(j)
	}
	e.drainDelegations()
	return nil
}

var errDispatch = errors.New("dispatch")

// A foreground turn can delegate work but cannot choose an actor, authorize
// an operation or inject a fabricated goal. Manager always receives user text.
func (e *Engine) infer(j *job, in Input) (string, error) {
	if j.preflight {
		return "沙箱自检", e.probeSandbox(j.ctx)
	}
	if j.verify != nil {
		if j.verify.design {
			if len(j.verify.added) > 0 {
				return e.extendSuite(j, in.Usage)
			}
			return e.design(j, in.Usage)
		}
		return e.verify(j)
	}
	images, err := e.imageURLs(j.images)
	if err != nil {
		return "", err
	}
	in.Images = images
	if j.dispute != "" {
		return e.currentModel().Generate(j.ctx, in)
	}
	if j.review {
		if len(j.repeatedCases) > 0 {
			rules, err := checkCaseRules(j.ctx, e.currentModel(), j.reviewRules, j.repeatedCases, in.Usage)
			if err != nil {
				return "", err
			}
			if !rules.OK {
				j.contradiction = clip(workspace.Redact(rules.Problem), 430)
				// Preserve the diagnostic through run's empty-response guard.
				return j.contradiction, nil
			}
		}
		if in.Inspect && e.space != nil {
			e.inspectionInput(j, &in)
		}
		result, err := e.currentModel().Generate(j.ctx, in)
		if err == nil && j.checkedDigest != "" {
			snapshot, readErr := e.space.SnapshotProject(j.goDir, j.modules)
			if readErr != nil {
				return "", readErr
			}
			j.stale = snapshot.Digest != j.checkedDigest
			for _, check := range j.checkedModules {
				root := j.scope.Source[check.Module]
				if j.stale || !strings.HasPrefix(root, check.Owner+"/") {
					j.stale = true
					break
				}
				files, err := e.space.SnapshotGo(root + "/" + check.Module)
				if err != nil {
					return "", err
				}
				j.stale = !snapshot.MatchesDelivery(check.Module, files, check.Digest)
			}
		}
		return result, err
	}
	// Owner conversations and their local workers may read on demand.
	// Plans receive only their granted step inputs, never this ambient port.
	if j.plan == nil && in.projectTurn == nil {
		var lookup func(context.Context, string) string
		e.mu.Lock()
		if j.session == e.owner().ID {
			if in.Role == "chat" || in.Role == "execute" || in.Role == "member" {
				lookup = e.workMethods
			}
			in.Capabilities = e.capabilities
			if j.message != "" {
				in.mcpSession = &e.chatMCP
			}
			if e.externalTools != nil {
				in.external = e.externalTools()
			}
			if j.message != "" && e.taskDesk != nil {
				in.desk = e.taskDesk(in.Goal)
			}
		}
		e.mu.Unlock()
		if lookup != nil {
			in.WorkMethods = lookup(j.ctx, in.Goal)
		}
	}
	if j.message != "" {
		in.Stream = func(text string) { e.partial(j, text) }
		return e.currentModel().Generate(j.ctx, in)
	}
	if j.plan == nil && e.space != nil {
		if err := j.prepareModules(e.space); err != nil {
			return "", err
		}
	}
	begin := e.pool.BeginManaged
	if j.reworkMerge {
		begin = e.pool.BeginRework
	}
	t, err := begin(j.session, j.key, workspace.Redact(in.Goal), j.tags, j.parents)
	if err != nil {
		return "", err
	}
	j.turn = t
	if scope := in.delegatedTools; j.plan != nil && scope != nil && scope.Run != nil && in.Role == "delegate" && in.projectTurn == nil {
		step := scope.Run
		in.planPrompt += step.Environment()
		in.lastTool = &j.lastTool
		in.Tool = func(ctx context.Context, f functionCall) (string, error) {
			if scope.BeforeTool != nil && f.Name != "list_files" && f.Name != "search_text" && f.Name != "read_file" {
				if err := scope.BeforeTool(); err != nil {
					return "", err
				}
			}
			result, problem := step.invoke(ctx, f)
			note := result
			if problem != nil {
				note = problem.Error()
			}
			id, err := t.RecordToolID(f.Name, workspace.Redact(note))
			if err != nil {
				return "", err
			}
			j.lastTool = toolObservation{id: id}
			return result, problem
		}
	}
	if p := in.projectTurn; p != nil {
		p.upstream, err = p.Load(j.ctx)
		if err == nil {
			_, err = p.tree()
		}
		if err != nil {
			_ = t.Finish("interrupted", "")
			return "", err
		}
		in.lastTool = &j.lastTool
		in.evidence = true
		in.Tool = func(ctx context.Context, f functionCall) (string, error) {
			j.lastTool = toolObservation{}
			if f.Name == "read_evidence" {
				var q struct {
					ID    string
					Start int
				}
				if json.Unmarshal([]byte(f.Arguments), &q) != nil {
					return "", errors.New("证据参数无效")
				}
				return t.Evidence(q.ID, q.Start)
			}
			out, callErr := p.invoke(ctx, f)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			record := out
			if p.record != "" {
				record = p.record
			}
			if f.Name == "read_file" && callErr == nil {
				var q struct{ Path string }
				_ = json.Unmarshal([]byte(f.Arguments), &q)
				j.lastTool.path = strings.TrimPrefix(q.Path, "./")
			}
			if callErr != nil {
				record = callErr.Error()
			}
			id, err := t.RecordToolID(f.Name, workspace.Redact(record))
			j.lastTool.id = id
			if err != nil {
				return "", err
			}
			return out, callErr
		}
	}
	if in.TaskID != "" && in.Lead != "" && !in.Unsandboxed {
		in.Coordinate = func(ctx context.Context, call functionCall) error { return e.coordinate(ctx, j, call) }
	}
	in.Snapshots = j.parents
	if len(j.parents) > 0 {
		e.mu.Lock()
		for _, v := range j.parents {
			if r := e.pool.Invocation(v); r != "" {
				e.touch("run:"+r, time.Now())
			}
		}
		e.mu.Unlock()
	}
	if in.MultiProject && j.scope != nil && !j.scope.Unsandboxed {
		in.debugInProgress = j.debugInProgress
	}
	in.compactRecent = func(summary string, live []string) (string, error) {
		history, err := t.CompactRetaining(workspace.Redact(summary), live)
		if err != nil {
			return "", err
		}
		return history + j.projectChecklist() + j.debugReceipt, nil
	}
	in.Compact = func(summary string) (string, error) { return in.compactRecent(summary, nil) }
	if j.plan == nil && e.space != nil {
		if j.initialProject && j.scope == nil {
			in.ReadyToVerify = j.initialSourcesWritten
		}
		in.evidence = true
		in.lastTool = &j.lastTool
		in.Tool = func(ctx context.Context, f functionCall) (string, error) {
			j.lastTool = toolObservation{}
			if f.Name == "suggest_preference" {
				var request struct{ Text string }
				if json.Unmarshal([]byte(f.Arguments), &request) != nil || strings.TrimSpace(request.Text) == "" {
					return "", errors.New("请提供建议内容")
				}
				j.suggestion = clip(workspace.Redact(request.Text), 240)
				return "仅提出建议，等待用户确认，继续本次任务", nil
			}
			if f.Name == "read_evidence" {
				var q struct {
					ID    string
					Start int
				}
				if json.Unmarshal([]byte(f.Arguments), &q) != nil {
					return "", errors.New("证据参数无效")
				}
				return t.Evidence(q.ID, q.Start)
			}
			text, err := e.tool(ctx, j, f)
			if errors.Is(err, context.Canceled) {
				// An obsolete authorization/turn has no tool result. Keep the
				// cancellation signal intact for the continuation.
				return text, err
			}
			label, body := f.Name, text
			if err != nil {
				label += " 失败"
				body = err.Error()
			}
			var fields struct{ Path string }
			if j.lastTool.path != "" {
				// Use identical evidence labels for task-relative and mounted paths.
				label += " " + j.lastTool.path
			} else if json.Unmarshal([]byte(f.Arguments), &fields) == nil && fields.Path != "" {
				label += " " + clip(fields.Path, 160)
			}
			if _, direct := directTool(in.Goal); direct && len(in.Images) == 0 {
				label, body = f.Name, "本机操作已完成"
				if err != nil {
					body = "本机操作失败"
				}
			}
			id, saveErr := t.RecordToolID(workspace.Redact(label), workspace.Redact(body))
			if saveErr != nil {
				return "", saveErr
			}
			j.lastTool.id = id
			if in.debugInProgress != nil && err == nil {
				j.noteDebug(f, text)
			}
			return text, err
		}
	}
	in.monitorOperations()
	result, err := e.executeTurn(j, in)
	if err == nil && in.patrol != nil && in.patrol.paused {
		err = errStalled
	}
	if in.Quote != nil {
		// Already sent with its original message roles. Store it once for
		// future invocations, never twice in the current model input.
		reference := "上轮问题 · " + in.Quote.Question + "\n上轮答复 · " + in.Quote.Answer
		if saveErr := t.Record(reference); saveErr != nil {
			return "", saveErr
		}
	}
	if err == nil {
		err = j.ctx.Err()
	}
	result = strings.TrimSpace(result)
	if j.plan != nil && err == nil && workspace.Redact(result) != result {
		err = c.ErrInvalid
	}
	if (j.plan == nil && len(result) > 1<<20 || j.plan != nil && len(result) > workspace.AssetLimit) && err == nil {
		result = ""
		err = errors.New("回复超过传输容量，未将截断的内容标为完成，请分段生成")
	}
	if result == "" && err == nil {
		err = errors.New("模型没有返回内容")
	}
	stage := "end"
	if j.timer {
		stage = "scheduled"
	}
	record := workspace.Redact(result)
	if err == nil && len(j.unpublished) > 0 {
		var missing []string
		for path, reason := range j.unpublished {
			missing = append(missing, path+" · "+reason)
		}
		result = "以下成果未通过保存核验。\n" + strings.Join(missing, "\n")
		err = errIncompleteWork
	}
	if _, direct := directTool(in.Goal); j.plan == nil && err == nil && !direct && in.Simple && (declaresIncomplete(result) || j.lastTool.id == "" && !strings.Contains(result, "\n") && strings.HasPrefix(strings.TrimSpace(result), "未完成：")) {
		err = errIncompleteWork
	}
	if err != nil {
		stage = "interrupted"
		record = ""
		if errors.Is(err, errIncompleteWork) {
			record = workspace.Redact(result)
		}
	}
	if _, direct := directTool(in.Goal); j.plan == nil && direct && len(in.Images) == 0 && err == nil {
		stage = "local"
		record = "本机操作完成"
	}
	// A Git checkpoint does not need a model request. Keep evidence intact
	// even when this turn is not opened again.
	if saveErr := t.Finish(stage, record); saveErr != nil {
		return "", saveErr
	}
	if stage == "end" {
		j.completedText = record
	}
	return result, err
}

func (e *Engine) run(j *job) {
	defer e.wg.Done()
	defer j.cancel()
	in := j.input
	in.toolImages = &j.toolImages
	in.Usage = &Usage{}
	if j.message != "" {
		in.receipt = &turnReceipt{}
	}
	result, err := e.infer(j, in)
	if err == nil {
		err = j.ctx.Err()
	}
	result = strings.TrimSpace(result)
	if (j.plan == nil && len(result) > 1<<20 || j.plan != nil && len(result) > workspace.AssetLimit) && err == nil {
		result = ""
		err = errors.New("回复超过传输容量，未将截断的内容标为完成，请分段生成")
	}
	if result == "" && err == nil {
		err = errors.New("模型没有返回内容")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.running, j.key)
	if e.stopped {
		return
	}
	x := e.state.session(j.session)
	x.Usage.merge(*in.Usage)
	if j.preflight {
		if t := e.project(j.key); t != nil && !t.Relay.Paused && t.Relay.Epoch == j.epoch {
			t.Relay.probed = true
			if errors.Is(err, sandbox.ErrUnavailable) {
				e.singleMode(t, err)
			} else if err != nil {
				t.Relay.probed = false
				e.blockRelay(t, "沙箱自检未完成，请恢复后重试。")
			}
		}
	} else if j.dispute != "" {
		e.arbitrated(j, result, err)
	} else if j.verify != nil {
		e.verified(j, err)
	} else if j.review {
		e.reviewed(j, result, err)
	} else if j.message != "" {
		e.setPreview(Preview{})
		for _, m := range x.Messages {
			if m.ID != j.message {
				continue
			}
			m.Pending = false
			if in.receipt != nil && (in.Usage.Calls != 0 || in.receipt.Issue != "") {
				in.receipt.Calls, in.receipt.Tokens = in.Usage.Calls, in.Usage.Tokens
				m.Turn = in.receipt
			}
			var steer *steerRequest
			if errors.As(err, &steer) {
				err = e.forward(x, m, steer.Request)
				if err == nil {
					break
				}
			}
			var change *scheduleChange
			if errors.As(err, &change) && x == e.owner() {
				if change.Action == "remove" {
					e.proposeRemoval(change.Target, m.ID, in.scheduleChoices)
					break
				}
				if change.Draft == "" && change.When == "" && change.Goal == "" && len(in.drafts) == 0 {
					e.proposeTimer(m.Text, m.ID, time.Now())
					break
				}
				if change.Draft == "" && len(in.drafts) > 0 && (change.Goal == "" || change.When == "") {
					e.notice("还不能确定要修改哪份日程，请在对应的草稿中修改。", nil)
					break
				}
				err = e.reviseSchedule(*change, m.ID, in.drafts, time.Now())
				if errors.Is(err, errScheduleTime) {
					// Leave a usable draft. Never confirm or mutate an unrelated registration.
					if change.Draft != "" {
						e.notice("时间还不明确，已保留原草稿。", nil)
					} else {
						e.notice("想在什么时候执行？", &Card{Kind: "when", Source: m.ID, Draft: &Timer{Goal: change.Goal}})
					}
					break
				}
				if err == nil {
					break
				}
			}
			var pref *preferenceChange
			if errors.As(err, &pref) && x == e.owner() {
				if e.hasCard("preference") {
					e.notice("还有一条偏好待确认，请先保存或取消。", nil)
					break
				}
				if pref.Text == "" {
					pref.Text = m.Text
				}
				e.proposePreference(pref.Text, pref.Scope)
				m.Reviewed = true
				break
			}
			if errors.Is(err, errDispatch) {
				err = e.dispatch(x, m, m.Text)
				if err == nil {
					break
				}
			}
			if err != nil {
				result = "这次没能完成，" + err.Error()
			}
			reply := e.state.message(x, "assistant", result)
			reply.ReplyTo = m.ID
			reply.WebSearches, reply.WebReads = in.Usage.WebSearches, in.Usage.WebReads
			reply.Failed = err != nil
			break
		}
	} else if a := x.axon(j.key); a != nil {
		a.LastActive = time.Now().UnixMilli()
		if j.turn != nil {
			a.Revision = j.turn.Head()
		}
		if a.Epoch == j.epoch {
			a.Approval = nil
			a.Quote = ""
			a.RunQuote = nil
			if err != nil {
				a.Status = "failed"
				a.Error = err.Error()
				if a.Relay == "" && a.Timer == "" && resumable(err) {
					a.Status = "paused"
					switch {
					case errors.Is(err, errIncompleteWork):
						if strings.HasPrefix(result, "受本任务工具") || strings.Contains(result, "本轮工具预算已耗尽") {
							result = "任务未完成，已有进度已保留。"
						}
						result += "\n工作已暂停，可以补充要求后恢复。"
					case errors.Is(err, errModelOffline):
						result = "模型连接暂未恢复。任务已暂停，已有进度已保留，网络恢复后可以继续。"
					default:
						result = err.Error()
					}
				} else {
					result = "这次没能完成，" + err.Error()
				}
				if errors.Is(err, errDenied) {
					a.Status = "cancelled"
					result = "已停止，没有执行这项操作。"
				}
			} else {
				a.Status = "completed"
				a.Result = clip(result, 300)
			}
			if t := e.project(a.Relay); t != nil {
				if err == nil && j.turn != nil && !t.Relay.Paused {
					e.keepTranscript(j, a.Revision, j.completedText)
				}
				e.roundFinished(t, a, result, err)
			} else {
				m := e.state.message(x, "assistant", result)
				m.WebSearches, m.WebReads = in.Usage.WebSearches, in.Usage.WebReads
				m.Failed = err != nil
				if j.timer {
					m.Text = "定时任务 · " + clip(a.Goal, 60) + "\n\n" + result
				}
				m.ReplyTo = a.Request
				m.Version = a.Revision
				_, direct := directTool(a.Goal)
				m.Local = direct && len(j.images) == 0
				if j.timer {
					e.recordRun(m, a.Timer, a.Goal, a.Request)
				}
			}
			if j.suggestion != "" && x == e.owner() {
				e.proposePreference(j.suggestion, a.ID)
			}
		} else if a.Status == "queued" && a.Revision != "" {
			a.Parents = []string{a.Revision}
		}
	}
	if err := e.schedule(); err != nil {
		e.stopped = true
		for _, other := range e.running {
			other.cancel()
		}
		log.Print(err)
	}
}
