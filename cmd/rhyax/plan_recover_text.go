package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// A malformed envelope is never a source of control actions. Repair only a
// complete, single-field final answer with an omitted closing delimiter.
func recoverFinalText(raw, key string) (string, bool) {
	raw = strings.TrimSpace(raw)
	var one map[string]string
	if json.Unmarshal([]byte(raw+"}"), &one) == nil && len(one) == 1 && strings.TrimSpace(one[key]) != "" {
		return "汇总格式异常，已恢复正文。\n\n" + workspace.Redact(one[key]), true
	}
	if raw == "" {
		return "", false
	}
	// Preserve a complete quoted value even if the rest was cut off. Keep
	// unstructured output visible, without interpreting it as another request.
	var value string
	if k, rest, ok := strings.Cut(raw, ":"); ok && strings.TrimSpace(strings.TrimPrefix(k, "{")) == `"`+key+`"` {
		if json.NewDecoder(strings.NewReader(rest)).Decode(&value) == nil && value != "" {
			raw = value
		}
	}
	return "输出格式异常，以下为未确认的原始内容。\n\n" + workspace.Redact(raw), false
}

func summaryFailure(err error, steps planProgress) error {
	var buf strings.Builder
	fmt.Fprintf(&buf, "分项已返回，汇总未通过校验。\n\n%s", workspace.Redact(err.Error()))
	for _, step := range steps.Steps {
		if body := strings.TrimSpace(steps.Partial[step.ID]); body != "" {
			fmt.Fprintf(&buf, "\n\n**%s**\n\n%s", step.ID, workspace.Redact(body))
		}
	}
	return fmt.Errorf("%s", buf.String())
}

func finalVerdict(text string) (planVerdict, error) {
	var d planVerdict
	if err := json.Unmarshal([]byte(text), &d); err == nil && (strings.TrimSpace(d.Answer) != "" || d.Redo != "" || d.Blocked != "" || len(d.Repairs) > 0) {
		return d, nil
	}
	body, complete := recoverFinalText(text, "answer")
	if complete {
		return planVerdict{Answer: body}, nil
	}
	if body == "" {
		body = "没有收到汇总正文。"
	}
	return planVerdict{}, fmt.Errorf("%s", body)
}
