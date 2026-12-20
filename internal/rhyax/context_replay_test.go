package rhyax

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Receipt-only replay of the nine historical v2 runs. The traces omit message
// bodies, so this tests decisions at the old checkpoints, NOT the unobserved
// trajectory, cache hits or invoice after removing an earlier summary.
func TestReplayContextReceipts(t *testing.T) {
	root := os.Getenv("RHYAX_CONTEXT_REPLAY")
	if root == "" {
		t.Skip("set RHYAX_CONTEXT_REPLAY to the offline effort trial directory")
	}
	files, err := filepath.Glob(filepath.Join(root, "*-v2", "requests.jsonl"))
	if err != nil || len(files) != 9 {
		t.Fatal("expected nine v2 receipts", err, len(files))
	}
	type row struct {
		Usage          providerUsage
		Finish, Effort string
		Tools          []string
	}
	model := ChatModel{deep: true, worker: "deepseek-flash"}
	w := model.windowFor(model.worker, 0, 16384)
	var during, end, summaryTokens, summaryMiss, over, maxProjected, peak int
	var prompts []int
	// Stress the missing increment using a full generation and a full-sized
	// CJK tool return per recorded call, not the contents of any user file.
	fullOutput := strings.Repeat("思", w.output)
	fullReply := strings.Repeat("测", 8500)
	for _, file := range files {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		s := bufio.NewScanner(f)
		var last row
		for s.Scan() {
			var r row
			if err := json.Unmarshal(s.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			if r.Finish == "stop" && r.Effort == "" {
				summaryTokens += r.Usage.Total
				summaryMiss += r.Usage.Miss
				if last.Finish == "tool_calls" {
					during++
					input := last.Usage.inputTokens()
					if input == 0 {
						t.Fatal("missing worker receipt")
					}
					prompts = append(prompts, input)
					peak = max(peak, input)
					var meter inputMeter
					msgs := []wireMessage{{Role: "user", Content: "placeholder"}}
					meter.observe(len(msgs), input, meter.predict(w.Model, msgs, nil))
					msgs = append(msgs, wireMessage{Role: "assistant", Content: fullOutput})
					for range last.Tools {
						msgs = append(msgs, wireMessage{Role: "tool", Content: fullReply})
					}
					n, due := model.checkInput(t.Context(), w, msgs, nil, meter.predict(w.Model, msgs, nil))
					maxProjected = max(maxProjected, n)
					if due {
						over++
					}
				} else if last.Finish == "stop" {
					end++
				} else {
					t.Fatal("unrecognized checkpoint")
				}
			}
			last = r
		}
		f.Close()
		if s.Err() != nil {
			t.Fatal(s.Err())
		}
	}
	slices.Sort(prompts)
	if during != 89 || end != 1 || over != 0 {
		t.Fatal(during, end, over)
	}
	t.Logf("runs=%d old_mid=%d old_end=%d median_prompt=%d peak_prompt=%d historical_summary_tokens=%d historical_summary_misses=%d max_stress_input=%d input_budget=%d new_mid_at_same_points=%d", len(files), during, end, prompts[len(prompts)/2], peak, summaryTokens, summaryMiss, maxProjected, w.InputBudget, over)
}
