package rhyax

import (
	"slices"

	"github.com/doc66666/Rhyaxon/internal/redact"
)

// Filter the copy serialized for the provider. Do not mutate a pending
// local tool call, rewrite IDs, or interpret an image as ordinary text.
func redactWireMessage(m wireMessage) wireMessage {
	m.Content = redact.Text(m.Content)
	m.Reasoning = redact.Text(m.Reasoning)
	if len(m.Calls) > 0 {
		m.Calls = slices.Clone(m.Calls)
		for i := range m.Calls {
			f := &m.Calls[i].Function
			f.Arguments = redact.Text(f.Arguments)
		}
	}
	return m
}
