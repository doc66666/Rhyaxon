package rhyax

import (
	"context"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var pythonGroup = regexp.MustCompile(`(?m)^([ \t]*from[ \t]+[\w.]+[ \t]+import[ \t]*)\(([^)]*)\)`)
var embedArg = regexp.MustCompile("`[^`]*`|\"(?:\\\\.|[^\"\\\\])*\"|[^ \\t]+")
var pyImport = regexp.MustCompile(`(?m)^[ \t]*(?:from[ \t]+([\w.]+)[ \t]+import[ \t]+|import[ \t]+)([\w., \t]+)`)
var goModule = regexp.MustCompile(`(?m)^\s*module\s+([^\s]+)`)

// Materialize static imports reachable from the requested entrypoints.
// The full Go suite covers all packages. Data files remain explicit reads.
func (p *ProjectTurn) stageNative(ctx context.Context, all ProjectFiles, args []string) error {
	seen := map[string]bool{}
	var visit func(string) error
	var module string
	visit = func(name string) error {
		body, ok := all[name]
		if seen[name] || !ok {
			return nil
		}
		seen[name] = true
		if _, ok := p.upstream[name]; ok {
			var err error
			body, err = p.fetch(ctx, name)
			if err != nil {
				return err
			}
			all[name] = body
		}
		if name == "go.mod" {
			if m := goModule.FindStringSubmatch(body); m != nil {
				module = m[1]
			}
			return nil
		}
		if path.Ext(name) == ".go" && strings.Contains(body, "//go:embed") {
			source, _ := parser.ParseFile(token.NewFileSet(), name, body, parser.ParseComments|parser.SkipObjectResolution)
			if source != nil {
				for _, group := range source.Comments {
					for _, comment := range group.List {
						patterns, ok := strings.CutPrefix(comment.Text, "//go:embed")
						if !ok || len(patterns) == 0 || (patterns[0] != ' ' && patterns[0] != '\t') {
							continue
						}
						for _, arg := range embedArg.FindAllString(patterns, -1) {
							if arg[0] == '"' || arg[0] == '`' {
								decoded, err := strconv.Unquote(arg)
								if err != nil {
									continue
								}
								arg = decoded
							}
							arg = strings.TrimPrefix(arg, "all:")
							if !fs.ValidPath(arg) || arg == "." {
								continue
							}
							pattern := path.Join(path.Dir(name), arg)
							for dep := range p.upstream {
								for key := dep; key != "." && key != "/"; key = path.Dir(key) {
									if match, _ := path.Match(pattern, key); match {
										if err := visit(dep); err != nil {
											return err
										}
										break
									}
								}
							}
						}
					}
				}
			}
		}
		if path.Ext(name) == ".go" && module != "" {
			file, _ := parser.ParseFile(token.NewFileSet(), name, body, parser.ImportsOnly|parser.SkipObjectResolution)
			if file == nil {
				return nil
			}
			for _, spec := range file.Imports {
				imp, err := strconv.Unquote(spec.Path.Value)
				if err != nil || imp != module && !strings.HasPrefix(imp, module+"/") {
					continue
				}
				dir := path.Clean(strings.TrimPrefix(strings.TrimPrefix(imp, module), "/"))
				for file := range all {
					if path.Dir(file) == dir && path.Ext(file) == ".go" && !strings.HasSuffix(file, "_test.go") {
						if err := visit(file); err != nil {
							return err
						}
					}
				}
			}
		}
		if path.Ext(name) != ".py" {
			return nil
		}
		load := func(pkg string) error {
			if pkg == "" {
				return nil
			}
			base := ""
			if strings.HasPrefix(pkg, ".") {
				base = path.Dir(name)
				pkg = pkg[1:]
				for strings.HasPrefix(pkg, ".") {
					base = path.Dir(base)
					pkg = pkg[1:]
				}
			}
			for _, part := range strings.Split(pkg, ".") {
				base = path.Join(base, part)
				if err := visit(path.Join(base, "__init__.py")); err != nil {
					return err
				}
			}
			return visit(base + ".py")
		}
		body = pythonGroup.ReplaceAllStringFunc(body, func(group string) string {
			match := pythonGroup.FindStringSubmatch(group)
			lines := strings.Split(match[2], "\n")
			for i, line := range lines {
				lines[i], _, _ = strings.Cut(line, "#")
			}
			return match[1] + " " + strings.Join(lines, " ")
		})
		for _, m := range pyImport.FindAllStringSubmatch(body, -1) {
			if err := load(m[1]); err != nil {
				return err
			}
			for _, part := range strings.Split(m[2], ",") {
				fields := strings.Fields(part)
				if len(fields) == 0 {
					continue
				}
				pkg := fields[0]
				if m[1] != "" {
					pkg = strings.TrimSuffix(m[1], ".") + "." + pkg
				}
				if err := load(pkg); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if args[0] == "go" {
		if err := visit("go.mod"); err != nil {
			return err
		}
	}
	for _, name := range all.Names() {
		target := args[1]
		if args[0] == "go" && len(args) > 2 {
			target = args[2]
		}
		entry := name == strings.TrimPrefix(target, "./")
		if args[0] == "go" {
			if path.Ext(name) == ".go" && (args[1] == "test" && (args[len(args)-1] == "./..." || path.Dir(name) == ".") || args[1] == "run" && target == "." && path.Dir(name) == "." && !strings.HasSuffix(name, "_test.go")) {
				entry = true
			}
		} else if args[1] == "-m" && strings.HasPrefix(path.Base(name), "test") && path.Ext(name) == ".py" {
			entry = true
		}
		if entry {
			for dir := path.Dir(name); dir != "." && dir != "/"; dir = path.Dir(dir) {
				if err := visit(path.Join(dir, "__init__.py")); err != nil {
					return err
				}
			}
			if err := visit(name); err != nil {
				return err
			}
		}
	}
	for name := range p.upstream {
		if !p.loaded[name] {
			delete(all, name)
		}
	}
	return nil
}
