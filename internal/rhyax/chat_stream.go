package rhyax

import "errors"

// Each SSE delta carries a fragment of a tool call. The index is on the
// wire only. IDs must round-trip exactly when returning the tool's result.
type callDelta struct {
	Index *int `json:"index"`
	toolCall
}

type callStream struct {
	calls []toolCall
	size  int
}

var errBrokenCalls = errors.New("模型返回的工具调用不完整，本次未执行这些操作")

func (s *callStream) add(parts []callDelta) error {
	for position, part := range parts {
		i := position
		if part.Index != nil {
			i = *part.Index
		} else if len(s.calls) > 1 && len(parts) == 1 {
			// A fragment without an index is ambiguous after a parallel batch.
			return errBrokenCalls
		}
		if i < 0 || i >= 64 {
			return errBrokenCalls
		}
		for len(s.calls) <= i {
			s.calls = append(s.calls, toolCall{})
		}
		c := &s.calls[i]
		if part.ID != "" {
			if c.ID != "" && c.ID != part.ID {
				return errBrokenCalls
			}
			c.ID = part.ID
		}
		if part.Type != "" {
			if c.Type != "" && c.Type != part.Type {
				return errBrokenCalls
			}
			c.Type = part.Type
		}
		s.size += len(part.ID) + len(part.Type) + len(part.Function.Name) + len(part.Function.Arguments)
		if len(c.ID) > 512 || len(c.Type) > 32 || len(c.Function.Name)+len(part.Function.Name) > 128 || s.size > 128<<10 {
			return errBrokenCalls
		}
		c.Function.Name += part.Function.Name
		c.Function.Arguments += part.Function.Arguments
	}
	return nil
}

func (s *callStream) finish() (wireMessage, error) {
	for _, c := range s.calls {
		if c.Function.Name == "" {
			return wireMessage{}, errBrokenCalls
		}
	}
	return wireMessage{Role: "assistant", Calls: s.calls}, nil
}
