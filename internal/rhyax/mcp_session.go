package rhyax

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
)

// Session hints are a small, idle-expiring list of successful tool names.
// Never retain a callback, its arguments, results, or a grant here.
type mcpSession struct {
	mu      sync.Mutex
	scope   [32]byte
	touched time.Time
	names   []string
}

func (s *mcpSession) recent(scope [32]byte) []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope != scope || time.Since(s.touched) >= roundIdle {
		s.names = nil
		s.scope = scope
	}
	return slices.Clone(s.names)
}
func (s *mcpSession) used(scope [32]byte, name string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope != scope {
		return
	} // late reply after a change of permissions
	s.touched = time.Now()
	s.names = slices.DeleteFunc(s.names, func(old string) bool { return old == name })
	s.names = append([]string{name}, s.names[:min(3, len(s.names))]...)
}

// Scope identity includes the provider surface and the approved definition
// (including hidden, fixed arguments via a host-supplied opaque version).
func (in *Input) prepareMCP(model string, timeline bool) {
	if len(in.external) > 0 {
		in.external = slices.DeleteFunc(slices.Clone(in.external), func(t ExternalTool) bool { return t.Available != nil && !t.Available() })
		slices.SortFunc(in.external, func(a, b ExternalTool) int { return strings.Compare(a.Name, b.Name) })
	}
	if len(in.external) > 0 {
		h := sha256.New()
		enc := json.NewEncoder(h)
		_ = enc.Encode([]any{model, in.Role, timeline})
		for _, t := range in.external {
			_ = enc.Encode([]any{t.Name, t.Description, t.Version, string(t.Parameters)})
		}
		in.mcpScope = [32]byte(h.Sum(nil))
	}
	if c := in.continuation; c != nil {
		c.mu.Lock()
		if c.base.mcpScope != in.mcpScope {
			// A replayed additional_tools item cannot outlive its original scope.
			c.messages = nil
			c.base = transcriptBase{}
			c.previousPlan = ""
			c.rework = false
		}
		c.mu.Unlock()
	}
}

func (in *Input) beginMCP(base *transcriptBase, messages []wireMessage, timeline bool) {
	prior := base.mcpNames
	if len(base.mcpPending) > 0 {
		prior = append(slices.Clone(prior), base.mcpPending...)
		base.mcpPending = nil
	}
	continuing := base.mcpBound
	in.selection = in.selectMCP(prior)
	s := in.selection
	if s == nil {
		return
	}
	if !continuing {
		// Reuse successful names only on services selected for this turn.
		for _, name := range in.mcpSession.recent(in.mcpScope) {
			if !slices.Contains(s.active, name) && slices.ContainsFunc(s.active, func(n string) bool { return serviceOf(n) == serviceOf(name) }) {
				s.active = append(s.active, name)
			}
		}
		slices.Sort(s.active)
		base.mcpRoot = len(s.active)
		base.mcpBound = true
	}
	s.timeline = timeline
	s.root = base.mcpRoot
	in.recordTools(base, messages)
}

// A steer can interrupt the batch after the loader replied but before the
// other calls finished. Advertise acknowledged names on the next complete
// user turn. Never replay the interrupted calls or bind their old callbacks.
func (in Input) saveContinuation(messages []wireMessage, base transcriptBase) {
	if in.selection != nil {
		base.mcpPending = slices.Clone(in.selection.pending)
	}
	in.continuation.save(messages, base)
}

// Attach new definitions to the most recent completed exchange. Replaying
// an unchanged transcript preserves each item's original position on Sol.
func (in Input) recordTools(base *transcriptBase, messages []wireMessage) {
	s := in.selection
	if s == nil {
		return
	}
	start := max(s.root, len(base.mcpNames))
	if s.timeline && len(s.active) > start {
		var defs []any
		for _, name := range s.active[start:] {
			for _, t := range in.external {
				if t.Name == name {
					defs = append(defs, map[string]any{"type": "function", "name": name, "description": t.Description, "strict": false, "parameters": t.Parameters})
					break
				}
			}
		}
		last := &messages[len(messages)-1]
		last.additionalTools, _ = json.Marshal(map[string]any{"type": "additional_tools", "role": "developer", "tools": defs})
	}
	base.mcpNames = slices.Clone(s.active)
}

// At a genuine compaction boundary the old declaration positions disappear.
// Restore live definitions once, before retained exchanges.
func (in Input) compactMCP(base *transcriptBase, next *transcriptBase, messages, tail []wireMessage) {
	next.mcpScope, next.mcpBound, next.mcpRoot = base.mcpScope, base.mcpBound, base.mcpRoot
	for i := range tail {
		tail[i].additionalTools = nil
	}
	in.recordTools(next, messages)
}
