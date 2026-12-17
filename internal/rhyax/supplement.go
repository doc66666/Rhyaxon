package rhyax

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const extraCasesPrompt = `你是本任务的主 Axon。首版接口和既有测试已经冻结。结合 requirements 只为 updates 新增的业务规则设计 2 到 6 个可执行测试。使用已有公开接口，名称必须与现有用例不同。至少一个 integration 直接使用两个业务模块并验证跨模块状态或结果。覆盖新增规则、边界和相关的旧行为，用精确数值区分冲突规则。covers 只能填 updates 中的编号，必须全部覆盖。不得擅自增加业务要求。不输出代码，只返回 JSON {"cases":[{"name":"Test开头的英文标识符","kind":"integration 或 boundary 或 normal 或 invalid","covers":["更新编号"],"expect":"操作、前置和精确预期"}]}。`
const extraTestsPrompt = `你是独立验收测试作者。只为 design.cases 中列出的补充用例输出一个新文件。输出纯 Go 源码，package acceptance，import "testing" 及所需的 "project.local/模块名"，不要用别名。给每个用例生成一个独立同名顶层测试，直接调用已有公开 API 并以 if 与 t.Fatalf 断言具体值，每个 integration 必须直接使用至少两个业务包。不得生成接口、实现、辅助函数、Skip、recover、子测试、编译指令或输出伪造通过记录。仅验证更新所涉行为。`

const challengePrompt = `你是独立的反例验收 Axon，仅依据 requirements 与公开接口工作，不接触实现、工人报告或旧验收答案。将包含多个条件的需求拆成可单独违反的谓词，为每个高风险条件构造仅改变该量、其他前提仍成立的反例和对照组。优先覆盖 risks 中每个盲点，考虑边界相邻值、同号不同内容逐字段独立改变、位置匹配与子串、错误后的状态、金额与单位混用等适用情形。不能引入需求以外的限制。可以同一个用例顺序执行多组独立断言。用现有 API，至少一个 integration 直接使用两个模块。输出 2 到 8 个全新用例。仅 JSON {"cases":[{"name":"TestChallenge开头的英文标识符","kind":"integration 或 boundary 或 normal 或 invalid","covers":["实际涉及的需求编号"],"expect":"构造、只改变哪一项、具体断言与预期"}]}。`

func uncoveredUpdates(p *Blueprint, all []Criterion) []Criterion {
	seen := map[string]bool{}
	for _, c := range p.Cases {
		for _, id := range c.Covers {
			seen[id] = true
		}
	}
	var add []Criterion
	for _, c := range all {
		if strings.HasPrefix(c.ID, "U") && !seen[c.ID] {
			add = append(add, c)
		}
	}
	return add
}
func (v *verificationJob) extraCases(raw string) ([]TestSpec, error) {
	var set struct{ Cases []TestSpec }
	if json.Unmarshal([]byte(raw), &set) != nil || len(set.Cases) == 0 || len(set.Cases) > 12 {
		return nil, errors.New("补充测试设计无效")
	}
	names := map[string]bool{}
	for _, c := range v.plan.Cases {
		names[c.Name] = true
	}
	ids := map[string]bool{}
	for _, c := range v.added {
		ids[c.ID] = false
	}
	cross := false
	for _, c := range set.Cases {
		if names[c.Name] || c.Name == "" || c.Name == "TestMain" || namedTest.FindString(c.Name) != c.Name || strings.TrimSpace(c.Expect) == "" || len(c.Covers) == 0 || !slices.Contains([]string{"normal", "boundary", "invalid", "integration"}, c.Kind) {
			return nil, fmt.Errorf("补充测试 %s 无效或重名", c.Name)
		}
		names[c.Name] = true
		if c.Kind == "integration" {
			cross = true
		}
		for _, id := range c.Covers {
			if _, ok := ids[id]; !ok {
				return nil, fmt.Errorf("补充测试只覆盖新增需求，编号 %s 不属于本批", id)
			}
			ids[id] = true
		}
	}
	if !cross {
		return nil, errors.New("需要补充跨模块集成测试")
	}
	if v.gaps != nil {
		if len(set.Cases) < 2 {
			return nil, errors.New("至少需要两组反例")
		}
		for _, c := range set.Cases {
			if !strings.HasPrefix(c.Name, "TestChallenge") {
				return nil, errors.New("反例用例必须使用 TestChallenge 前缀")
			}
		}
		return set.Cases, nil
	}
	for id, ok := range ids {
		if !ok {
			return nil, fmt.Errorf("遗漏 %s", id)
		}
	}
	return set.Cases, nil
}

// Only the supplement compiler gets a temporary, additive API view.
// Keep the initial contract and the independent suite immutable.
func (v *verificationJob) supplementView(w *workspace.Workspace) (*Blueprint, []string, error) {
	if len(v.rulings) == 0 {
		return v.plan, nil, nil
	}
	view := *v.plan
	view.Modules = slices.Clone(v.plan.Modules)
	var additions []string
	for i, mod := range view.Modules {
		root := v.owners[mod.Name]
		if root == "" {
			continue
		}
		src, err := w.SnapshotGo(root + "/" + mod.Name)
		if err != nil {
			return nil, nil, err
		}
		contract, names := src.SupplementContract(mod.Name, mod.Contract, v.rulings)
		view.Modules[i].Contract = contract
		additions = append(additions, names...)
	}
	return &view, additions, nil
}

// Changes are tested independently from the implementation and old test bodies.
// The initial suite never gets regenerated or relaxed to match the worker.
func (e *Engine) extendSuite(j *job, usage *Usage) (string, error) {
	v := j.verify
	view, additions, err := v.supplementView(e.space)
	if err != nil {
		return "", err
	}
	data := map[string]any{"requirements": v.required, "updates": v.added, "design": view}
	if len(additions) > 0 {
		data["publicAdditions"] = additions
		data["interfaceNote"] = "design.modules 已含主负责人裁决并已声明的兼容扩展。新增入口或字段可直接用于验证追加需求，原接口和原验收保持不变。只根据用户要求推导断言，不能把接口形状本身当作业务要求。"
	}
	var feedback string
	delta := &Blueprint{Modules: view.Modules}
	role, stage := "update-cases", "为追加需求设计集成测试"
	if v.gaps != nil {
		role, stage = "challenge-cases", "独立拆分需求并设计反例"
		delete(data, "updates")
		data["risks"] = v.gaps.Survived
		var reserved []string
		for _, c := range v.plan.Cases {
			reserved = append(reserved, c.Name)
		}
		data["reservedTestNames"] = reserved
		if v.focused {
			stage = "对未检出的反例补充独立对照"
			data["focus"] = "上轮新增用例依然不能区分 risks。仅针对剩余未检出的条件设计全新的正反对照，用不同于 reservedTestNames 的名称。按发生模块分别构造能观测到差异的场景，不能沿用原来同类样本。若是排序或分类谓词，交换输入顺序与比较双方，构造排序结果直接改变下游可观察状态的情形。只依据用户需求和公开接口，不得添加新限制。"
		}
	}
	// Review feedback and mechanical code generation failures are different
	// stages. A malformed test file must not consume the last plan revision.
	corrections, reviews := 0, 0
	for attempt := 1; corrections < 4 && reviews < 4; attempt++ {
		ask := func(role, stage string) (string, error) {
			if err := e.designProgress(j, attempt, stage, feedback); err != nil {
				return "", err
			}
			buf, _ := json.Marshal(data)
			in := j.input
			if v.gaps != nil {
				in = Input{TaskID: in.TaskID, Lead: in.Lead, Output: "quality"}
			}
			in.Role, in.Goal, in.Usage = role, string(buf), usage
			return e.generateArtifact(j, in, func() error {
				return e.designProgress(j, attempt, stage+"（重新生成完整输出）", feedback)
			})
		}
		data["feedback"] = clip(feedback, 4000)
		if len(delta.Cases) == 0 {
			data["design"] = view
			delete(data, "batch")
			delete(data, "testFunctions")
			delete(data, "tests")
			if v.gaps != nil {
				data["design"] = &Blueprint{Modules: view.Modules}
			}
			raw, err := ask(role, stage)
			if err != nil {
				return "", err
			}
			delta.Cases, err = v.extraCases(raw)
			if err != nil {
				corrections++
				feedback = err.Error()
				continue
			}
			delete(data, "previousCases")
			delete(data, "revision")
		}
		data["design"] = delta
		names := make([]string, len(delta.Cases))
		for i, c := range delta.Cases {
			names[i] = c.Name
		}
		data["testFunctions"] = names
		raw, err := ask("update-tests", "生成增量验收文件")
		if err != nil {
			return "", err
		}
		suite, err := delta.validateSource(raw, true)
		if err != nil {
			corrections++
			data["tests"] = clip(raw, 12000)
			feedback = err.Error() + "。严格按 testFunctions 原样逐个实现并检查，禁止漏项和改名。"
			continue
		}
		data["tests"] = suite
		stub, err := delta.probe(suite)
		if err != nil {
			corrections++
			feedback = err.Error()
			continue
		}
		result, err := stub.Run(j.ctx)
		if err != nil {
			return "", err
		}
		if result.Build != "pass" || result.Test != "fail" || !strings.Contains(result.Output, "panic:") {
			corrections++
			feedback = "补充测试未通过接口编译或未发现空实现 " + result.Output
			continue
		}
		delete(data, "feedback")
		data["batch"] = "本批仅负责 updates 的追加验收。原需求另有冻结测试，只审核新增规则及其涉及的原始约束，不要求本批重复覆盖旧用例。"
		if v.gaps != nil {
			data["batch"] = "本批只审核独立反例及 risks，逐个检查是否能单独区分各项错误，不必重复其他已冻结的测试。"
		}
		decision, err := auditSuite(data, ask)
		if err != nil {
			return "", err
		}
		if !decision.OK {
			reviews++
			feedback = decision.Problem
			if decision.Redesign || decision.Contract {
				// A rejected case does not invalidate the rest of the matrix.
				// Retain expectations for the planner, not stale source for the writer.
				data["previousCases"] = delta.Cases
				data["revision"] = "对照上一版逐项修正被指出的缺口，保留其他正确用例的前提和断言。检查每个受影响的公开入口都有直接调用与可观测结果。可以增加用例，不要用替换既有覆盖的方式填补缺口。返回完整用例集合。"
				delta.Cases = nil
			}
			continue
		}
		next := *v.plan
		next.Cases = append(slices.Clone(next.Cases), delta.Cases...)
		next.Supplements = maps.Clone(next.Supplements)
		if next.Supplements == nil {
			next.Supplements = map[string]string{}
		}
		name := fmt.Sprintf("acceptance/update_%d_test.go", len(next.Supplements)+1)
		next.Supplements[name] = stub.Tests[workspace.SuitePath]
		v.plan, v.draft, v.supplement = &next, suite, name
		return "已复核补充测试", nil
	}
	return "", errors.New("新增规则无法在当前接口下完成实测，保留原验收套件。" + clip(feedback, 500))
}
