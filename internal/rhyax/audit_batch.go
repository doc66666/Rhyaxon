package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const auditBatchScope = "分批复核。逐条复算 design.cases 对应的函数。otherCases 在其他批次验证，仅供核对全局覆盖，勿要求本批实现。"

func auditBoundaries(source string) ([]int, []string, error) {
	fs := token.NewFileSet()
	tree, err := parser.ParseFile(fs, "spec_test.go", source, parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, err
	}
	var offsets []int
	var names []string
	for _, decl := range tree.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			offsets = append(offsets, fs.PositionFor(decl.Pos(), false).Offset)
			names = append(names, fn.Name.Name)
		}
	}
	if len(offsets) == 0 {
		return nil, nil, errors.New("未找到可复核的测试函数")
	}
	return append(offsets, len(source)), names, nil
}

// A single lifecycle test may contain most of a suite. Split at the function
// boundary that minimizes the larger request, excluding the common header.
func auditSplit(offsets []int) int {
	best := 1
	size := func(i int) int {
		return max(offsets[i]-offsets[0], offsets[len(offsets)-1]-offsets[i])
	}
	for i := 2; i < len(offsets)-1; i++ {
		if size(i) < size(best) {
			best = i
		}
	}
	return best
}

// Source order may differ from plan order. Give each reviewer only the
// matching cases as its assignment, with the rest explicitly separated.
func auditParts(data map[string]any) ([2]map[string]any, error) {
	var parts [2]map[string]any
	src, _ := data["tests"].(string)
	offsets, names, err := auditBoundaries(src)
	if err != nil {
		return parts, err
	}
	if len(names) < 2 {
		return parts, errTruncated
	}
	plan, _ := data["design"].(*Blueprint)
	scope, _ := data["batch"].(string)
	cuts := [...]int{0, auditSplit(offsets), len(names)}
	for i := range parts {
		lo, hi := cuts[i], cuts[i+1]
		part := maps.Clone(data)
		part["batch"] = strings.TrimSuffix(scope, auditBatchScope) + auditBatchScope
		part["tests"] = src[:offsets[0]] + src[offsets[lo]:offsets[hi]]
		if plan != nil {
			view := *plan
			view.Cases = nil
			others, _ := data["otherCases"].([]TestSpec)
			others = slices.Clone(others)
			for _, c := range plan.Cases {
				if slices.Contains(names[lo:hi], c.Name) {
					view.Cases = append(view.Cases, c)
				} else {
					others = append(others, c)
				}
			}
			if len(plan.Cases) != len(names) || len(view.Cases) != hi-lo {
				return parts, errors.New("复核函数与用例不一致")
			}
			part["design"], part["otherCases"] = &view, others
			part["testFunctions"] = names[lo:hi]
		}
		parts[i] = part
	}
	return parts, nil
}

// A full review usually completes within a minute. If it stalls, cancel only
// that read-only request and retry on smaller scopes under the parent watch.
const fullAuditWindow = 2 * time.Minute

// The reviewer lives for one design job. Remember the shape of a stalled
// request, never its approval. Revisions must pass fresh checks on both halves.
type draftAuditor struct {
	window  time.Duration
	grouped []TestSpec
}

func (a *draftAuditor) audit(ctx context.Context, model Model, in Input, data map[string]any, usage *Usage, progress func(string) error) (verdict, error) {
	if err := ctx.Err(); err != nil {
		return verdict{}, err
	}

	plan, _ := data["design"].(*Blueprint)
	split := plan != nil && len(plan.Cases) > 1
	group := func(stage string) (verdict, error) {
		if err := progress(stage); err != nil {
			return verdict{}, err
		}
		return parallelAudit(ctx, model, in, data, usage)
	}
	if split && slices.EqualFunc(a.grouped, plan.Cases, func(x, y TestSpec) bool { return x.Name == y.Name }) {
		return group("按原分组复核修订后的全部断言")
	}
	a.grouped = nil
	buf, err := json.Marshal(data)
	if err != nil {
		return verdict{}, err
	}
	in.Role, in.Goal, in.Usage = "spec-audit", string(buf), usage
	tries := 2
	if split {
		tries = 1
	}
	slow := false
	v, err := checkAudit(func(_ string, stage string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := progress(stage); err != nil {
			return "", err
		}
		if !split {
			return model.Generate(ctx, in)
		}
		call, cancel := context.WithTimeout(ctx, a.window)
		defer cancel()
		reply, err := model.Generate(call, in)
		slow = errors.Is(call.Err(), context.DeadlineExceeded)
		return reply, err
	}, "复核需求与断言", tries)
	if ctx.Err() != nil {
		return verdict{}, ctx.Err()
	}
	// Never split a valid rejection into a second chance at approval.
	if !split || err == nil {
		return v, err
	}
	var stage string
	switch {
	case slow && errors.Is(err, context.DeadlineExceeded):
		stage = "整批复核等待过长，分组复核"
	case errors.Is(err, errTruncated):
		stage = "整批复核未完整返回，分组复核"
	case errors.Is(err, errAuditFormat):
		stage = "整批复核结论格式无效，分组复核"
	default:
		return verdict{}, err
	}
	if !errors.Is(err, errAuditFormat) {
		a.grouped = slices.Clone(plan.Cases)
	}
	return group(stage)
}

// Every split must cover complete functions. Both lanes must approve.
func parallelAudit(ctx context.Context, model Model, in Input, data map[string]any, usage *Usage) (verdict, error) {
	parts, err := auditParts(data)
	if err != nil {
		return verdict{}, err
	}
	var results [2]verdict
	var costs [2]Usage
	err = workspace.CheckBatch(ctx, len(results), func(ctx context.Context, i int) error {
		chunk := parts[i]
		var err error
		results[i], err = auditSuite(chunk, func(role, _ string) (string, error) {
			buf, err := json.Marshal(chunk)
			if err != nil {
				return "", err
			}
			input := in
			input.Role, input.Goal, input.Usage = role, string(buf), &costs[i]
			return model.Generate(ctx, input)
		})
		return err
	})
	if usage != nil {
		for _, cost := range costs {
			usage.merge(cost)
		}
	}
	if err != nil {
		return verdict{}, err
	}
	return combineAudits(results), nil
}

// A local edit is possible only when every rejecting lane gave a complete
// correction. The planner handles coverage gaps and contract disputes.
func combineAudits(results [2]verdict) verdict {
	var combined verdict
	var issues []string
	local := true
	for _, v := range results {
		if v.OK {
			continue
		}
		issues = append(issues, v.Problem)
		combined.Contract = combined.Contract || v.Contract
		combined.Redesign = combined.Redesign || v.Redesign
		local = local && v.Redesign && !v.Contract && len(v.Corrections) > 0
		combined.Corrections = append(combined.Corrections, v.Corrections...)
	}
	combined.OK = len(issues) == 0
	combined.Problem = strings.Join(issues, "\n")
	if !local {
		combined.Corrections = nil
	}
	return combined
}
