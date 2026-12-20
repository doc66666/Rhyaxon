package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type caseCorrection struct {
	Name   string `json:"name"`
	Expect string `json:"expect"`
}

// A package-local declaration error need not invalidate all the working
// contracts. Import cycles and unresolved references can cross boundaries.
func (p *Blueprint) localContractError(diagnostic string) string {
	if p == nil || p.SuiteHash != "" || len(p.Cases) != 0 {
		return ""
	}
	var module string
	for _, match := range sourceDiagnostic.FindAllStringSubmatch(strings.ReplaceAll(diagnostic, "\\", "/"), -1) {
		if !strings.HasPrefix(match[0], match[1]+"/stub.go:") ||
			!anyText(match[2], "redeclared", "imported and not used", "other declaration of") ||
			module != "" && module != match[1] {
			return ""
		}
		module = match[1]
	}
	if !slices.Contains(p.names(), module) {
		return ""
	}
	return module
}

func (p *Blueprint) repairedContract(module, raw string) (*Blueprint, error) {
	var fix Module
	if p == nil || p.SuiteHash != "" || len(p.Cases) != 0 || json.Unmarshal([]byte(raw), &fix) != nil || fix.Name != module {
		return nil, errors.New("只允许修正未冻结的指定模块接口")
	}
	modules := slices.Clone(p.Modules)
	for i, m := range modules {
		if m.Name == module {
			modules[i].Contract = fix.Contract
			return validateModules(modules)
		}
	}
	return nil, errors.New("接口修正未匹配原模块")
}

// A contract rejection invalidates approval, but an additive interface
// change can still reuse the text of the previous candidate. The caller must
// compile against the new stubs and perform a fresh independent audit.
type draftCandidate struct {
	plan   *Blueprint
	source string
}

func (d *draftCandidate) forPlan(next *Blueprint) string {
	if d.plan == nil || d.plan.SuiteHash != "" || next.SuiteHash != "" || len(next.Cases) != 0 ||
		len(d.plan.Cases) == 0 || !slices.Equal(d.plan.names(), next.names()) {
		return ""
	}
	trial := *next
	trial.Cases = slices.Clone(d.plan.Cases)
	src, err := trial.validateTests(d.source)
	if err != nil {
		return ""
	}
	next.Cases = trial.Cases
	return src
}

// A reviewer can propose a small revision of an unfrozen matrix. Neither
// coverage nor the set of functions can change. No proposal grants a pass:
// validate, compile against stubs and audit the full file from scratch.
func (p *Blueprint) correctDraft(source string, review verdict) *draftRepair {
	if review.OK || review.Contract || !review.Redesign || strings.TrimSpace(review.Problem) == "" ||
		len(review.Corrections) == 0 || len(review.Corrections)*2 > len(p.Cases) || p.SuiteHash != "" {
		return nil
	}
	next := *p
	next.Cases = slices.Clone(p.Cases)
	seen := map[string]bool{}
	for _, fix := range review.Corrections {
		i := slices.IndexFunc(p.Cases, func(c TestSpec) bool { return c.Name == fix.Name })
		expect := strings.TrimSpace(fix.Expect)
		if i < 0 || seen[fix.Name] || expect == "" || expect == strings.TrimSpace(p.Cases[i].Expect) {
			return nil
		}
		seen[fix.Name] = true
		next.Cases[i].Expect = expect
	}
	patch := next.revisedDraft(source, p.Cases)
	if patch != nil {
		p.Cases = next.Cases
	}
	return patch
}

var errDraftAssembly = errors.New("分组草稿不完整")

// Only mechanical rendering of a freshly planned large matrix runs in parallel.
// Each lane gets its own usage counter and all provider calls are counted
// even on cancellation or fallback. No workspace files exist at this point.
func parallelDraft(ctx context.Context, model Model, in Input, plan *Blueprint, required []Criterion) (string, error) {
	var parts [2]string
	var costs [2]Usage
	var invalid [2]error
	mid := (len(plan.Cases) + 1) / 2
	groups := [2][]TestSpec{plan.Cases[:mid], plan.Cases[mid:]}
	render := func(ctx context.Context, i int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		group := &Blueprint{Modules: plan.Modules, Cases: groups[i]}
		input := in
		names := make([]string, len(group.Cases))
		for n, c := range group.Cases {
			names[n] = c.Name
		}
		data := map[string]any{"requirements": required, "design": group, "part": i + 1, "testFunctions": names}
		if invalid[i] != nil {
			input.fastWriter = false
			data["feedback"] = clip(workspace.Redact(invalid[i].Error()), 460) + "。只重写本组。逐个核对 testFunctions 中的名称、覆盖和实际导入。"
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		input.Goal = string(raw)
		input.Usage = &costs[i]
		src, err := model.Generate(ctx, input)
		if errors.Is(err, errTruncated) && ctx.Err() == nil {
			// An incomplete artifact is local to this group. Preserve the
			// sibling's work and retry only the missing functions.
			invalid[i] = err
			return nil
		}
		if err != nil {
			return err
		}
		parts[i], invalid[i] = group.validateTests(src)
		return nil
	}
	err := workspace.CheckBatch(ctx, len(groups), render)
	// Repair only one invalid half. If both failed, let the normal full
	// writer retry once with the diagnostics, without two more requests.
	if err == nil && (invalid[0] == nil) != (invalid[1] == nil) {
		for i, diag := range invalid {
			if diag != nil {
				err = render(ctx, i)
				break
			}
		}
	}
	if in.Usage != nil {
		for _, c := range costs {
			in.Usage.merge(c)
		}
	}
	if err != nil {
		return "", err
	}
	for i, diag := range invalid {
		if diag != nil {
			return "", fmt.Errorf("%w，第 %d 组，%s", errDraftAssembly, i+1, clip(workspace.Redact(diag.Error()), 320))
		}
	}
	return plan.assembleDraft(parts[:])
}

// Inputs have passed per-group syntax and test-name checks. Keep complete
// top-level functions in group order, deduplicate imports and enforce the
// original all-module checks before the compiler sees the combined file.
func (p *Blueprint) assembleDraft(parts []string) (string, error) {
	var body strings.Builder
	imports := []string{}
	for _, src := range parts {
		fs := token.NewFileSet()
		f, err := parser.ParseFile(fs, "group.go", src, parser.SkipObjectResolution)
		if err != nil || f.Name.Name != "acceptance" {
			return "", errDraftAssembly
		}
		for _, imp := range f.Imports {
			name, err := strconv.Unquote(imp.Path.Value)
			if imp.Name != nil || err != nil {
				return "", errDraftAssembly
			}
			if !slices.Contains(imports, name) {
				imports = append(imports, name)
			}
		}
		for _, decl := range f.Decls {
			if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.IMPORT {
				continue
			}
			if _, ok := decl.(*ast.FuncDecl); !ok {
				return "", errDraftAssembly
			}
			body.WriteString(src[fs.PositionFor(decl.Pos(), false).Offset:fs.PositionFor(decl.End(), false).Offset])
			body.WriteByte('\n')
		}
	}
	var header strings.Builder
	header.WriteString("package acceptance\nimport (\n")
	for _, name := range imports {
		fmt.Fprintf(&header, "%q\n", name)
	}
	header.WriteString(")\n")
	out, err := p.validateTests(header.String() + body.String())
	if err != nil {
		return "", fmt.Errorf("%w，%s", errDraftAssembly, clip(workspace.Redact(err.Error()), 320))
	}
	return out, nil
}

// A missing function is repairable only after every function present has
// passed structural checks. Never apply this to a frozen suite.
type missingTests struct {
	source string
	cases  []TestSpec
}

func (m *missingTests) Error() string { return "未实现 " + m.cases[0].Name }

func (p *Blueprint) fillDraft(err error) *draftRepair {
	var missing *missingTests
	if p.SuiteHash != "" || !errors.As(err, &missing) || len(missing.cases) >= len(p.Cases) {
		return nil
	}
	return &draftRepair{original: missing.source, complete: p, Cases: missing.cases}
}

func renderDraft(patch **draftRepair, role, stage string, ask func(string, string) (string, error)) (string, error) {
	if *patch != nil {
		current := *patch
		writer, label := "repair-tests", fmt.Sprintf("局部修正 %d 个测试函数", len(current.Functions))
		if current.complete != nil {
			writer, label = role, fmt.Sprintf("%s（补齐 %d 个遗漏函数）", stage, len(current.Cases))
		}
		raw, err := ask(writer, label)
		*patch = nil
		if err != nil {
			return "", err
		}
		if current.complete != nil {
			group := Blueprint{Modules: current.complete.Modules, Cases: current.Cases}
			if part, err := group.validateTests(raw); err == nil {
				if combined, err := current.complete.assembleDraft([]string{current.original, part}); err == nil {
					return combined, nil
				}
			}
		} else if fixed, err := current.splice(raw); err == nil {
			return fixed, nil
		}
		// Discard malformed fragments. Never keep a partially applied edit.
	}
	return ask(role, stage)
}

func draftInput(role string, patch *draftRepair, data map[string]any) []byte {
	var body any = data
	switch role {
	case "testgen", "update-tests":
		if patch != nil && patch.complete != nil {
			input := maps.Clone(data)
			delete(input, "feedback")
			delete(input, "tests")
			input["design"] = &Blueprint{Modules: patch.complete.Modules, Cases: patch.Cases}
			names := make([]string, len(patch.Cases))
			for i, c := range patch.Cases {
				names[i] = c.Name
			}
			input["testFunctions"] = names
			body = input
		}
	case "repair-tests":
		body = patch
	case "map-cases":
		body = map[string]any{"allowed": data["mapAllowed"], "cases": data["mapCases"]}
	}
	raw, _ := json.Marshal(body)
	return raw
}

const repairTestsPrompt = `你负责修正尚未冻结的验收测试草稿。若含 compiler，只修复编译问题，依据 modules 中的真实签名和字段，保持输入、操作和预期不变。若含 revised，应按重新设计后的 cases 更新对应函数的输入、操作和预期，重新核算具体断言。两种情形都必须保持每个用例的名称与断言强度。按原顺序输出 functions 中所有同名完整测试函数的 Go 源码。沿用 imports 中已有的包，不输出包名、导入、辅助函数、注释或 Markdown，不要求实现新接口。`

var draftLocation = regexp.MustCompile(`(?m)^(?:\.[/\\])?acceptance[/\\]spec_test\.go:([0-9]+):[0-9]+:`)

type draftFunction struct {
	start, end int
	Name       string `json:"name"`
	Source     string `json:"source"`
}

type draftRepair struct {
	complete  *Blueprint
	original  string
	Imports   string          `json:"imports"`
	Compiler  string          `json:"compiler,omitempty"`
	Revised   bool            `json:"revised,omitempty"`
	Modules   []Module        `json:"modules"`
	Functions []draftFunction `json:"functions"`
	Cases     []TestSpec      `json:"cases"`
}

// Only pre-freeze compiler diagnostics or changes in the planned cases
// can select functions. Never select from free-form review or test output.
func (p *Blueprint) draftRepair(source, diagnostic string) *draftRepair {
	if p.SuiteHash != "" || strings.Contains(diagnostic, "too many errors") {
		return nil
	}
	lines := map[int]bool{}
	for _, m := range draftLocation.FindAllStringSubmatch(diagnostic, -1) {
		line, err := strconv.Atoi(m[1])
		if err != nil {
			return nil
		}
		lines[line] = true
	}
	if len(lines) == 0 {
		return nil
	}
	return p.selectDraft(source, diagnostic, lines, nil)
}

// A design revision can be local only if the matrix is unchanged in
// structure. Recompile and independently audit the entire result as usual.
func (p *Blueprint) revisedDraft(source string, previous []TestSpec) *draftRepair {
	if p.SuiteHash != "" || len(previous) != len(p.Cases) {
		return nil
	}
	changed := map[string]bool{}
	for i, c := range p.Cases {
		old := previous[i]
		if c.Name != old.Name || c.Kind != old.Kind || !slices.Equal(c.Covers, old.Covers) {
			return nil
		}
		if c.Expect != old.Expect {
			changed[c.Name] = true
		}
	}
	if len(changed) == 0 || len(changed)*2 > len(p.Cases) {
		return nil
	}
	return p.selectDraft(source, "", nil, changed)
}

func (p *Blueprint) selectDraft(source, diagnostic string, lines map[int]bool, changed map[string]bool) *draftRepair {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "spec_test.go", source, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	patch := &draftRepair{original: source, Compiler: diagnostic, Revised: changed != nil, Modules: p.Modules}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		start, end := fs.PositionFor(fn.Pos(), false), fs.PositionFor(fn.End(), false)
		if patch.Imports == "" {
			patch.Imports = source[:start.Offset]
		}
		hit := changed[fn.Name.Name]
		delete(changed, fn.Name.Name)
		for line := range lines {
			if line >= start.Line && line <= end.Line {
				delete(lines, line)
				hit = true
			}
		}
		if !hit {
			continue
		}
		patch.Functions = append(patch.Functions, draftFunction{start.Offset, end.Offset, fn.Name.Name, source[start.Offset:end.Offset]})
		for _, c := range p.Cases {
			if c.Name == fn.Name.Name {
				patch.Cases = append(patch.Cases, c)
			}
		}
	}
	if len(changed) != 0 || len(lines) != 0 || len(patch.Functions) != len(patch.Cases) || len(patch.Cases)*2 > len(p.Cases) {
		return nil
	}
	return patch
}

func (p *draftRepair) splice(raw string) (string, error) {
	src := "package acceptance\n" + raw
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "patch.go", src, parser.SkipObjectResolution)
	if err != nil || len(f.Decls) != len(p.Functions) {
		return "", fmt.Errorf("局部修正必须只返回指定的测试函数")
	}
	var b strings.Builder
	from := 0
	for i, part := range p.Functions {
		fn, ok := f.Decls[i].(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil || fn.Name.Name != part.Name {
			return "", fmt.Errorf("局部修正必须保留函数 %s", part.Name)
		}
		b.WriteString(p.original[from:part.start])
		b.WriteString(src[fs.PositionFor(fn.Pos(), false).Offset:fs.PositionFor(fn.End(), false).Offset])
		from = part.end
	}
	b.WriteString(p.original[from:])
	return b.String(), nil
}
