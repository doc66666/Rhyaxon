//go:build mesh && client

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/bridge"
)

func (t *terminal) coordinator(arg string, raw bool) error {
	var view struct {
		Node string
		Desk deskIndex
	}
	if err := t.call("/api/flows", nil, &view); err != nil {
		return err
	}
	d := view.Desk
	if arg == "" {
		leader := d.Choice.Node
		if leader == "" {
			leader = view.Node
		}
		if raw {
			return json.NewEncoder(t.out).Encode(map[string]any{"node": leader, "version": d.Choice.Version, "peers": d.Peers})
		}
		t.print("  当前司南   %s   v%d\n", terminalText(leader), d.Choice.Version)
		for _, p := range d.Peers {
			status := "暂不可达"
			if !p.Allowed {
				status = "未授权"
			} else if p.Online && !p.Executable {
				status = "在线 · 暂无执行资格"
			} else if p.Executable {
				status = "可担任司南"
			}
			t.print("  %s   %s   %s\n", terminalText(p.Name), terminalText(p.Node), status)
		}
		return nil
	}
	id := view.Node
	if arg != "local" && arg != "本机" && arg != view.Node {
		var view memberView
		for _, p := range d.Peers {
			view.Members = append(view.Members, linuxMember{Node: p.Node, Name: p.Name})
		}
		p, err := view.findMember(arg)
		if err != nil {
			return err
		}
		id = p.Node
		for _, candidate := range d.Peers {
			if candidate.Node == id && (!candidate.Allowed || !candidate.Executable) {
				return errors.New("所选设备暂无执行资格，请检查授权和最新设备档案")
			}
		}
	}
	if err := t.call("/api/station", map[string]any{"op": "desk.choose", "peer": id, "afterSeq": d.Choice.Version}, nil); err != nil {
		return err
	}
	t.print("  已选择司南   %s\n", terminalText(id))
	return nil
}

// Control is routed by the background engine, including remote coordinators.
// An attempt ID is valid only for a live guide, never for a redo.
func (t *terminal) editStep(p planProgress, step, op, text string) error {
	state := p.State[step]
	if state == "" || strings.TrimSpace(text) == "" {
		return errors.New("请用 flow 核对步骤编号，并附上补充要求")
	}
	if p.Detail != "" || p.Phase == "receiving" {
		return errors.New("完整记录正在同步，请稍后查看 flow")
	}
	// Old coordinators have only the attempt-scoped guide endpoint.
	if p.Revision == 0 && op == "guide" && p.Targets[step] != "" {
		for _, s := range p.Steps {
			if s.ID == step {
				return t.call("/api/station", map[string]any{"op": "guidePlan", "id": p.ID, "task": step, "peer": s.Node, "payload": map[string]string{"attempt": p.Targets[step], "text": text}}, nil)
			}
		}
	}
	if state == "uncertain" || state == "recovering" || p.Phase == "blocked" && !p.canAmendBlock() {
		return errors.New("当前步骤不能重做，请先核对原任务回执")
	}
	if !p.Editable || p.Revision == 0 {
		return errors.New("计划当前不可修改，请刷新 flow 查看状态")
	}
	edit := bridge.PlanEdit{ID: rand.Text(), Step: step, Revision: p.Revision, Text: text, Kind: op}
	switch {
	case op == "guide" && p.Phase == "running" && state == "running" && p.Targets[step] != "":
		edit.Attempt = p.Targets[step]
	case p.Swarm:
		return errors.New("蜂群仅能补充正在执行的步骤")
	case p.Phase == "blocked" && state == "failed" && (op == "guide" || op == "redo"):
		edit.Kind = "redo"
	case p.Phase == "running" && state == "queued" && (op == "guide" || op == "redo"):
		edit.Kind = "redo"
	case op == "redo" && state == "completed" && (p.Phase == "running" || p.Phase == "completed"):
	case op == "extend" && (p.Phase == "completed" && state == "completed" || p.Phase == "running" && !p.Project && (state == "running" || state == "completed")):
		edit.Kind = "continue"
	default:
		return errors.New("请用 flow 核对步骤状态，已完成的步骤可用 redo 显式重做")
	}
	if err := t.call("/api/station", map[string]any{"op": "editPlan", "id": p.ID, "payload": edit}, nil); err != nil {
		return err
	}
	t.print("  已提交   %s/%s  ·  基于 v%d\n", terminalText(p.ID), terminalText(step), p.Revision)
	return nil
}

func planPhase(p planProgress, node string) string {
	switch {
	case p.Detail != "":
		return "正在同步完整记录"
	case p.Phase == "receiving" || pendingFiles(p, node):
		return "正在同步交付文件"
	case p.Paused:
		return "paused · 已暂停"
	case p.Phase == "blocked" && p.Editable && p.canAmendBlock():
		return "blocked · 可补充并继续"
	case p.Phase == "blocked" && p.Resumable:
		return "blocked · 待核对后继续"
	}
	return p.Phase
}
func (t *terminal) printPlan(view desktopPlan, node string, full bool) {
	p := view.planProgress
	t.heading(fmt.Sprintf("%s  %s  v%d   %s", p.ID, planPhase(p, node), p.Revision, p.Goal))
	if full {
		t.print("  任期 %d · 第 %d 轮", p.Term, p.Round)
		if p.Home != "" {
			t.print(" · 归属 %s", terminalText(p.Home))
		}
		if p.Former != "" {
			t.print(" · 前任 %s", terminalText(p.Former))
		}
		t.print("\n")
	}
	if p.Coordinator != "" {
		t.print("  司南  %s   发起端  %s\n", terminalText(p.Coordinator), terminalText(p.Creator))
	}
	if p.Detail != "" {
		return
	}
	for _, s := range p.Steps {
		owner := p.Assignments[s.ID].Name
		if owner == "" {
			owner = s.Node
		}
		if s.Pinned {
			owner += " · 指定"
		}
		state := p.State[s.ID]
		switch state {
		case "queued":
			state += " · 排队中"
		case "recovering":
			state += " · 核对回执"
		case "uncertain":
			state += " · 待核实"
		case "failed":
			if p.Editable && p.canAmendBlock() {
				state += fmt.Sprintf(" · 补充并继续  guide %s/%s 要求", p.ID, s.ID)
			}
		}
		proof := p.Deliveries[s.ID]
		kind := s.Delivery
		if kind == "" {
			kind = proof.Kind
		}
		if kind != "" {
			kind = " · " + kind
		}
		t.print("  ├─ %s  %s  %s%s\n", terminalText(s.ID), terminalText(owner), terminalText(state), terminalText(kind))
		if !full {
			continue
		}
		if s.Check != "" {
			t.print("     要求  %s\n", terminalText(s.Check))
		}
		if r := p.Partial[s.ID]; r != "" {
			t.print("     结果  %s\n", terminalText(r))
		}
		if proof.Digest != "" {
			t.print("     文件包 SHA-256  %s\n", terminalText(proof.Digest))
			if p.missingSource(s.ID) {
				t.print("     交付源文件已移除，保留历史回执\n")
			}
			if view.LocalMissing[s.ID] {
				t.print("     本机副本已移除或不完整\n")
			} else if proof.Folder != "" {
				t.print("     本机目录  %s\n", terminalText(proof.Folder))
			} else if !p.missingSource(s.ID) && (p.Phase == "receiving" || pendingFiles(p, node)) && p.Applied[s.ID] == p.Required[s.ID] {
				t.print("     正在同步至本机\n")
			}
		}
		for _, name := range proof.Files {
			t.print("       %s\n", terminalText(name))
		}
		for _, line := range proof.Checks {
			t.print("     执行记录  %s\n", terminalText(line))
		}
	}
	if full {
		for _, e := range p.Events {
			t.print("  · %s\n", terminalText(e))
		}
		for _, line := range p.Checks {
			t.print("  集成检查  %s\n", terminalText(line))
		}
	}
	if p.Answer != "" && p.Phase != "receiving" && !pendingFiles(p, node) {
		for _, line := range strings.Split(p.Answer, "\n") {
			t.print("  %s\n", terminalText(line))
		}
	}
}
