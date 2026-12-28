package rhyax

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const coldBrief = `紧急拆分，请从零自主开发一个多模块 Go 项目，为连锁生鲜门店做一套内存冷链调拨系统，批次库存、门店配送线路、跨仓分配、出库履约、批次追溯这五部分要能独立演进，并且在同一笔调拨上联动。每批货有全局唯一批号、仓库、商品、数量和失效时刻，每个仓库到门店的直达线路有运输时长和单次最多运送的件数，所有时刻和时长都用整数分钟。门店按调拨单号提交多种商品和各自件数，指定出发时刻及最迟到达时刻，商品不能重复，批次件数、需求件数、运力和运输时长必须为正，重复登记不得覆盖原记录。只用能按时送到且到达时还没失效的批次，恰好赶上交付截止时间可用，恰好失效不可用。每单按商品编号字典序分配，同一商品先用最早失效的批次，再优先运输时间短的，最后按批号字典序，可以拆批和跨仓，来自同一仓的全部商品共用该单的线路运力，不同订单的运力互不占用。试算只返回有序的分配明细，不占库存，正式提交要么一次性扣完所有涉及批次，要么完全不动，任一商品缺货或运力不足不能留下订单或追溯记录。提交后可按单查看状态和各商品实际来源、数量、预计到达时刻，同一单号同内容重试即使库存耗尽也要返回已有结果，商品行顺序不影响重试，同号不同内容拒绝。已提交的单可整单发出或撤销，发出后不能撤销，撤销只能恢复一次原批次库存，撤销的单号不能重新使用。按批号反查涉及的调拨单、门店、用量和当前状态，按单号排序，保留撤销记录，任何失败和重复请求都不能产生重复记录。`
const coldChange = `临时追加门店的鲜度承诺。调拨单号以大写 FRESH- 开头的订单，门店要求到货时剩余保鲜期至少 60 分钟，仓库说必须严格大于 60 分钟，有争议按门店承诺执行。先剔除不符合鲜度的批次再按原来的规则分配，试算和提交都要生效，普通单不受影响，撤销和追溯仍按实际用掉的批次处理。`

func coldCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func coldSave(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	coldCheck(t, err)
	coldCheck(t, save(path, data))
}
func coldHash(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	coldCheck(t, err)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func coldModel(t *testing.T) *ChatModel {
	t.Helper()
	m, err := NewChatModel("https://api.deepseek.com", "deepseek-flash", os.Getenv("DEEPSEEK_API_KEY"))
	coldCheck(t, err)
	return m
}

// Use only UI commands. The observer never advances a round, answers an
// approval, edits a test or sends a repair hint. Fork only after the barrier.
func TestLiveColdChain(t *testing.T) {
	if os.Getenv("RHYAX_COLD_LIVE") != "1" {
		t.Skip("explicitly opt in to billable cold chain trials")
	}
	root := os.Getenv("RHYAX_COLD_ROOT")
	if root == "" {
		t.Fatal("missing isolated run directory")
	}
	dir := filepath.Join(root, "natural")
	work := filepath.Join(dir, "work")
	coldCheck(t, os.Mkdir(dir, 0700))
	coldCheck(t, os.Mkdir(work, 0700))
	w, err := workspace.Open(work)
	coldCheck(t, err)
	defer w.Close()
	model := coldModel(t)
	e, err := NewAt(filepath.Join(dir, "state.json"), model, w, true)
	coldCheck(t, err)
	defer e.Close()
	begun := time.Now()
	_, err = e.Send(Command{Op: "chat", Text: coldBrief, Work: &WorkOptions{Strict: true, Parallel: true}})
	coldCheck(t, err)
	data, _, _ := e.Snapshot()
	var s State
	coldCheck(t, json.Unmarshal(data, &s))
	var card string
	for _, m := range s.Sessions[0].Messages {
		if m.Card != nil && m.Card.Kind == "timer" {
			card = m.ID
		}
	}
	if card == "" {
		t.Fatal("no project confirmation")
	}
	_, err = e.Send(Command{Op: "answer", Target: card, Text: "可以"})
	coldCheck(t, err)
	var prev, task, source, project string
	var frozen string
	var changedAt int64
	var trail []string
	var actors []string
	var seed bool
	var rounds []RoundReceipt
	var reason string
	var success bool
	timeout := time.After(40 * time.Minute)
	for {
		raw, _, next := e.Snapshot()
		s = State{}
		coldCheck(t, json.Unmarshal(raw, &s))
		x := s.Sessions[0]
		if len(s.Timers) == 0 {
			for _, m := range x.Messages {
				if m.ReplyTo == source && len(m.Rounds) > 0 {
					rounds = m.Rounds
					success = strings.Contains(m.Text, "持续任务已完成")
				}
			}
			break
		}
		tm := s.Timers[0]
		r := tm.Relay
		task, source = tm.ID, r.Source
		a := r.Acceptance
		project = a.Dir
		stage := fmt.Sprintf("%d %s %s", r.Round, r.Phase, a.Progress)
		if prev != stage {
			prev = stage
			line := fmt.Sprintf("%ds %s", int(time.Since(begun).Seconds()), stage)
			t.Log(line)
			trail = append(trail, line)
			coldSave(t, filepath.Join(dir, "progress.json"), trail)
		}
		if frozen == "" && a.Locked != nil {
			frozen = a.Locked[workspace.SuitePath]
			if frozen == "" || coldHash(t, filepath.Join(work, project, workspace.SuitePath)) != frozen {
				t.Fatal("no frozen baseline")
			}
		}
		for _, worker := range x.Axons {
			if worker.Status == "approval" {
				reason = "unexpected approval"
				break
			}
		}
		if reason != "" || r.Paused {
			if reason == "" {
				reason = r.Reason
			}
			rounds = r.History
			break
		}
		if r.Round == 1 && r.Phase == "working" && len(r.Members) > 0 && changedAt == 0 {
			var active []string
			wrote := false
			for _, worker := range x.Axons {
				if worker.Relay != task {
					continue
				}
				if worker.Status == "running" {
					active = append(active, worker.ID)
				}
				for _, file := range worker.Files {
					if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
						wrote = true
					}
				}
			}
			if wrote && len(active) > 0 {
				actors = active
				changedAt = time.Since(begun).Milliseconds()
				t.Log("append after first business file", changedAt, actors)
				_, err = e.Send(Command{Op: "steer", Request: task, Text: coldChange})
				coldCheck(t, err)
			}
		}
		if !seed && r.Round == 1 && len(r.History) == 1 && r.History[0].Check != nil && a.Draft == "" && len(a.Plan.Supplements) > 0 && changedAt > 0 {
			// A coherent post-assembly snapshot. Never read the active checkpoint
			// using a second file handle while the service is writing it.
			fork := filepath.Join(root, "first")
			coldCheck(t, os.Mkdir(fork, 0700))
			for _, p := range []string{"work", "state.json.pool.git"} {
				coldCheck(t, os.CopyFS(filepath.Join(fork, p), os.DirFS(filepath.Join(dir, p))))
			}
			coldCheck(t, save(filepath.Join(fork, "state.json"), raw))
			coldSave(t, filepath.Join(fork, "receipt.json"), r.History[0])
			seed = true
			t.Log("saved copy of first assembled release", a.Latest.Build, a.Latest.Test)
		}
		select {
		case <-next:
		case <-timeout:
			t.Fatal("trial timed out")
		}
	}
	report := map[string]any{"model": model.Name(), "effort": model.effort, "binary": coldHash(t, os.Args[0]), "brief": coldBrief, "update": coldChange, "changeMs": changedAt, "activeAtChange": actors, "stage": trail, "done": success, "reason": reason, "rounds": rounds, "dir": project, "frozen": frozen, "usage": s.Sessions[0].Usage, "elapsedMs": time.Since(begun).Milliseconds()}
	if len(rounds) > 0 {
		for _, h := range rounds {
			if h.Plan != nil {
				report["plan"] = h.Plan
			}
		}
	}
	coldSave(t, filepath.Join(dir, "autonomy.json"), report)
	if !success || !seed || changedAt == 0 || len(rounds) == 0 || !rounds[len(rounds)-1].Check.Passed() {
		t.Fatal("incomplete natural trial", reason)
	}
}
