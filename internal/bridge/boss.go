package bridge

import (
	"context"
	"slices"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func BossPrompt(mode c.Strategy) (string, error) {
	common := "你是授权子网内此任务的 Boss。先使用授权目录筛选身份、空闲执行槽、CPU、系统架构、工具依赖、文件摘要和能力标签。自报信息必须在执行端复核。只依据已授权能力、在线状态和证据提出结构化意图，由宿主验证、记账和执行。不得自行授权、代签回执或泄露私有上下文。失联先查询原操作，未知写入暂停核对。"
	switch mode {
	case c.Plan:
		return common + "计划模式。拆成有验收条件的无环步骤，分开记录依赖与执行节点。任务、计划版本、步骤和尝试号必须匹配。补充需求只重排受影响的未完成步骤，已验收成果保留。", nil
	case c.Swarm:
		return common + "蜂群模式。一次只向一个获准节点提议交接，等待接受和账本确认，禁止向第三方转委托。无进展回访时冻结该分支，根据证据补信息、改派或停止并通告，禁止无限转发。", nil
	}
	return "", c.ErrUnsupported
}

// Stateless checks for P2's planner. No policy output itself grants access.
func ValidatePlan(p c.AssignmentPlan, f c.Flow, boss string, peers []c.VisiblePeer, now time.Time) error {
	if p.TaskID == "" || p.TaskID != f.TaskID || p.Version != f.PlanVersion+1 || p.Boss != boss || boss == "" {
		return c.ErrConflict
	}
	if _, err := BossPrompt(p.Mode); err != nil {
		return err
	}
	if len(p.Steps) == 0 || len(p.Steps) > 256 {
		return c.ErrInvalid
	}
	allowed := map[[2]string]bool{}
	for _, peer := range peers {
		if !peer.Online {
			continue
		}
		for _, cap := range peer.Capabilities {
			if cap.Online && (cap.ExpiresAt == nil || now.Before(*cap.ExpiresAt)) {
				allowed[[2]string{peer.Node, cap.Name}] = true
			}
		}
	}
	graph := map[string][]string{}
	for _, s := range p.Steps {
		if _, exists := graph[s.ID]; exists || s.ID == "" || strings.TrimSpace(s.Check) == "" {
			return c.ErrInvalid
		}
		if !allowed[[2]string{s.Node, s.Capability}] {
			return c.ErrDenied
		}
		graph[s.ID] = s.Depends
	}
	color := map[string]int{}
	var visit func(string) bool
	visit = func(id string) bool {
		deps, ok := graph[id]
		if !ok || color[id] == 1 {
			return false
		}
		if color[id] == 2 {
			return true
		}
		color[id] = 1
		for _, d := range deps {
			if !visit(d) {
				return false
			}
		}
		color[id] = 2
		return true
	}
	for id := range graph {
		if !visit(id) {
			return c.ErrInvalid
		}
	}
	return nil
}

// CheckAssignments re-reads resource availability for each constrained
// step before a plan is proposed. Execution still requires a scoped grant.
func CheckAssignments(ctx context.Context, who c.Principal, p c.AssignmentPlan, dir c.Directory) error {
	if who.TaskID != p.TaskID || who.Node != p.Boss || who.Subject == "" {
		return c.ErrDenied
	}
	for _, step := range p.Steps {
		if step.Requires == nil {
			continue
		}
		if dir == nil {
			return c.ErrDisabled
		}
		candidates, err := dir.Candidates(ctx, who, *step.Requires)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(candidates, func(r c.Resources) bool { return r.Node == step.Node }) {
			return c.ErrOffline
		}
	}
	return ctx.Err()
}

type Hop struct{ Node, Operation, Evidence string }

// History starts with the root owner. Only include confirmed handoffs and
// progress IDs from the verifier, never transport retries or model claims.
func swarmHistory(history []Hop) (recent []string, seen map[string]bool) {
	seen = make(map[string]bool)
	progress := map[string]bool{}
	for _, h := range history {
		if h.Node == "" || h.Operation == "" || seen[h.Operation] {
			continue
		}
		seen[h.Operation] = true
		if h.Evidence != "" && !progress[h.Evidence] {
			recent = nil
			progress[h.Evidence] = true
		}
		recent = append(recent, h.Node)
	}
	return recent, seen
}

func SwarmFrozen(history []Hop) bool {
	recent, _ := swarmHistory(history)
	return frozenWindow(recent)
}

func frozenWindow(recent []string) bool {
	n := len(recent)
	// Two laps share their middle vertex. Four edges need five vertices.
	for edges := 2; edges <= 4; edges++ {
		if n >= 2*edges+1 && slices.Equal(recent[n-2*edges-1:n-edges], recent[n-edges-1:]) {
			return true
		}
	}
	if n < 5 {
		return false
	}
	start := max(1, n-8)
	hits := 0
	for i := start; i < n; i++ {
		if slices.Contains(recent[:i], recent[i]) {
			hits++
		}
	}
	return hits*4 >= (n-start)*3
}

// CheckHandoff gates a NEW operation before dispatch. The host must first
// resolve replays against its ledger and pass the entire root history here.
func CheckHandoff(history []Hop, bossOnline bool) error {
	if !bossOnline {
		return c.ErrOffline
	}
	recent, seen := swarmHistory(history)
	if len(seen) == 0 {
		return c.ErrInvalid
	}
	if len(seen)-1 >= 8 || frozenWindow(recent) {
		return c.ErrConflict
	}
	return nil
}
