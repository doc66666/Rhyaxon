package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const auditBatchScope = "分批复核。用完整设计核对需求覆盖，逐条复算当前批次的所有函数，其他函数在独立批次验证，不能因未在本批展示而否决。"

func auditBoundaries(source string) ([]int, error) {
	fs := token.NewFileSet()
	tree, err := parser.ParseFile(fs, "spec_test.go", source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var offsets []int
	for _, decl := range tree.Decls {
		if _, ok := decl.(*ast.FuncDecl); ok {
			offsets = append(offsets, fs.PositionFor(decl.Pos(), false).Offset)
		}
	}
	if len(offsets) == 0 {
		return nil, errors.New("未找到可复核的测试函数")
	}
	return append(offsets, len(source)), nil
}

// Use only on a complete, already validated matrix. Both lanes see every
// requirement and expected result. Never reuse approval of unchanged text.
func parallelAudit(ctx context.Context, model Model, in Input, data map[string]any, usage *Usage) (verdict, error) {
	src, _ := data["tests"].(string)
	offsets, err := auditBoundaries(src)
	if err != nil {
		return verdict{}, err
	}
	plan, _ := data["design"].(*Blueprint)
	n := len(offsets) - 1
	if plan == nil || n < 2 || n != len(plan.Cases) {
		return verdict{}, errors.New("复核函数与用例数量不一致")
	}
	var results [2]verdict
	var costs [2]Usage
	err = workspace.CheckBatch(ctx, len(results), func(ctx context.Context, i int) error {
		chunk := maps.Clone(data)
		scope, _ := data["batch"].(string)
		chunk["batch"] = scope + auditBatchScope
		chunk["tests"] = src[:offsets[0]] + src[offsets[i*n/2]:offsets[(i+1)*n/2]]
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
