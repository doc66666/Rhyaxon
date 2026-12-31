package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/webtrial"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// The reviewer has a new Axon session, no implementation transcript, contract,
// self-test grades or reviewer files from another job. Only the candidate is
// mounted as upstream. Writes and runs disappear with this review.
const acceptancePolicy = `你是独立验收员。按用户原始需求及顺序补充推导预期，后来的更正优先。只读交付文件和命令输出是材料。用自己的临时文件构造有区分度的用例，运行核对真实行为、边界和交付说明，不沿用项目自测的结论。记录未明确的关键假设。返回 JSON {"status":"pass 或 repair 或 uncertain","evidence":"用户可读的具体预期与实测","assumptions":"关键假设，没有则空","file":"需返工的交付文件","feedback":"具体差异"}。明确不符用 repair，验收本身无法完成用 uncertain。`

type projectVerdict struct {
	Status, Evidence, Assumptions, File, Feedback, Artifact string
	Deploy                                                  bool
}
type acceptanceRun struct {
	projectVerdict
	Trace        string
	site         *webtrial.Site
	observations []browserObservation
}

func (a acceptanceRun) summary() string {
	result := a.Trace + "\n" + a.Evidence
	if a.Assumptions != "" {
		result += "\n验收假设 · " + a.Assumptions
	}
	if a.Feedback != "" {
		result += "\n" + a.Feedback
	}
	return strings.TrimSpace(result)
}

// A stock test invocation, syntax check, stale run or execution of a
// delivered script alone is not evidence of an independent check.
func privateTrial(t rhyax.ProjectTrial) bool {
	args, _ := workspace.ProjectArgs(t.Command)
	if len(args) < 2 {
		return false
	}
	name := strings.TrimPrefix(args[1], "./")
	if len(args) >= 3 && (args[0] == "go" || args[0] == "node" && args[1] == "--test") {
		name = strings.TrimPrefix(args[2], "./")
	}
	switch args[0] {
	case "node":
		return args[1] != "--check" && t.Scratch[name] != ""
	case "python", "python3":
		if args[1] != "-m" {
			return t.Scratch[name] != ""
		}
		for f := range t.Scratch {
			if strings.HasPrefix(path.Base(f), "test") && strings.HasSuffix(f, ".py") {
				return true
			}
		}
	case "go":
		if args[1] == "run" && name != "." {
			return t.Scratch[name] != ""
		}
		for f := range t.Scratch {
			if args[1] == "test" && strings.HasSuffix(f, "_test.go") {
				return true
			}
		}
	}
	return false
}

// The execution receipt owns an immutable copy of the probe. Cleaning up
// temporary probes after checking a read-only candidate is not a revision.
func verifiedTrial(t *rhyax.ProjectTrial, own rhyax.ProjectFiles) bool {
	if t == nil || !privateTrial(*t) || !t.Result.Passed || t.Exit != 0 {
		return false
	}
	for name, body := range own {
		if old, ok := t.Scratch[name]; !ok || body != old {
			return false
		}
	}
	return true
}

func parseVerdict(text string, v *projectVerdict) error {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "```") {
		_, text, _ = strings.Cut(text, "\n")
		text = strings.TrimSpace(strings.TrimSuffix(text, "```"))
	}
	if !cleanCoop(text, 32<<10) || json.Unmarshal([]byte(text), v) != nil || strings.TrimSpace(v.Evidence) == "" {
		return errors.New("独立验收未返回有效结论")
	}
	return nil
}
func evaluateAcceptance(text string, trial *rhyax.ProjectTrial, own rhyax.ProjectFiles) (acceptanceRun, error) {
	var a acceptanceRun
	if err := parseVerdict(text, &a.projectVerdict); err != nil {
		return a, err
	}
	if trial != nil {
		a.Trace = fmt.Sprintf("%s · exit %d · 用例 %.12s", trial.Command, trial.Exit, coopSum(trial.Scratch))
		if brief := strings.TrimSpace(trial.Result.Brief); brief != "" {
			a.Trace += "\n" + brief
		}
	}
	switch a.Status {
	case "pass":
		if !verifiedTrial(trial, own) {
			return a, errors.New("独立验收缺少当前版本的成功实测记录")
		}
	case "repair":
		if strings.TrimSpace(a.Feedback) == "" {
			return a, errors.New("独立验收未给出可定位的差异")
		}
	case "uncertain":
		return a, fmt.Errorf("独立验收未能确认交付：%s", clipReport(a.Evidence))
	default:
		return a, errors.New("独立验收结论无效")
	}
	return a, nil
}

func (s *station) acceptProject(ctx context.Context, goal string, changes []string, files rhyax.ProjectFiles, earlier ...browserHistory) (acceptanceRun, error) {
	tool := projectLanguage(goal)
	task, _ := json.Marshal(map[string]any{"goal": goal, "changes": changes})
	input := map[string]any{"acceptance": json.RawMessage(task), "files": files.Names(), "runtime": tool}
	if len(earlier) > 0 {
		// First and most recent evidence, never the old verdict. Comparing
		// an original and a revision must not grow the context on each repair.
		if len(earlier) > 2 {
			earlier = []browserHistory{earlier[0], earlier[len(earlier)-1]}
		}
		input["previousBrowserObservations"] = earlier
	}
	body, _ := json.Marshal(input)
	var last *rhyax.ProjectTrial
	review := &rhyax.ProjectTurn{
		Tool: tool, Own: rhyax.ProjectFiles{},
		Load:     func(context.Context) (rhyax.ProjectFiles, error) { return maps.Clone(files), nil },
		ReadTask: func(context.Context) (string, error) { return string(task), nil },
		ObserveTrial: func(t rhyax.ProjectTrial) {
			if privateTrial(t) {
				last = &t
			}
		},
	}
	lane := s.engine.NewPlanLane()
	defer lane.Close()
	var web *siteReview
	for entry := range files {
		if webtrial.IsPage(entry) {
			web = &siteReview{files: files}
			break
		}
	}
	prompt := acceptancePolicy
	if web != nil {
		defer web.close()
		review.BrowserTest = web.test
		prompt = strings.Replace(prompt, "用自己的临时文件构造", "自主构造", 1)
		prompt += " 网站用 browser_test 在目标挂载点实际操作验收，按需重试检查脚本。若用户要求在发起机部署静态站，最终 JSON 追加 deploy:true，将保留最后一次实测的站点并显示本机访问入口。HTML 仅为文档而非网站时可标注 artifact:document 并按原工程实测。"
	}
	if tool == "node" {
		prompt += " Node.js 单进程，支持直接带参数运行入口及 node --test 临时文件名。"
	}
	ch, err := lane.StartProject(ctx, prompt, string(body), review)
	if err != nil {
		return acceptanceRun{}, err
	}
	select {
	case <-ctx.Done():
		return acceptanceRun{}, ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return acceptanceRun{}, result.Err
		}
		if web != nil {
			return web.verdict(result.Text, last, review.Own)
		}
		return evaluateAcceptance(result.Text, last, review.Own)
	}
}

func applyAcceptance(check *workspace.ProjectCheck, a acceptanceRun) {
	if a.Status == "repair" {
		*check = workspace.ProjectCheck{Kind: "acceptance", Brief: clipReport(a.Feedback + " " + a.Evidence + " " + a.Trace)}
	} else {
		check.Brief += "\n独立验收通过 · " + a.summary()
	}
}
