package rhyax

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

// One immutable index per turn. Reads, tests and examples share the same
// verified bytes. A retry of a failed fetch never observes a partial file.
func (p *ProjectTurn) fetch(ctx context.Context, name string) (string, error) {
	if p.loaded[name] {
		return p.upstream[name], nil
	}
	text, err := p.Fetch(ctx, name)
	if err != nil {
		return "", err
	}
	if err := (ProjectFiles{name: text}).Validate(); err != nil {
		return "", err
	}
	if p.loaded == nil {
		p.loaded = map[string]bool{}
	}
	p.loaded[name] = true
	p.upstream[name] = text
	clear(p.checks)
	return text, nil
}

var localImport = regexp.MustCompile(`(?:\b(?:require(?:\.resolve)?|import)\s*\(\s*|\b(?:from|import)\s*)["'](\.\.?/[^"'\r\n]+)["']`)
var testEntry = regexp.MustCompile(`(?:^|/)(?:test/.*|test|test-[^/]+|[^/]+[.\-_]test)\.(?:cjs|mjs|js)$`)

// UnresolvedExamples gives the reviewer filenames only. A snippet may
// describe a hypothetical file, so these are hints, not integration failures.
func UnresolvedExamples(files ProjectFiles) map[string][]string {
	missing := map[string][]string{}
	count := 0
	for _, name := range files.Names() {
		if !strings.EqualFold(path.Ext(name), ".md") {
			continue
		}
		seen := map[string]bool{}
		for _, m := range localImport.FindAllStringSubmatch(files[name], -1) {
			ref := m[1]
			switch path.Ext(ref) {
			case ".js", ".cjs", ".mjs", ".json":
			default:
				continue
			}
			if len(ref) > 160 || seen[ref] {
				continue
			}
			seen[ref] = true
			_, relative := files[path.Join(path.Dir(name), ref)]
			_, root := files[path.Clean(ref)]
			if relative || root {
				continue
			}
			missing[name] = append(missing[name], ref)
			count++
			if count == 8 {
				return missing
			}
		}
	}
	return missing
}

// Stage static local imports from the selected entry points. The sandbox
// has no ambient network access. Dynamic resources can be opened explicitly.
func (p *ProjectTurn) stage(ctx context.Context, all ProjectFiles, args []string) error {
	if len(args) > 1 && (args[0] == "python" || args[0] == "python3" || args[0] == "go") {
		return p.stageNative(ctx, all, args)
	}
	if len(args) < 2 || args[0] != "node" {
		return nil
	}
	visited := map[string]bool{}
	var visit func(string) error
	visit = func(name string) error {
		if visited[name] {
			return nil
		}
		visited[name] = true
		text, ok := all[name]
		if !ok {
			return nil
		}
		if _, remote := p.upstream[name]; remote {
			var err error
			text, err = p.fetch(ctx, name)
			if err != nil {
				return err
			}
			all[name] = text
		}
		if args[1] == "--check" {
			return nil
		}
		for dir := path.Dir(name); ; dir = path.Dir(dir) {
			if err := visit(path.Join(dir, "package.json")); err != nil {
				return err
			}
			if dir == "." || dir == "/" {
				break
			}
		}
		if path.Ext(name) == ".json" {
			return nil
		}
		for _, match := range localImport.FindAllStringSubmatch(text, -1) {
			base := path.Join(path.Dir(name), match[1])
			// Node resolves a local directory through its package main
			// before index.js. Fetch only the referenced package and entry.
			resolve := func(base string) string {
				for _, suffix := range []string{"", ".js", ".json"} {
					if _, ok := all[base+suffix]; ok {
						return base + suffix
					}
				}
				return ""
			}
			dep := resolve(base)
			if dep == "" {
				manifest := path.Join(base, "package.json")
				if err := visit(manifest); err != nil {
					return err
				}
				var pkg struct {
					Main string `json:"main"`
				}
				if body, ok := all[manifest]; ok && json.Unmarshal([]byte(body), &pkg) == nil && pkg.Main != "" {
					main := path.Join(base, pkg.Main)
					dep = resolve(main)
					if dep == "" {
						dep = resolve(path.Join(main, "index"))
					}
				}
				if dep == "" {
					dep = resolve(path.Join(base, "index"))
				}
			}
			if dep != "" {
				if err := visit(dep); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if len(args) == 2 && args[1] == "--test" {
		for _, name := range all.Names() {
			if testEntry.MatchString(name) {
				if err := visit(name); err != nil {
					return err
				}
			}
		}
	} else {
		entry := args[1]
		if (entry == "--check" || entry == "--test") && len(args) > 2 {
			entry = args[2]
		}
		if err := visit(strings.TrimPrefix(entry, "./")); err != nil {
			return err
		}
	}
	for name := range p.upstream {
		if !p.loaded[name] {
			delete(all, name)
		}
	}
	return nil
}
