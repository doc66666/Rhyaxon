//go:build mesh && client

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/mesh"
)

// Never include codes, signatures, receipts or chat epochs in a directory listing.
type linuxPerson struct {
	Node   string `json:"node"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
	Auto   bool   `json:"auto,omitempty"`
}
type linuxDirectory struct {
	Status  string        `json:"status"`
	Public  string        `json:"public,omitempty"`
	Private bool          `json:"private"`
	Cards   []linuxPerson `json:"cards"`
	Peers   []linuxPerson `json:"peers"`
}

func personIndex(people []linuxPerson, key string) (int, error) {
	if key == "" {
		return -1, errors.New("请填写联系人 ID")
	}
	for i, p := range people {
		if p.Node == key {
			return i, nil
		}
	}
	found := -1
	for i, p := range people {
		if key == p.Name || len(key) >= 6 && strings.HasSuffix(p.Node, key) {
			if found != -1 {
				return -1, errors.New("匹配到多位用户，请用 contacts 中的完整 ID")
			}
			found = i
		}
	}
	if found < 0 {
		return -1, errors.New("未找到用户，用 contacts 核对名称和 ID")
	}
	return found, nil
}
func (t *terminal) contact(node, arg string) error {
	op, name, _ := strings.Cut(arg, " ")
	name = strings.TrimSpace(name)
	query := map[string]any{"id": node, "op": "contacts." + op, "material": name}
	var view mesh.ContactView
	switch op {
	case "show", "code":
		if name == "" {
			return errors.New("请填写对外显示的名称")
		}
	case "hide", "revoke":
		if name != "" {
			return errors.New("隐藏或撤销无需参数")
		}
	case "add":
		var card mesh.ContactCard
		if name == "" {
			code, e := t.prompt("对方联系码", "", true)
			if e != nil {
				return e
			}
			query["op"] = "contacts.lookup"
			query["material"] = code
			if e = t.call("/api/station", query, &card); e != nil {
				return e
			}
		} else {
			if strings.HasPrefix(name, "CT1-") {
				return errors.New("请运行 contact add 后在隐藏输入框粘贴联系码")
			}
			if err := t.call("/api/station", map[string]string{"op": "contacts.list", "id": node}, &view); err != nil {
				return err
			}
			i, e := personIndex(directoryCards(view), name)
			if e != nil {
				return e
			}
			card = view.Cards[i]
		}
		t.print("  %s   %s\n", terminalText(card.Name), terminalText(card.Invite.Inviter.Node))
		ok, e := t.prompt("添加为联系人？仅建立用户联系，不加入对方子网 (y/N)", "N", false)
		if e != nil {
			return e
		}
		if !strings.EqualFold(ok, "y") {
			t.print("  已取消\n")
			return nil
		}
		var reply json.RawMessage
		if e = t.call("/api/station", map[string]any{"op": "contacts.add", "id": node, "payload": card}, &reply); e != nil {
			return e
		}
		var result struct{ Queued bool }
		if string(reply) == "true" {
			t.print("  已建立联系\n")
		} else if json.Unmarshal(reply, &result) == nil && result.Queued {
			t.print("  已保存，正在等待对方回执，将自动重试\n")
		} else {
			t.print("  需要手动交付回执，请在桌面端使用旧版邀请与回执\n")
		}
		return nil
	default:
		return errors.New("用法  contact show 名称 | hide | code 名称 | revoke | add [公开名称或ID]")
	}
	if err := t.call("/api/station", query, &view); err != nil {
		return err
	}
	switch op {
	case "code":
		if view.Private == nil {
			return errors.New("未生成联系码")
		}
		t.print("%s\n", terminalText(view.Private.Code))
	case "revoke":
		t.print("  已撤销本机联系码，已有联系不变\n")
	case "hide":
		t.print("  已停止展示名片\n")
	case "show":
		if view.Public == nil {
			return errors.New("未能展示名片，请核对灯塔版本和连接")
		}
		t.print("  同灯塔可见   %s\n", terminalText(view.Public.Name))
	}
	return nil
}

func directoryCards(v mesh.ContactView) []linuxPerson {
	cards := make([]linuxPerson, 0, len(v.Cards))
	for _, c := range v.Cards {
		cards = append(cards, linuxPerson{Node: c.Invite.Inviter.Node, Name: c.Name, Online: true})
	}
	return cards
}

type linuxCoop struct {
	Self  string
	Peers []coopContact
	Auto  []coopRule
	Jobs  map[string]*coopJob
}

func (t *terminal) people(node, op, arg string, raw bool) error {
	if op == "contact" {
		return t.contact(node, arg)
	}
	var state linuxCoop
	if err := t.call("/api/station", map[string]string{"op": "coop.list"}, &state); err != nil {
		return err
	}
	if state.Self != node {
		return errors.New("身份已切换，请刷新联系人")
	}
	switch op {
	case "job", "joint":
		return t.collaboration(state, op, arg, raw)
	case "jobs":
		if raw {
			return json.NewEncoder(t.out).Encode(state.Jobs)
		}
		jobs := make([]*coopJob, 0, len(state.Jobs))
		for _, j := range state.Jobs {
			jobs = append(jobs, j)
		}
		slices.SortFunc(jobs, func(a, b *coopJob) int { return strings.Compare(a.Spec.ID, b.Spec.ID) })
		if len(jobs) == 0 {
			t.print("  暂无跨用户委托\n")
		}
		for _, j := range jobs {
			t.print("  %s   %s   %s   %s\n    %s\n", terminalText(j.Spec.ID), terminalText(j.Spec.Mode), terminalText(j.Phase), terminalText(j.Spec.Origin), terminalText(j.Spec.Goal))
		}
		return nil
	case "accept", "decline":
		if j := state.Jobs[arg]; j == nil || j.Phase != "invited" || j.Spec.ID != arg || j.Spec.Round < 1 || j.Spec.Origin == "" || j.Spec.Origin == node {
			return errors.New("请用 jobs 核对待接收的委托 ID")
		}
		if e := t.call("/api/station", map[string]string{"op": "coop." + op, "id": arg}, nil); e != nil {
			return e
		}
		t.print("  委托已处理\n")
		return nil
	}

	var n localNetwork
	if e := t.call("/api/station", map[string]string{"op": "network", "id": "visible"}, &n); e != nil {
		return e
	}
	peers := map[string]localPeer{}
	for _, p := range n.Peers {
		peers[p.Node] = p
	}
	list := linuxDirectory{Peers: []linuxPerson{}}
	for _, c := range state.Peers {
		p := peers[c.Peer]
		auto := slices.ContainsFunc(state.Auto, func(r coopRule) bool { return r.Peer == c.Peer && r.Simple })
		list.Peers = append(list.Peers, linuxPerson{Node: c.Peer, Name: p.DisplayName, Online: c.Online, Auto: auto})
	}
	if op == "contacts" {
		var v mesh.ContactView
		if err := t.call("/api/station", map[string]string{"op": "contacts.list", "id": node}, &v); err != nil {
			return err
		}
		list.Status, list.Private, list.Cards = v.Status, v.Private != nil, directoryCards(v)
		if v.Public != nil {
			list.Public = v.Public.Name
		}
		skip := func(p linuxPerson) bool {
			return !strings.Contains(strings.ToLower(p.Name+" "+p.Node), strings.ToLower(arg))
		}
		list.Cards = slices.DeleteFunc(list.Cards, skip)
		list.Peers = slices.DeleteFunc(list.Peers, skip)
		if raw {
			return json.NewEncoder(t.out).Encode(list)
		}
		t.heading("我的联系人")
		for _, p := range list.Peers {
			mark, trust := "○", "逐次接收"
			if p.Online {
				mark = "●"
			}
			if p.Auto {
				trust = "自动接收普通委托"
			}
			t.print("  %s  %s   %s   %s\n", mark, terminalText(p.Name), terminalText(p.Node), trust)
		}
		if len(list.Peers) == 0 {
			t.print("  暂无匹配的联系人\n")
		}
		t.heading("同灯塔发现")
		if list.Public != "" {
			t.print("  我的公开名片   %s\n", terminalText(list.Public))
		}
		if list.Private {
			t.print("  私下联系码有效\n")
		}
		switch list.Status {
		case "ready":
			if len(list.Cards) == 0 {
				t.print("  暂无匹配的公开名片\n")
			}
		case "offline":
			t.print("  灯塔未连接，仍可用 contact add 输入联系码\n")
		default:
			t.print("  目录暂不可用，需 0.6.0 灯塔，仍可用 contact add 输入联系码\n")
		}
		for _, p := range list.Cards {
			t.print("  %s   %s\n", terminalText(p.Name), terminalText(p.Node))
		}
		return nil
	}
	id, rest, _ := strings.Cut(arg, " ")
	i, err := personIndex(list.Peers, id)
	if err != nil {
		return err
	}
	peer := list.Peers[i].Node
	switch op {
	case "delegate":
		if rest == "" {
			return errors.New("请填写委托内容")
		}
		var job string
		cmd := coopCommand{Mode: "simple", Goal: rest, Parties: []coopParty{{Peer: peer}}}
		if err = t.call("/api/station", map[string]any{"op": "coop.start", "payload": cmd}, &job); err != nil {
			return err
		}
		t.print("  %s\n", terminalText(job))
	case "trust":
		if rest != "ask" && rest != "allow" {
			return errors.New("用法  trust 联系人ID ask|allow")
		}
		if err = t.call("/api/station", map[string]any{"op": "coop.trust", "peer": peer, "payload": coopCommand{Text: rest}}, nil); err != nil {
			return err
		}
		t.print("  已更新普通委托接收方式\n")
	default:
		p, ok := peers[peer]
		if !ok || p.ChatEpoch == "" {
			return errors.New("会话尚未就绪，请核对回执")
		}
		return t.privateChat(p, op, rest, raw)
	}
	return nil
}

func routeComparison(sample any, now int64) string {
	fields, _ := sample.(map[string]any)
	at, a := fields["at"].(float64)
	direct, d := fields["directMs"].(float64)
	relay, r := fields["relayMs"].(float64)
	if !a || !d || !r || at <= 0 || direct < 0 || relay < 0 || now < int64(at) || now-int64(at) >= int64(30*time.Second/time.Millisecond) {
		return ""
	}
	preference := ""
	if fields["preferRelay"] == true {
		preference = "  ·  暂时优先中继"
	}
	return fmt.Sprintf("直连 %.0f ms  ·  中继 %.0f ms%s", direct, relay, preference)
}
