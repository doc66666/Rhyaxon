//go:build android && mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// This pure-Go executable has no Android libc resolver. The application supplies
// fresh system DNS results over its private pipe, never a substitute TLS host.
type handsetDNS struct {
	host      string
	addresses []string
}
type dnsKey struct{}

func withDNS(ctx context.Context, base string, addresses []string) context.Context {
	u, err := url.Parse(base)
	if err != nil || len(addresses) == 0 {
		return ctx
	}
	return context.WithValue(ctx, dnsKey{}, handsetDNS{u.Hostname(), addresses})
}
func installHandsetDNS() {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	direct := tr.DialContext
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		h, port, _ := net.SplitHostPort(address)
		d, ok := ctx.Value(dnsKey{}).(handsetDNS)
		if !ok || !strings.EqualFold(h, d.host) || net.ParseIP(h) != nil {
			return direct(ctx, network, address)
		}
		var err error
		for _, ip := range d.addresses {
			if net.ParseIP(ip) == nil {
				continue
			}
			child, stop := context.WithTimeout(ctx, 4*time.Second)
			var conn net.Conn
			conn, err = direct(child, network, net.JoinHostPort(ip, port))
			stop()
			if err == nil {
				return conn, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		if err == nil {
			return nil, errors.New("手机未解析到可用地址")
		}
		return nil, err
	}
	http.DefaultTransport = tr
}
func (h *handset) configure(ctx context.Context, req command) (any, error) {
	var r struct {
		Op     string
		Config providerConfig
	}
	if decodeLocal(req.Data, &r) != nil {
		return nil, errors.New("模型配置格式不正确")
	}
	q := r.Config
	switch r.Op {
	case "clear":
		h.config = providerConfig{}
		h.model = nil
		return true, nil
	case "apply", "check":
		q.Base = strings.TrimRight(strings.TrimSpace(q.Base), "/")
		q.Name = strings.TrimSpace(q.Name)
		q.Key = strings.TrimSpace(q.Key)
		q.Worker = ""
		m, err := q.model()
		if err != nil {
			return nil, err
		}
		if r.Op == "check" {
			return q.check(withDNS(ctx, q.Base, req.Addresses))
		}
		h.model = m
		h.config = q.display()
		return h.config, nil
	}
	return nil, errors.New("未知模型设置")
}

func handsetTask(p planProgress) mobileTask {
	kind := "计划"
	if p.Swarm {
		kind = "蜂群"
	}
	row := mobileTask{Kind: kind, Title: mobileText(p.Goal, 210), Phase: mobilePhase(p.Phase, p.Paused), Updated: p.Updated, Answer: mobileText(p.Answer, 2400), Total: len(p.Steps)}
	mobilePlan(&row, p)
	for _, step := range p.Steps {
		if p.State[step.ID] == "completed" {
			row.Done++
		}
	}

	row.Control = p.Parent == ""
	return row
}
func handsetPlans(s *station) []mobileTask {
	var rows []mobileTask
	for _, p := range s.allPlans() {
		rows = append(rows, handsetTask(p))
	}
	return rows
}
func (h *handset) view(s *station) any {
	var messages []map[string]any
	for _, m := range h.dialog.Messages() {
		v := map[string]any{"id": m.ID, "role": m.Role, "text": m.Text, "at": m.At, "pending": m.Pending, "replyTo": m.ReplyTo, "failed": m.Failed}
		if m.PlanID != "" {
			v["planId"] = mobileRef("plan", m.PlanID)
			v["planMode"] = m.PlanMode
			v["planPhase"] = m.PlanPhase
			v["planStamp"] = m.PlanStamp
			v["planRecovered"] = m.PlanRecovered
		}
		messages = append(messages, v)
	}
	return map[string]any{"studio": true, "tasks": handsetPlans(s), "messages": messages}
}
func (h *handset) ask(s *station, q mobileRequest, ids, addresses []string) (any, error) {
	if h.model == nil {
		return nil, errors.New("请先配置手机的模型与 API")
	}
	ctx := withDNS(h.life, h.config.Base, addresses)
	err := h.dialog.Send(ctx, h.model, q.Key, q.Text, ids, func(name string) string {
		var data any
		switch name {
		case "list_devices":
			type item struct {
				Name          string
				Online, Local bool
			}
			var devices []item
			for _, t := range s.mobileTargets() {
				devices = append(devices, item{t.Name, t.Online, t.ID == "local"})
			}
			data = devices
		case "list_plans":
			type plan struct {
				Title, Kind, Phase string
				Done, Total        int
			}
			var plans []plan
			for _, t := range handsetPlans(s) {
				plans = append(plans, plan{t.Title, t.Kind, t.Phase, t.Done, t.Total})
			}
			data = plans
		case "list_notices":
			replies := map[string]any{}
			s.mobileIndex(s.mobileTargets(), replies)
			data = replies["notices"]
		}
		body, _ := json.Marshal(data)
		return string(body)
	})
	return err == nil, err
}

type handsetOffer struct {
	Peer  string
	Share struct {
		Kind      string
		Expires   time.Time
		Profile   *c.Resources
		BoundTask string
		Project   bool
	}
}

func handsetOffers(ctx context.Context, s *station, t mobileTarget) ([]handsetOffer, error) {
	v, err := s.callDesk(ctx, t.peer, deskRequest{Action: "offers"})
	if err != nil {
		return nil, err
	}
	var rows []handsetOffer
	raw, ok := v.(json.RawMessage)
	if !ok || json.Unmarshal(raw, &rows) != nil {
		return nil, errors.New("无法读取设备目录")
	}
	return rows, nil
}
func coordinator(s *station, targets map[string]mobileTarget) (mobileTarget, error) {
	choice := s.deskIndex().Choice.Node
	for _, t := range targets {
		if t.ID != "local" && t.peer == choice && t.Online {
			return t, nil
		}
	}
	return mobileTarget{}, errors.New("请等待子网司南电脑上线后发起协作")
}
func handsetWorker(card *c.Resources) bool {
	return card != nil && strings.TrimSpace(card.OS) != "" && !card.CommunicationOnly() && (card.Slots > 0 || card.Queueable)
}
func handsetEntries(ctx context.Context, s *station, t mobileTarget) ([]mobileEntry, error) {
	rows, err := handsetOffers(ctx, s, t)
	if err != nil {
		return nil, errors.New("暂时无法获取司南的蜂群入口")
	}
	seen := map[string]bool{}
	entries := []mobileEntry{}
	for _, r := range rows {
		if r.Share.Kind != "swarm" || r.Share.Project || r.Share.BoundTask != "" || !handsetWorker(r.Share.Profile) || r.Peer == s.host.Node || seen[r.Peer] || !r.Share.Expires.After(time.Now()) {
			continue
		}
		name := "设备 " + mobileRef(r.Peer)[:5]
		if r.Share.Profile != nil && r.Share.Profile.DisplayName != "" {
			name = mobileText(r.Share.Profile.DisplayName, 60)
		}
		entries = append(entries, mobileEntry{mobileRef(r.Peer), name})
		seen[r.Peer] = true
	}
	return entries, nil
}

type handsetSuggestion struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Via        string `json:"via"`
	node, from string
}

// Ask only trusted peers for their directory. Discovery grants no access.
// A user selection triggers the standard signed, same-owner introduction.
func (h *handset) discover(ctx context.Context, s *station, targets map[string]mobileTarget) []handsetSuggestion {
	ctx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	type result struct {
		via    mobileTarget
		offers []handsetOffer
	}
	ch := make(chan result, len(targets))
	count := 0
	for _, t := range targets {
		if !t.Online || t.ID == "local" {
			continue
		}
		count++
		go func(t mobileTarget) { rows, _ := handsetOffers(ctx, s, t); ch <- result{t, rows} }(t)
	}
	h.suggestions = map[string]handsetSuggestion{}
	out := []handsetSuggestion{}
	for ; count > 0; count-- {
		var p result
		select {
		case p = <-ch:
		case <-ctx.Done():
			return out
		}
		for _, r := range p.offers {
			if r.Peer == s.host.Node || !validManagedNode(r.Peer, s.host.Owner) || s.link.Pin(r.Peer) != "" || !r.Share.Expires.After(time.Now()) {
				continue
			}
			id := mobileRef(r.Peer)
			if _, found := h.suggestions[id]; found {
				continue
			}
			name := "设备 " + r.Peer[max(0, len(r.Peer)-6):]
			if r.Share.Profile != nil && r.Share.Profile.DisplayName != "" {
				name = mobileText(r.Share.Profile.DisplayName, 64)
			}
			v := handsetSuggestion{id, name, p.via.Name, r.Peer, p.via.peer}
			h.suggestions[id] = v
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b handsetSuggestion) int { return strings.Compare(a.Name, b.Name) })
	return out
}
func (h *handset) selectDevice(ctx context.Context, s *station, id string) (mobileTarget, error) {
	item, ok := h.suggestions[id]
	link, mesh := s.link.(*meshLink)
	if !ok || !mesh {
		return mobileTarget{}, errors.New("请刷新设备列表")
	}
	if s.link.Pin(item.node) == "" {
		if err := link.introduceOwn(ctx, item.from, item.node); err != nil {
			return mobileTarget{}, errors.New("未能建立连接，请检查两台设备是否在线")
		}
	}
	for _, d := range s.mobileTargets() {
		if d.peer == item.node {
			return d, nil
		}
	}
	return mobileTarget{}, errors.New("设备尚未同步，请刷新后重试")
}
