package pool

import (
	"errors"
	"fmt"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/redact"
)

// The ordinary prompt gets a bounded preview. A compression checkpoint
// retains the payload once, with only a typed pointer in later snapshots.
func (t *Turn) RecordTool(label, body string) error {
	_, err := t.RecordToolID(label, body)
	return err
}

// RecordToolID binds a provider-independent evidence block to one observation.
// The opaque handle is the only link needed when retaining a live tool pair.
func (t *Turn) RecordToolID(label, body string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return "", errors.New("调用已结束")
	}
	label, body = redact.Text(label), redact.Text(body)
	preview := clip(body, 700)
	if preview != body {
		preview += "（仅预览，完整工具结果可用 read_evidence 回读）"
	}
	t.append(label + " · " + preview)
	b := &t.blocks[len(t.blocks)-1]
	b.Body = body
	return b.ID, t.limit()
}

func mergeRefs(a, b []Reference) []Reference {
	if len(b) == 0 {
		return a
	}
	seen := map[string]bool{}
	var merged []Reference
	for _, refs := range [][]Reference{a, b} {
		for _, r := range refs {
			if !seen[r.ID] {
				merged = append(merged, r)
				seen[r.ID] = true
			}
		}
	}
	return merged
}

func (t *Turn) mergedOrigins() []Reference {
	var origins []Reference
	for _, b := range t.blocks {
		origins = mergeRefs(origins, b.Origins)
	}
	if len(t.origins) > 1 {
		origins = mergeRefs(origins, t.origins)
	}
	// Keep the four most recent four-way merges in the prompt at most.
	return origins[max(0, len(origins)-16):]
}

func (t *Turn) references() []Reference {
	var refs []Reference
	seen := map[string]bool{}
	for _, b := range t.blocks {
		for _, r := range b.Refs {
			if !seen[r.ID] {
				refs = append(refs, r)
				seen[r.ID] = true
			}
		}
		if b.Body != "" && !seen[b.ID] {
			seen[b.ID] = true
			refs = append(refs, Reference{b.ID, t.version.ID, clip(b.Text, 110)})
		}
	}
	return refs
}

func (t *Turn) Evidence(id string, start int) (string, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	refs := t.references()
	if start < 0 {
		return "", errors.New("start 必须非负")
	}
	if id == "" {
		var index strings.Builder
		// Newest first, with entry offsets rather than byte offsets.
		if start > len(refs) {
			return "", errors.New("索引越界")
		}
		end := min(start+20, len(refs))
		for i := start; i < end; i++ {
			r := refs[len(refs)-1-i]
			fmt.Fprintf(&index, "%s %s\n", r.ID, r.Caption)
		}
		return fmt.Sprintf("证据共 %d 条，已列至 %d\n%s", len(refs), end, index.String()), nil
	}
	page := func(body string) (string, error) {
		chars := []rune(body)
		if start > len(chars) {
			return "", errors.New("证据偏移越界")
		}
		end := min(start+5000, len(chars))
		return fmt.Sprintf("id=%s start=%d end=%d total=%d\n%s", id, start, end, len(chars), string(chars[start:end])), nil
	}
	for _, b := range t.blocks {
		if b.ID == id && b.Body != "" {
			return page(b.Body)
		}
	}
	// Never accept a caller-supplied Git object ID or arbitrary file path.
	for _, r := range refs {
		if r.ID != id {
			continue
		}
		bs, err := t.store.read(t.version.Scope, r.Commit)
		if err != nil {
			return "", err
		}
		for _, b := range bs {
			if b.ID == id && b.Body != "" {
				return page(b.Body)
			}
		}
	}
	return "", errors.New("当前上下文未包含这条证据")
}
