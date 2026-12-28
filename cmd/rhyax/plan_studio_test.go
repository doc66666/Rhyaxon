//go:build mesh && plantrial

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Only these three business requests enter the project.
const studioGoal = `我们在给一档访谈播客做无障碍发行，请做一个本地可用的剪辑和字幕出版工具。音频不用真的转码。提供节目时长、带说话人和原始起止时间的逐词转写、剪掉的时间段、需要隐去的时间段，还有带原始时刻和标题的章节标记。素材可能乱序，时间均为整数毫秒，区间左闭右开，转写词之间不重叠且有唯一编号。

剪掉的时段先裁到节目内，重叠或相邻的一并处理。剩余片段无缝拼成成片。我要能双向查询原片与成片时刻，剪掉处没有映射，成片拼接点归右侧。原片词碰到剪掉的区间就整词舍弃，不能出现半个词。保留下来的词只要碰到隐去区间就整体替换为 [隐去]，保留原时长，标记不可搜索。需要可检查的剪辑清单和成片逐词稿。

根据成片稿生成 WebVTT 和带词编号的字幕条目。相邻词同一说话人、同一保留片段、间隔不超过 400 毫秒且合并后不超过 5 个词才连成一句，词之间空格连接。遇到剪辑点一定换行。落在剪掉区间内的章节顺延到下一个可播放时刻，没有下一个就舍弃。同一成片时刻只保留原始时刻最晚的章节，同一原始时刻以后输入的为准。

编辑按单词查询时忽略英文大小写，命中应当能跳到成片时刻、定位所属字幕和当时章节，并能返回原片时刻复查。章节开始前允许没有章节。出版结果还需要每章涉及的字幕编号列表，按词的起始时间归章，同一句跨章可出现在两边，同章不重复。任何公开结果及索引都不能泄露被隐去或剪掉的词。整段剪空也要能交付空结果。给出可导入的程序入口、示例、使用说明和你自行设计的自动化测试。`
const studioAmend = "字幕排版规则更新，同一句中相邻词允许的最大间隔改为 250 毫秒，等于 250 仍可合句。逐词稿的时间和章节位置保持不变，出版结果里的字幕引用都要和新排版一致。"
const studioExtend = "再加一套给审片人的离线复听工具。输入多个带编号的选词请求，每个请求给出章节标题和要查的词，允许不同章节重名。给出每个请求命中的全部字幕编号和原片回听区间。回听范围按整句字幕两头各加 300 毫秒，绝不能跨越剪辑点。保留没有命中的请求并列出原因。录音师还需要一份去重后的总回听单，按原片时间排列，重叠或相接的区间合并，保留各自关联的请求编号，并统计去重前后的总时长。不要改变原出版入口。附可运行的示例和自动化测试。"

func runStudio(t *testing.T, leader, viewer *station, v *voyage, watch bridge.Share, start time.Time) {
	t.Helper()
	id := v.snapshot().ID
	graph := func() planProgress {
		x, err := viewer.action(t.Context(), request{Op: "planGraph", Peer: leader.host.Node, Share: watch})
		mustPlan(t, err)
		return x.(planProgress)
	}
	send := func(g planProgress, step, kind, text string) error {
		change := bridge.PlanEdit{ID: rand.Text(), Step: step, Revision: g.Revision, Kind: kind, Text: text}
		body, _ := json.Marshal(change)
		_, err := viewer.action(t.Context(), request{Op: "editPlan", ID: id, Peer: leader.host.Node, Share: watch, Payload: body})
		fmt.Printf("edit_ms=%d kind=%s step=%s err=%v text=%s\n", time.Since(start).Milliseconds(), kind, step, err, text)
		return err
	}
	var target, last string
	var edited, continued bool
	mark := time.NewTicker(200 * time.Millisecond)
	defer mark.Stop()
	for {
		v.mu.Lock()
		done := v.done
		v.mu.Unlock()
		select {
		case <-done:
			p := v.snapshot()
			b, _ := json.Marshal(p)
			fmt.Printf("delivery_ms=%d snapshot=%s\n", time.Since(start).Milliseconds(), b)
			if p.Phase != "completed" || continued {
				return
			}
			g := graph()
			if !edited {
				if target == "" {
					t.Error("no caption step")
					return
				}
				if err := send(g, target, "redo", studioAmend); err != nil {
					t.Error(err)
					return
				}
				edited = true
				continue
			}
			var entry string
			best := -1
			for _, st := range g.Steps {
				score := len(ancestors(g.Steps, st.ID))
				if st.Node == "lab/iris" {
					score -= 10
				}
				if strings.Contains(st.ID, "集成") || strings.Contains(st.ID, "入口") {
					score += 3
				}
				if score > best {
					best, entry = score, st.ID
				}
			}
			if entry == "" {
				t.Error("missing entry")
				return
			}
			if err := send(g, entry, "continue", studioExtend); err != nil {
				t.Error(err)
				return
			}
			continued = true
		case <-mark.C:
			p := v.snapshot()
			state := fmt.Sprint(p.Phase, p.State)
			if last != state {
				fmt.Printf("progress %d %s\n", time.Since(start).Milliseconds(), state)
				last = state
			}
			if target == "" && len(p.Steps) > 0 {
				g := graph()
				raw, _ := json.Marshal(g.Steps)
				fmt.Printf("initial=%s\n", raw)
				target = captionStep(g.Steps)
			}
			if edited || target == "" || p.Phase != "running" || p.State[target] != "completed" || len(p.Targets) == 0 {
				continue
			}
			g := graph()
			if g.Phase != "running" || g.State[target] != "completed" {
				continue
			}
			if err := send(g, target, "redo", studioAmend); err == nil {
				edited = true
			} else if !errors.Is(err, c.ErrConflict) {
				t.Error(err)
				return
			}
		}
	}
}

func captionStep(steps []c.PlanStep) string {
	best, id := 0, ""
	for _, st := range steps {
		score := 0
		if st.Node == "lab/tide" {
			score += 3
		}
		if strings.Contains(st.ID, "字幕") {
			score += 5
		}
		if strings.Contains(strings.ToLower(st.ID+st.Check), "vtt") {
			score += 4
		}
		if strings.Contains(st.Check, "400") {
			score += 2
		}
		if st.Node == "lab/iris" {
			score = 0
		}
		if score > best {
			best, id = score, st.ID
		}
	}
	return id
}
