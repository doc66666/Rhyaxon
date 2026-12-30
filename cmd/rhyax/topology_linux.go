//go:build mesh && client

package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/mesh"
)

func connectionLabel(p localPeer) string {
	if p.Connected {
		switch p.Route {
		case "direct":
			return "本机直连"
		case "relay":
			return "灯塔中继"
		}
	}
	switch {
	case p.Online && p.Route == "direct":
		return "可直连 · 备用"
	case p.Online && p.Route == "relay":
		return "可经灯塔连接 · 备用"
	case p.Route == "unknown" || p.Route == "pending" || p.Route == "stale":
		return "等待探测"
	case p.Online:
		return "可连接 · 备用"
	}
	return "暂不可达"
}

// The first row is the observer. A neighbor's report is never a local lease.
// Build a new projection on each read so peers and expired reports cannot stick.
func (t *terminal) printMap(n localNetwork) {
	names := map[string]string{}
	paired := map[string]localPeer{}
	var ids []string
	var self string
	remember := func(id, name string) {
		if id == "" {
			return
		}
		if _, ok := names[id]; !ok {
			ids = append(ids, id)
		}
		if name != "" || names[id] == "" {
			names[id] = name
		}
	}
	for i, r := range n.Topology {
		if i == 0 {
			self = r.ID
		}
		remember(r.ID, r.Name)
		for _, e := range r.Links {
			remember(e.To, "")
		}
	}
	for _, p := range n.Peers {
		if p.MapID == "" {
			continue
		}
		paired[p.MapID] = p
		remember(p.MapID, p.DisplayName)
	}
	label := func(id string) string {
		name := terminalText(names[id])
		if name == "" {
			name = "设备"
		}
		return fmt.Sprintf("%s [%s]", name, terminalText(id[max(0, len(id)-8):]))
	}
	if len(ids) > 0 {
		t.heading(fmt.Sprintf("可见拓扑 · %d 个节点", len(ids)))
		for _, id := range ids {
			state := "邻居报告 · 间接可见"
			if p, ok := paired[id]; ok {
				state = connectionLabel(p)
			}
			if id == self {
				state = "本机"
			}
			t.print("  %s   %s\n", label(id), state)
		}
		for _, r := range n.Topology {
			if r.ID == self {
				for _, e := range r.Links {
					if p, ok := paired[e.To]; ok && p.Connected && p.Route == e.Route && (e.Route == "direct" || e.Route == "relay") {
						t.print("  本机 → %s   %s\n", label(e.To), connectionLabel(p))
					}
				}
				continue
			}
			t.print("  报告源 %s · %d 跳 · %.1f 秒前 · v%d\n", label(r.ID), r.Hops, float64(r.Age)/1000, r.Rev)
			for _, e := range r.Links {
				if e.To == self {
					continue
				}
				via := "备用关系"
				switch e.Route {
				case "direct":
					via = "直连"
				case "relay":
					via = "灯塔中继"
				case "pending":
					via = "等待探测"
				case "offline":
					via = "暂不可达"
				case "available":
				default:
					via = "未确认"
				}
				t.print("    %s → %s   %s（报告）\n", label(r.ID), label(e.To), via)
			}
		}
	}
	for _, p := range n.Peers {
		if p.LastHelper != "" && p.ViaAt > 0 {
			t.print("  最近转发  %s → %s → %s · %s（历史记录）\n", "本机", label(p.LastHelper), label(p.MapID), time.UnixMilli(p.ViaAt).Local().Format("01-02 15:04:05"))
		}
	}
	if n.WAN != nil {
		var stats mesh.WANStats
		data, err := json.Marshal(n.WAN)
		if err == nil && json.Unmarshal(data, &stats) == nil && string(data) != "null" {
			online := len(slices.DeleteFunc(slices.Clone(stats.Lighthouses), func(l mesh.LighthouseStatus) bool { return !l.Reserved }))
			state := "未登记"
			if stats.Reserved {
				state = "已登记"
			}
			t.heading("灯塔与子网转发")
			t.print("  灯塔%s   已连接 %d/%d   中继流累计 %d\n", state, online, len(stats.Lighthouses), stats.RelayStreams)
			t.print("  本机转发   当前 %d   累计 %d   %d B\n", stats.PeerActive, stats.PeerCircuits, stats.PeerBytes)
		}
	}
}
