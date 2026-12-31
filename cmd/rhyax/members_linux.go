//go:build mesh && client

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Decode only the public view for display. The invitation and enrollment draft
// belong to onboarding. A pin is used only to bind a removal to its pairing.
type linuxMember struct {
	Node   string `json:"node"`
	Name   string `json:"name"`
	Pin    string `json:"pin,omitempty"`
	Online bool   `json:"online"`
	Leader bool   `json:"leader"`
}

type memberView struct {
	Address    string        `json:"address"`
	Network    string        `json:"network"`
	Mode       string        `json:"mode"`
	Device     string        `json:"device"`
	Node       string        `json:"node"`
	LastChange string        `json:"lastChange"`
	Configured bool          `json:"configured"`
	Done       bool          `json:"done"`
	Pending    bool          `json:"pending"`
	Leader     bool          `json:"leader"`
	Active     int           `json:"active"`
	Shares     int           `json:"shares"`
	Members    []linuxMember `json:"members"`
}

func (s memberView) findMember(id string) (linuxMember, error) {
	var matches []linuxMember
	for _, m := range s.Members {
		if id != "" && m.Node == id {
			return m, nil
		}
		if id != "" && (m.Name == id || len(id) >= 6 && strings.HasSuffix(m.Node, id)) {
			matches = append(matches, m)
		}
	}
	switch len(matches) {
	case 0:
		return linuxMember{}, errors.New("未找到已配对的自有设备，用 members 查看设备名和 ID")
	case 1:
		return matches[0], nil
	default:
		return linuxMember{}, errors.New("有多个匹配的设备，请使用 members 中的完整 ID")
	}
}

func (t *terminal) setupNotice(s enrollment) {
	if s.LastChange != "" {
		t.print("  %s\n", terminalText(s.LastChange))
	}
	if s.Pending {
		t.print("  正在加入 %s · 用 retry 重试或 leave 放弃\n", terminalText(s.Network))
	}
}

func (t *terminal) membership(op, arg string, raw bool) error {
	if op != "remove" && arg != "" || raw && op != "members" {
		return errors.New("用 members 查看设备。邀请码在提示后输入")
	}
	s, err := t.enroll(setupRequest{Op: "status"})
	if err != nil {
		return err
	}
	switch op {
	case "members":
		if raw {
			for i := range s.Members {
				s.Members[i].Pin = ""
			}
			if s.Members == nil {
				s.Members = []linuxMember{}
			}
			return json.NewEncoder(t.out).Encode(s.memberView)
		}
		t.heading("灯塔与子网   ·   " + s.Address)
		if !s.Done || s.Node == "" {
			t.setupNotice(s)
			t.print("  用 setup 完成入网\n")
			return nil
		}
		t.print("  %s  ·  %s（本机）  ·  %d 项进行中的计划  ·  %d 项共享\n", terminalText(s.Network), terminalText(s.Device), s.Active, s.Shares)
		if len(s.Members) == 0 {
			t.print("  暂无配对设备 · 用 invite 查看邀请\n")
		}
		for _, m := range s.Members {
			label := "离线"
			if m.Online {
				label = "在线"
			}
			if m.Leader {
				label += " · 默认司南"
			}
			t.print("  ├─ %s  ·  %s\n  │  %s\n", terminalText(m.Name), label, terminalText(m.Node))
		}
		return nil
	case "retry":
		if !s.Pending {
			return errors.New("没有等待回执的入网请求")
		}
		return t.finishJoin(setupRequest{Op: "retry"})
	default:
		return t.changeMembership(s, op, arg)
	}
}

func (t *terminal) changeMembership(s enrollment, op, arg string) error {
	q := setupRequest{Op: op, Device: s.Node}
	var err error
	switch op {
	case "remove":
		m, e := s.findMember(arg)
		if e != nil {
			return e
		}
		if m.Pin == "" || !s.Done || s.Node == "" {
			return errors.New("设备配对已变化，请刷新成员列表")
		}
		q.Peer, q.Pin = m.Node, m.Pin
		t.print("  移除 %s · %s，撤销配对与共享。已保存的文件不会删除，现有邀请码仍可复用。\n", terminalText(m.Name), terminalText(m.Node))
	case "lighthouse":
		if s.Address == "" {
			return errors.New("请用 setup 首次登记灯塔")
		}
		q.Op = "replaceLight"
		if q.Device == "" {
			q.Device = s.Profile
		}
		q.Address, err = t.prompt("新灯塔地址（IP 或 IP:端口）", "", false)
		if err != nil {
			return err
		}
		if q.Address == "" {
			return errors.New("请输入灯塔地址")
		}
		q.Code, err = t.prompt("新灯塔邀请码 LH1-…（隐藏输入）", "", true)
		if err != nil {
			return err
		}
		t.print("  %s → %s · 仅更换本机灯塔，原子网邀请将失效。\n", terminalText(s.Address), terminalText(q.Address))
	case "switch", "leave":
		if op == "switch" {
			if !s.Done || s.Node == "" {
				return errors.New("请先用 setup 选择子网")
			}
			q.Code, err = t.prompt("新子网邀请码 NET1-…（隐藏输入）", "", true)
			if err != nil {
				return err
			}
			t.print("  验证邀请码后切换子网，沿用设备档案。\n")
		} else if s.Node == "" {
			if s.Mode != "join" || s.Done {
				return errors.New("没有可退出的子网")
			}
			q.Op, q.Device = "back", s.Profile
		}
		if s.Done {
			t.print("  退出 %s · %d 项进行中的计划，%d 项共享。保留本机文件、聊天和模型，停止共享。未派发的计划尝试交回，执行中进度保留供核对。\n", terminalText(s.Network), s.Active, s.Shares)
		} else {
			t.print("  放弃加入 %s，返回选择子网。\n", terminalText(s.Network))
		}
	default:
		return errors.New("未知成员操作")
	}
	if (op == "lighthouse" || op == "switch") && q.Code == "" {
		return errors.New("邀请码不能为空")
	}
	ok, err := t.prompt("确认操作？y/N", "N", false)
	if err != nil {
		return err
	}
	if !strings.EqualFold(ok, "y") && ok != "是" {
		t.print("  已取消\n")
		return nil
	}
	now, err := t.enroll(q)
	if err != nil {
		// A failed return receipt may occur after the profile pointer changed.
		// Never retry the destructive operation on the new profile.
		if latest, e := t.enroll(setupRequest{Op: "status"}); e == nil && (latest.Node != s.Node || latest.Profile != s.Profile) {
			t.setupNotice(latest)
			if latest.Done {
				t.print("  当前子网 · %s\n", terminalText(latest.Network))
			}
		}
		return err
	}
	switch op {
	case "remove":
		t.print("  已撤销设备配对与共享 · %s\n", terminalText(q.Peer))
	case "lighthouse":
		t.print("  已连接灯塔 · %s\n", terminalText(now.Address))
	case "leave":
		t.print("  已退出 · 用 setup 创建或加入子网\n")
	case "switch":
		if !now.Done {
			t.setupNotice(now)
			return fmt.Errorf("已退出原子网，尚未加入 %s。用 setup 继续", terminalText(now.Network))
		}
		t.print("  已切换到 %s · %s\n", terminalText(now.Network), terminalText(now.Device))
	}
	return nil
}
