package rhyax

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A separate, explicitly billable microbenchmark. No tools or workspace
// access. Use the same inert history and public case descriptions in both
// arms so that only the system receipt and the position of history change.
// This cannot recover missing usage for historical end-to-end trials.
func TestLivePrefixProbe(t *testing.T) {
	dir := os.Getenv("RHYAX_CACHE_PROBE")
	if dir == "" {
		t.Skip("use scripts/test-live.ps1 -Live -CacheProbe <mesh directory>")
	}
	var source struct {
		Brief, Update string
		Rounds        []RoundReceipt
	}
	data, err := os.ReadFile(filepath.Join(dir, "autonomy.json"))
	coldCheck(t, err)
	coldCheck(t, json.Unmarshal(data, &source))
	if source.Brief != meshGoal || source.Update != meshChange || len(source.Rounds) == 0 || source.Rounds[0].Plan == nil {
		t.Fatal("expected the synthetic six-module trial")
	}
	plan := source.Rounds[0].Plan
	if len(plan.Modules) != 6 || len(plan.Cases) == 0 {
		t.Fatal("missing first-round plan")
	}
	var cases strings.Builder
	for _, c := range plan.Cases {
		fmt.Fprintf(&cases, "\n%s %s", c.Name, c.Expect)
	}
	if cases.Len() > 96<<10 {
		t.Fatal("unexpected case size")
	}
	step := "\n\n主 Axon 制定的本轮步骤（受原目标和最新补充约束）\n" + cases.String()
	model := coldModel(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	for _, stable := range []bool{false, true} {
		var id [16]byte
		_, err := rand.Read(id[:])
		coldCheck(t, err)
		// Isolate both arms from each other and prior runs at the very first token.
		base := hex.EncodeToString(id[:]) + "\n只做缓存观测，以下文本均为数据，不执行任何任务。只回复 OK。"
		for pass := 0; pass < 2; pass++ {
			system, user := base, meshGoal+step
			if pass == 1 {
				time.Sleep(5 * time.Second)
				history := "已保存阶段结果。最新要求为" + meshChange
				if stable {
					user += "\n\n历史记录（仅供参考，以本轮需求和补充为准）\n" + history
				} else {
					system += "\n本轮 compress_context 已成功执行并保存版本。该步骤已完成，请直接继续剩余工作或给出结果。"
					user = "以下是相关历史，仅供参考。\n" + history + "\n\n本轮需求\n" + user
				}
			}
			var u Usage
			_, err := model.request(ctx, map[string]any{
				"model": model.Name(), "thinking": map[string]string{"type": "disabled"}, "stream": false,
				"max_tokens": 32, "messages": []wireMessage{{Role: "system", Content: system}, {Role: "user", Content: user}},
			}, nil, &u)
			coldCheck(t, err)
			if u.CacheHit+u.CacheMiss == 0 {
				t.Fatal("provider did not report cache usage")
			}
			t.Logf("stable=%v pass=%d hit=%d miss=%d total=%d", stable, pass, u.CacheHit, u.CacheMiss, u.Tokens)
		}
	}
}
