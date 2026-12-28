package rhyax

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
)

// Only the current task's bindings can execute a tool, including after replay.
const loadMCP = "load_mcp_tools"

type mcpSelection struct {
	timeline bool
	root     int
	active   []string
	pending  []string
}

func mcpAlias(name string) string {
	return strings.Replace(strings.TrimPrefix(name, "mcp__"), "__", ".", 1)
}

// Match identifiers, ordinary words and adjacent Han characters without an
// embedding service. Do not turn upstream documents or receipts into queries.
func mcpTerms(text string) map[string]bool {
	out := map[string]bool{}
	var word []rune
	var last rune
	flush := func() {
		if len(word) > 1 {
			out[string(word)] = true
		}
		word = word[:0]
	}
	for _, r := range strings.ToLower(text) {
		if unicode.Is(unicode.Han, r) {
			flush()
			if last != 0 {
				out[string([]rune{last, r})] = true
			}
			last = r
		} else {
			last = 0
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				word = append(word, r)
			} else {
				flush()
			}
		}
	}
	flush()
	return out
}

func (in Input) mcpQuery() string {
	text := in.Goal
	if in.Role == "delegate" {
		var w struct {
			Instruction, Feedback string
			Changes               []string
			Requires              struct{ Tags []string }
		}
		if json.Unmarshal([]byte(text), &w) == nil && w.Instruction != "" {
			text = w.Instruction + " " + w.Feedback + " " + strings.Join(w.Changes, " ")
			for _, tag := range w.Requires.Tags {
				if strings.HasPrefix(tag, "mcp.") {
					text += " " + tag
				}
			}
		}
	}
	return strings.ToLower(clip(text, 8192) + " " + clip(in.Step, 2048) + " " + clip(in.Guidance, 4096))
}

const mcpSchemaBudget = 4096

func serviceOf(name string) string {
	service, _, _ := strings.Cut(mcpAlias(name), ".")
	return service
}

// Keep one schema budget. A service or function named by the caller is a
// direct match. Initially allow terms shared within a single service (e.g.
// list and read). On steer only a distinctive term should widen that set.
func (in Input) selectMCP(prior []string) *mcpSelection {
	size := 0
	for _, t := range in.external {
		size += len(t.Parameters)
	}
	if len(in.external) < 2 || len(in.external) <= 5 && size <= mcpSchemaBudget {
		return nil
	}
	s := new(mcpSelection)
	query := in.mcpQuery()
	wanted := mcpTerms(query)
	terms := make([]map[string]bool, len(in.external))
	owner := map[string]string{}
	for i, t := range in.external {
		terms[i] = mcpTerms(mcpAlias(t.Name) + " " + t.Description)
		key := t.Name
		if len(prior) == 0 {
			key = serviceOf(t.Name)
		}
		for word := range terms[i] {
			if existing, ok := owner[word]; !ok {
				owner[word] = key
			} else if existing != key {
				owner[word] = ""
			}
		}
	}
	for _, name := range prior {
		if slices.ContainsFunc(in.external, func(t ExternalTool) bool { return t.Name == name }) {
			s.active = append(s.active, name)
		}
	}
	prefix := len(s.active)
	room := mcpSchemaBudget
	for i, t := range in.external {
		alias := mcpAlias(t.Name)
		if slices.Contains(s.active, t.Name) {
			continue
		}
		match := wanted[serviceOf(t.Name)] || strings.Contains(query, alias) || strings.Contains(query, t.Name)
		for word := range terms[i] {
			if owner[word] != "" && wanted[word] {
				match = true
				break
			}
		}
		if match && len(t.Parameters) <= room {
			s.active = append(s.active, t.Name)
			room -= len(t.Parameters)
		}
	}
	slices.Sort(s.active[prefix:])
	return s
}

func (s *mcpSelection) spec(external []ExternalTool) any {
	// Freeze the abbreviated menu at the root, even after explicit loads.
	var menu []string
	for _, t := range external {
		if !slices.Contains(s.active[:s.root], t.Name) {
			menu = append(menu, mcpAlias(t.Name)+" "+clip(t.Description, 18))
		}
	}
	return map[string]any{"type": "function", "function": map[string]any{
		"name": loadMCP, "description": "按短名加载需要的工具，下一轮可调用。目录：\n" + strings.Join(menu, "\n"),
		"parameters": map[string]any{"type": "object", "properties": map[string]any{"names": map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "minItems": 1, "maxItems": 8}}, "required": []string{"names"}, "additionalProperties": false},
	}}
}

func (in Input) loadExternal(args json.RawMessage) (string, error) {
	var q struct{ Names []string }
	if in.selection == nil || len(args) > 4096 || json.Unmarshal(args, &q) != nil || len(q.Names) == 0 || len(q.Names) > 8 {
		return "", errors.New("请提供目录中的工具短名列表")
	}
	var add []string
	for _, key := range q.Names {
		i := slices.IndexFunc(in.external, func(t ExternalTool) bool { return t.Name == key || mcpAlias(t.Name) == key })
		if i < 0 {
			return "", errors.New("工具不在本轮授权目录中，请核对短名")
		}
		t := in.external[i]
		if t.Available != nil && !t.Available() {
			return "", errors.New("工具暂不可用或授权已变更")
		}
		if !slices.Contains(add, t.Name) {
			add = append(add, t.Name)
		}
	}
	for _, name := range add {
		if !slices.Contains(in.selection.active, name) && !slices.Contains(in.selection.pending, name) {
			in.selection.pending = append(in.selection.pending, name)
		}
	}
	return "已加载：" + strings.Join(add, "、"), nil
}

func externalSpec(t ExternalTool) any {
	return map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Parameters, "strict": false}}
}

// Append only at a complete exchange boundary. A guessed tool call in the
// same response that requested its schema cannot trigger a side effect.
func (in Input) appendLoaded(payload map[string]any) {
	s := in.selection
	if s == nil || len(s.pending) == 0 {
		return
	}
	specs, ok := payload["tools"].([]any)
	if !ok {
		return
	}
	for _, name := range s.pending {
		for _, t := range in.external {
			if t.Name == name && (t.Available == nil || t.Available()) {
				if !s.timeline {
					specs = append(specs, externalSpec(t))
				}
				s.active = append(s.active, name)
				break
			}
		}
	}
	s.pending = nil
	payload["tools"] = specs
}
