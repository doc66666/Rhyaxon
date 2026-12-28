package rhyax

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

// Membership belongs to a task, never to the reusable actor or a chat.
// Owner is bound before the first planning call. A fresh invocation can
// replace Request without acquiring another task's authority or rulings.
type TaskGraph struct {
	Task        string           `json:"task"`
	Lead        string           `json:"lead"`
	Plan        string           `json:"plan,omitempty"`
	ReportFirst bool             `json:"reportFirst,omitempty"`
	Work        []Responsibility `json:"work"`
	Version     int              `json:"version"`
	Pending     *Dispute         `json:"pending,omitempty"`
	Decisions   []Dispute        `json:"decisions,omitempty"`
}
type Responsibility struct {
	ID      string   `json:"id"`
	Worker  string   `json:"worker"`
	Parent  string   `json:"parent,omitempty"`
	Request string   `json:"request,omitempty"`
	Applied int      `json:"applied"`
	Depends []string `json:"depends,omitempty"`
}
type Dispute struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	Request  string `json:"request"`
	Question string `json:"question"`
	Ruling   string `json:"ruling,omitempty"`
}

// Re-evaluate edges at each scheduler event. Waiting for an import consumes
// neither an execution slot nor a model turn. Arbitration uses its own slot.
// Collapse module edges to active owners. Only skip edges inside a cycle
// introduced by grouping several modules under the same owner.
func (e *Engine) waitingForImports(x *Session, a *Axon) bool {
	t := e.project(a.Relay)
	if t == nil || t.Relay.Team == nil || len(t.Relay.Members) == 0 || t.Relay.Fallback != "" {
		return false
	}
	g := t.Relay.Team
	if g.Pending != nil {
		return true
	}
	active := map[string]Responsibility{}
	for _, item := range g.Work {
		if !strings.HasPrefix(item.ID, "module/") {
			continue
		}
		if dep := x.axon(item.Worker); dep != nil && dep.active() && dep.Relay == t.ID && dep.Request == item.Request {
			active[item.ID] = item
		}
	}
	edges := map[string][]string{}
	for _, item := range active {
		for _, id := range item.Depends {
			if dep, ok := active[id]; ok && dep.Worker != item.Worker {
				edges[item.Worker] = appendUnique(edges[item.Worker], dep.Worker)
			}
		}
	}
	for _, upstream := range edges[a.ID] {
		seen := map[string]bool{}
		var reachesMe func(string) bool
		reachesMe = func(worker string) bool {
			if worker == a.ID {
				return true
			}
			if seen[worker] {
				return false
			}
			seen[worker] = true
			return slices.ContainsFunc(edges[worker], reachesMe)
		}
		if !reachesMe(upstream) {
			return true
		}
	}
	return false
}

func (g *TaskGraph) bind(id, actor, request string, deps ...string) {
	item := Responsibility{ID: id, Worker: actor, Request: request, Depends: deps}
	if actor != g.Lead {
		item.Parent = g.Lead
	}
	for i, old := range g.Work {
		if old.ID == id {
			if old.Request == request && old.Worker == actor {
				item.Applied = old.Applied
			}
			g.Work[i] = item
			return
		}
	}
	g.Work = append(g.Work, item)
}
func (g *TaskGraph) ack(a *Axon) bool {
	if !g.member(a) {
		return false
	}
	changed := false
	for i, w := range g.Work {
		if w.Request == a.Request && w.Worker == a.ID && w.Applied != g.Version {
			g.Work[i].Applied = g.Version
			changed = true
		}
	}
	return changed
}
func (g *TaskGraph) needsReconciliation() bool {
	return g != nil && slices.ContainsFunc(g.Work, func(w Responsibility) bool { return w.ID == "implementation" && w.Applied < g.Version })
}
func (g *TaskGraph) member(a *Axon) bool {
	return g != nil && a != nil && a.Relay == g.Task && slices.ContainsFunc(g.Work, func(w Responsibility) bool {
		return w.Worker == a.ID && w.Request == a.Request && w.Request != ""
	})
}

// Resolve dependencies only after the import barrier. A finished member
// may have produced a newer revision while its consumer was queued.
func (r *Relay) dependencyHeads(a *Axon) []string {
	if r.Round < 2 || r.Fallback != "" || !r.Team.member(a) || len(a.Parents) != 1 {
		return nil
	}
	var ids []string
	for _, w := range r.Team.Work {
		if w.Worker != a.ID || w.Request != a.Request || !strings.HasPrefix(w.ID, "module/") {
			continue
		}
		for _, dep := range w.Depends {
			for _, c := range r.Members {
				if c.Module != "" && dep == "module/"+c.Module && c.Worker != a.ID && !c.Failed && c.Revision != "" {
					ids = appendUnique(ids, c.Revision)
				}
			}
		}
	}
	return ids
}

func (m Manager) ensureLead(e *Engine, t *Timer) bool {
	r, x := t.Relay, e.owner()
	if r.Team != nil {
		a := x.axon(r.Team.Lead)
		if a == nil || r.Team.Task != t.ID || a.Relay != t.ID || r.Owner != a.ID {
			e.blockRelay(t, "原执行器与任务记录不一致，已停止派发")
			return false
		}
		return true
	}
	if r.Owner == "" && len(r.History) > 0 {
		r.Owner = r.History[0].Worker
	}
	a := x.axon(r.Owner)
	if a == nil || a.Relay != t.ID {
		slots := e.slots(x)
		if a != nil && !a.active() && e.running[a.ID] == nil && a.Timer == "" && e.project(a.Relay) == nil {
			slots = []slot{{ID: a.ID, Idle: true, Scene: sceneFor(t.Goal)}}
		}
		d, err := m.assign(slots, nil, t.Goal)
		if err != nil {
			return false
		}
		d.Parents = slices.Clone(r.Parents)
		a = e.enqueue(x, d, e.state.id("F"), t.Goal)
		a.Status = "reserved"
		a.Relay = t.ID
	}
	r.Owner = a.ID
	r.Team = &TaskGraph{Task: t.ID, Lead: a.ID, ReportFirst: r.Urgent && reportFirst(t.Goal)}
	r.Team.bind("plan", a.ID, a.Request)
	if r.Acceptance != nil && r.Acceptance.Auto {
		r.Team.bind("contract", a.ID, a.Request, "plan")
		r.Team.bind("tests", a.ID, a.Request, "contract")
	}
	if r.Round > 0 {
		m.assignWork(r, a)
	}
	return true
}

// The Go compiler already checked this dependency graph. Derive edges
// from the approved API, never from free-form agent claims.
func (Manager) assignWork(r *Relay, a *Axon) {
	g := r.Team
	if g == nil {
		return
	}
	deps := []string{"plan"}
	if v := r.Acceptance; v != nil && v.Plan != nil {
		deps = nil
		for _, m := range v.Plan.Modules {
			imports := []string{"contract"}
			if f, err := parser.ParseFile(token.NewFileSet(), m.Name+".go", m.Contract, parser.ImportsOnly); err == nil {
				for _, spec := range f.Imports {
					path, _ := strconv.Unquote(spec.Path.Value)
					if name, ok := strings.CutPrefix(path, "project.local/"); ok && slices.Contains(v.Plan.names(), name) {
						imports = append(imports, "module/"+name)
					}
				}
			}
			worker, request := a.ID, a.Request
			for _, c := range r.Members {
				if c.Module == m.Name {
					worker, request = c.Worker, c.Request
				}
			}
			g.bind("module/"+m.Name, worker, request, imports...)
			if worker == a.ID {
				deps = append(deps, "module/"+m.Name)
			}
		}
		deps = append(deps, "tests")
	}
	review := []string{"implementation"}
	for i, c := range r.Members {
		scope := "member/" + c.Worker
		dep := "plan"
		if c.Module != "" {
			dep = "module/" + c.Module
		}
		if i == 0 && g.ReportFirst {
			if r.Round == 1 {
				g.bind("report", c.Worker, c.Request, "plan")
				g.bind("ruling", g.Lead, a.Request, "report")
			}
			dep = "ruling"
			deps = append(deps, "ruling")
		}
		g.bind(scope, c.Worker, c.Request, dep)
		review = append(review, scope)
	}
	g.bind("implementation", a.ID, a.Request, deps...)
	g.bind("review", g.Lead, a.Request, review...)
}
func (g *TaskGraph) size() int64 {
	if g == nil {
		return 0
	}
	n := len(g.Task) + len(g.Lead) + len(g.Plan)
	for _, w := range g.Work {
		n += len(w.ID) + len(w.Worker) + len(w.Parent) + len(w.Request)
		for _, dep := range w.Depends {
			n += len(dep)
		}
	}
	if g.Pending != nil {
		n += len(g.Pending.Question)
	}
	for _, d := range g.Decisions {
		n += len(d.ID) + len(d.From) + len(d.Request) + len(d.Question) + len(d.Ruling)
	}
	return int64(n)
}

func (g *TaskGraph) context() string {
	if g == nil {
		return ""
	}
	data, _ := json.Marshal(g)
	return string(data)
}
func (g *TaskGraph) snapshot() *TaskGraph {
	if g == nil {
		return nil
	}
	copy := *g
	copy.Work = slices.Clone(g.Work)
	copy.Decisions = slices.Clone(g.Decisions)
	return &copy
}
