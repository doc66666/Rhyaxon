package rhyax

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image"
	"strings"
	"time"
)

// The meter belongs to one append-only transcript, never to session totals.
// The last receipt already includes the entire prefix, tools and cached input.
// Changing schema/model or rebuilding the transcript invalidates the anchor.
type inputMeter struct {
	model            string
	schema           [32]byte
	prefix, measured int
	scale            float64
	under            [8]int
	pos              int
}

type inputEstimate struct {
	tokens, delta, margin int
	anchored              bool
}

func estimatedText(s string) int {
	// Best effort only. Distinguish punctuation/code, Latin text and CJK.
	// An estimate is never reported as measured usage.
	units := 0
	for _, r := range s {
		units += textUnits(r)
	}
	return (units + 3) / 4
}
func textUnits(r rune) int {
	switch {
	case r > 0xffff:
		return 12
	case r >= 128:
		return 4
	case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == ' ':
		return 1
	default:
		return 2
	}
}

func imageEstimate(src string) int {
	_, data, ok := strings.Cut(src, ";base64,")
	if ok {
		cfg, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
		if err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 65536 && cfg.Height <= 65536 {
			return 85 + 170*min(16, ((cfg.Width+511)/512)*((cfg.Height+511)/512))
		}
	}
	return 1024
}

func messageEstimate(msgs []wireMessage) int {
	n := 0
	for _, m := range msgs {
		n += estimatedText(string(m.additionalTools))
		n += m.reasoningTokens + 6 + estimatedText(m.Content) + estimatedText(m.Reasoning) + estimatedText(m.ToolID)
		for _, call := range m.Calls {
			n += 10 + estimatedText(call.ID) + estimatedText(call.Function.Name) + estimatedText(call.Function.Arguments)
		}
		for _, pic := range m.Images {
			n += imageEstimate(pic)
		}
	}
	return n
}

func (p *inputMeter) predict(name string, messages []wireMessage, tools any) inputEstimate {
	var schema []byte
	if tools != nil {
		schema, _ = json.Marshal(tools)
	}
	key := sha256.Sum256(schema)
	if p.model != name || p.schema != key || p.prefix > len(messages) {
		*p = inputMeter{model: name, schema: key, scale: 1}
	}
	r := inputEstimate{anchored: p.measured > 0}
	r.delta = messageEstimate(messages[p.prefix:])
	if !r.anchored {
		r.delta += estimatedText(string(schema)) + 3
	}
	r.tokens = p.measured + int(float64(r.delta)*p.scale+0.5)
	// Safety margin only asks for a recount. It cannot trigger a summary.
	r.margin = 32 + r.delta/8
	for _, d := range p.under {
		r.margin = max(r.margin, d)
	}
	return r
}

func (p *inputMeter) observe(n, actual int, r inputEstimate) {
	if actual <= 0 {
		return
	}
	if r.anchored && actual >= p.measured && r.delta > 0 {
		p.under[p.pos] = max(0, actual-r.tokens)
		p.pos = (p.pos + 1) % len(p.under)
		ratio := float64(actual-p.measured) / float64(r.delta)
		// A provider may omit old thinking or change chat templating. Don't
		// extrapolate a single rebase or irregular report to an entire task.
		if ratio >= 0.4 && ratio <= 2.5 {
			p.scale = 0.75*p.scale + 0.25*ratio
		}
	}
	p.prefix, p.measured = n, actual
}

// Only perform a remote count on the configured provider's native endpoint
// at risk of overflow. No extra generation or third-party tokenizer service.
func (m *ChatModel) checkInput(ctx context.Context, w contextWindow, msgs []wireMessage, tools any, r inputEstimate) (int, bool) {
	if w.InputBudget <= 0 || r.tokens+r.margin <= w.InputBudget {
		return r.tokens, false
	}
	if m.nativeAPI() != "" {
		child, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if count := m.countInput(child, w.Model, msgs, tools); count > 0 {
			return count, count > w.InputBudget
		}
	}
	return r.tokens, r.tokens > w.InputBudget
}

// Exchange only the oldest recoverable observations for exact evidence
// handles. Never orphan the base of an existing read reference or diff.
func offloadEvidence(msgs []wireMessage, need int, usage *Usage) ([]wireMessage, bool) {
	if need <= 0 {
		return msgs, false
	}
	var out []wireMessage
	saved := 0
	dependent := map[string]bool{}
	for _, msg := range msgs {
		if o := msg.observation; o.original != "" {
			dependent[o.path] = true
		}
	}
	// Locate the most recent complete tool batch, even when a steer follows it.
	lastBatch := len(msgs)
	for i := len(msgs) - 1; i >= 0; i-- {
		if len(msgs[i].Calls) > 0 {
			lastBatch = i
			break
		}
	}
	if lastBatch == len(msgs) {
		return msgs, false
	}
	for i, msg := range msgs[:lastBatch] {
		o := msg.observation
		if msg.Role != "tool" || o.id == "" || dependent[o.path] || len(msg.Content) < 1024 || o.original != "" {
			continue
		}
		ref := "历史工具结果已保留，用 read_evidence 回读，id=" + o.id + "。\n" + clip(msg.Content, 180)
		if len(ref) >= len(msg.Content) {
			continue
		}
		if out == nil {
			out = append([]wireMessage(nil), msgs...)
		}
		saved += estimatedText(msg.Content) - estimatedText(ref)
		if usage != nil {
			usage.Reuse.TrimmedBytes += len(msg.Content) - len(ref)
		}
		out[i].Content = ref
		out[i].observation = toolObservation{id: o.id}
		if saved >= need {
			break
		}
	}
	if out == nil {
		return msgs, false
	}
	return out, true
}
