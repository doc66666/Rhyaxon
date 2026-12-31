//go:build android && mesh

// Android-only entry point. The application owns both ends of this pipe.
// No HTTP listener, phone gateway or execution worker is started.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

type handset struct {
	hub         *mobileHub
	boot        *stationBoot
	root        string
	setup       http.Handler
	ready       bool
	created     bool
	life        context.Context
	dialog      *rhyax.HandsetDialog
	model       *rhyax.ChatModel
	config      providerConfig
	suggestions map[string]handsetSuggestion
}

type command struct {
	ID        int
	Action    string
	Data      json.RawMessage
	Addresses []string
}

func main() {
	if err := startHandset(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func startHandset() error {
	installHandsetDNS()
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "network")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	model := gatewayModel{}
	e, err := rhyax.NewHandset(model)
	if err != nil {
		return err
	}
	defer e.Close()
	file := filepath.Join(dir, "lighthouse")
	boot := &stationBoot{dir: dir}
	h := &handset{hub: &mobileHub{}, boot: boot, root: root}
	defer boot.close()
	boot.open = func(id string, _ json.RawMessage) (http.Handler, any, func(), error) {
		dialog, err := e.OpenHandsetDialog(filepath.Join(root, "chat-"+mobileRef(id)+".json"))
		if err != nil {
			return nil, nil, nil, err
		}
		s := localStation(e, id)
		s.networkSetup = true
		s.resumeCommitted = true
		s.tools = nil
		s.host.OwnOffers = nil
		s.host.OpenText = nil
		s.host.BindText = nil
		s.host.StopOwnWork()
		s.lighthouseFile = file
		s.udpAddr = "0.0.0.0:0"
		s.udp6Addr = "[::]:0"
		if err := s.connect(boot.dir, "lan"); err != nil {
			return nil, nil, nil, err
		}
		// This client must never publish itself as the subnet's default planner.
		s.desk.mu.Lock()
		if x := s.desk.state.Choice; x.Node == id && x.Writer == id && x.Version == 1 {
			s.desk.state.Choice.Version = 0
		}
		s.desk.mu.Unlock()
		if err := s.pauseOwnWork(true); err != nil {
			s.link.Close()
			return nil, nil, nil, err
		}
		ctx, cancel := context.WithCancel(context.Background())
		h.life = ctx
		h.dialog = dialog
		h.hub.station.Store(s)
		watchDone := make(chan struct{})
		go func() { defer close(watchDone); s.watch(ctx) }()
		return http.NotFoundHandler(), nil, func() {
			cancel()
			<-watchDone
			dialog.WaitForAnswer()
			s.link.Close()
			h.suggestions = nil
		}, nil
	}
	// Share the desktop enrollment state machine. The provider is the existing
	// zero-slot network model, so no API key or model configuration enters the APK.
	local := &localProvider{active: providerConfig{Name: model.Name()}}
	wrap, err := setupNetwork(boot, e, local, h.hub, "localhost", file)
	if err != nil {
		return err
	}
	h.setup = wrap(http.NotFoundHandler())
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var req command
		if json.Unmarshal(in.Bytes(), &req) != nil {
			return errors.New("invalid request")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		v, err := h.handle(ctx, req)
		cancel()
		result := map[string]any{"id": req.ID, "value": v}
		if err != nil {
			result["error"] = err.Error()
		}
		if err = out.Encode(result); err != nil {
			return err
		}
	}
	return in.Err()
}

func (h *handset) enroll(ctx context.Context, req command) (any, error) {
	var q setupRequest
	if req.Action == "init" {
		q.Op = "status"
	} else if decodeLocal(req.Data, &q) != nil {
		return nil, errors.New("请检查入网信息")
	}
	switch q.Op {
	case "register", "join", "create", "back", "retry", "status", "check", "leave", "switch", "remove", "replaceLight":
	case "renew", "revoke":
		// A stale invitation sheet must not revoke the next network's invitation.
		current, err := h.enroll(ctx, command{Action: "init"})
		if err != nil {
			return nil, err
		}
		st := current.(map[string]any)
		node, _ := st["node"].(string)
		offer, _ := st["offer"].(string)
		if node == "" || q.Device != node || q.Code != offer {
			return nil, errors.New("设备或邀请已变化，请刷新后再操作")
		}
	case "finish":
		q.Draft = profileDraft{Name: q.Name, Role: "移动端", Description: "通过子网对话，查看任务和成果", Tags: []string{"移动端"}}
	default:
		return nil, errors.New("不支持的入网操作")
	}
	// Invoke the existing handler in process, never over an exposed local port.
	body, _ := json.Marshal(q)
	r := httptest.NewRequestWithContext(ctx, "POST", "http://localhost/api/setup", bytes.NewReader(body))
	r.Header.Set("Origin", "http://localhost")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Rhyaxon-Local", "settings")
	w := httptest.NewRecorder()
	h.setup.ServeHTTP(w, r)
	if w.Code != 200 {
		return nil, errors.New(strings.TrimSpace(w.Body.String()))
	}
	var v map[string]any
	if json.Unmarshal(w.Body.Bytes(), &v) != nil {
		return nil, errors.New("无法读取入网状态")
	}
	if v["waiting"] == true {
		return h.enroll(ctx, command{Action: "init"})
	}
	h.ready = v["done"] == true
	h.created = h.ready && v["mode"] == "create"
	return v, nil
}

// The shared membership algorithm can temporarily select this phone after
// the last computer leaves. Hand that role to the next eligible computer,
// just as when creating a subnet. Never override an existing remote choice.
func (h *handset) ensurePlanner(s *station) {
	s.desk.mu.Lock()
	choice := s.desk.state.Choice
	// A joined handset can lose its inviter before the first choice delta.
	// In that case membership records the departure but the local placeholder
	// stays at version zero. Let the next eligible computer take over, while
	// still waiting for the original coordinator during normal enrollment.
	lostMember := len(s.desk.state.Departed) != 0
	s.desk.mu.Unlock()
	if choice.Node != s.host.Node || (choice.Version == 0 && !h.created && !lostMember) {
		return
	}
	for _, peer := range s.link.localPeers().Peers {
		if !s.offersExecution(peer, "plan") {
			continue
		}
		for _, offer := range peer.Shares {
			if offer.Peer == s.host.Node && offer.Kind == "plan" && offer.Automatic && offer.BoundTask == "" && offer.Profile != nil && !offer.Profile.CommunicationOnly() && !offer.Project && offer.Profile.OS != "" && (offer.Profile.Slots > 0 || offer.Profile.Queueable) && offer.Expires.After(time.Now()) {
				if s.chooseLeader(peer.Node, choice.Version) == nil {
					return
				}
			}
		}
	}
}

// Rebuild each request from the fields used by the Android UI. In particular,
// never forward generic commands, tool arguments, steering or arbitrary file paths.
func (h *handset) handle(ctx context.Context, req command) (any, error) {
	if req.Action == "model" {
		return h.configure(ctx, req)
	}
	if req.Action == "init" || req.Action == "setup" {
		return h.enroll(ctx, req)
	}
	// Only this private pipe can access phone-local archives or release a
	// discarded attachment, even while the membership page is active.
	if req.Action == "archives" || req.Action == "archive" || req.Action == "archiveFile" {
		return h.archive(req)
	}
	if req.Action == "discard" {
		var drop struct {
			Device string
			Files  []string
		}
		if decodeLocal(req.Data, &drop) != nil {
			return nil, errors.New("无效附件")
		}
		rhyax.DropPicks(drop.Device, drop.Files)
		return true, nil
	}
	// Serialize the station snapshot with forced removal by membershipLoop.
	h.boot.mu.Lock()
	defer h.boot.mu.Unlock()
	s := h.hub.station.Load()
	if !h.ready || s == nil || s.leaving.Load() {
		if req.Action == "status" {
			return map[string]any{"setupRequired": true}, nil
		}
		return nil, errors.New("网络成员状态已变化，请返回选网")
	}
	if req.Action == "people" {
		return handsetPeople(ctx, s, req.Data)
	}
	var data struct {
		Device, Text, Key, ID, Peer, Kind, Step, Digest, Node, Coordinator string
		Files                                                              []string
		Revision, Term                                                     uint64
		NodeTime                                                           int64
	}
	if decodeLocal(req.Data, &data) != nil {
		return nil, errors.New("请求参数无效")
	}
	targets := s.mobileTargets()
	if req.Action == "discover" {
		return h.discover(ctx, s, targets), nil
	}
	if req.Action == "select" {
		return h.selectDevice(ctx, s, data.ID)
	}
	if data.Device == "" {
		data.Device = "local"
	}
	t, ok := targets[data.Device]
	if ok {
		switch req.Action {
		case "collaboration":
			// The selected desktop owns both the invitation and the execution.
			if t.ID == "local" || !mobileMessageKey.MatchString(data.Key) || (data.Kind != "accept" && data.Kind != "decline") {
				return nil, errors.New("请选择收到邀请的电脑")
			}
			snapshot, err := handsetStudio(ctx, s, t.peer)
			if err != nil {
				return nil, err
			}
			raw, err := json.Marshal(snapshot)
			var view mobileView
			if err == nil && json.Unmarshal(raw, &view) == nil && view.Studio {
				for _, task := range view.Tasks {
					// ID binds the job and round. Compare the inviter and invitation again,
					// including any requirement edits made while the card was visible.
					if task.ID == data.ID && task.InviteFrom != "" && task.InviteFrom == data.Peer && task.Invitation == data.Text && task.Phase == "待你确认" && task.Updated == data.NodeTime {
						return s.mobileAction(ctx, t, mobileRequest{Action: "collaboration", ID: data.ID, Kind: data.Kind, Key: data.Key})
					}
				}
			}
			return nil, errors.New("邀请已更新，请刷新后查看")
		case "pause", "resume", "stop", "detail", "redo", "output":
			return handsetControl(ctx, s, t, targets, req.Action, data.ID, data.Key, data.Revision, data.Term, data.Step, data.Text, data.Digest, data.Node, data.Coordinator)
		case "panel":
			if data.Kind == "devices" && t.ID == "local" {
				panel, err := handsetMap(s)
				return map[string]any{"result": panel}, err
			}
		case "previewLocal":
			if t.ID != "local" {
				return nil, errors.New("请切回手机会话")
			}
			if len(data.Files) != 1 {
				return nil, errors.New("请选择一份附件")
			}
			text, images, err := h.dialog.Preview(data.ID, data.Files[0])
			if err != nil {
				return nil, errors.New("手机附件不可用")
			}
			return map[string]any{"text": text, "images": images}, nil
		}
	}
	if req.Action == "status" {
		h.ensurePlanner(s)
		ids := map[string]string{}
		for id, d := range targets {
			ids[mobileRef(d.peer)] = id
		}
		reply := map[string]any{"name": s.localResources().DisplayName, "devices": targets, "studio": true, "write": true, "identities": ids}
		s.mobileIndex(targets, reply)
		reply["capacity"] = handsetCapacity(s, targets)
		reply["identity"] = s.host.Node
		states := map[string]phonePlanState{}
		for _, p := range s.allPlans() {
			if ok && t.ID == "local" && p.Swarm && p.Parent == "" && p.Detail == "" {
				if _, err := syncPhoneSwarm(s, p); err != nil {
					return nil, err
				}
			}
			states[mobileRef("plan", p.ID)] = planState(s, p)
		}
		reply["plans"] = states
		if h.model != nil {
			reply["model"] = h.config
		}
		if ok && t.ID == "local" {
			reply["view"] = h.view(s)
			reply["media"] = h.dialog.MediaIndex()
		} else if ok {
			v, err := handsetStudio(ctx, s, t.peer)
			if err == nil {
				reply["view"] = v
			} else {
				reply["unavailable"] = true
			}
		}
		return reply, nil
	}
	if !ok {
		return nil, errors.New("请选择已连接的电脑")
	}
	if len(data.Files) > 0 && req.Action != "send" {
		return nil, errors.New("附件只能在对话模式发送")
	}
	if t.ID == "local" && (req.Action == "start" || req.Action == "entries") {
		var err error
		t, err = coordinator(s, targets)
		if err != nil {
			return nil, err
		}
		if req.Action == "entries" {
			return handsetEntries(ctx, s, t)
		}
	}
	q := mobileRequest{Action: req.Action, ID: data.ID, Peer: data.Peer, Kind: data.Kind}
	if req.Action == "send" || req.Action == "start" {
		if len(data.Files) > 0 && strings.TrimSpace(data.Text) == "" {
			data.Text = "请阅读所附内容。"
		}
		if !mobileMessageKey.MatchString(data.Key) || strings.TrimSpace(data.Text) == "" || len([]rune(data.Text)) > 6000 {
			return nil, errors.New("请检查消息内容")
		}
		q = mobileRequest{Action: req.Action, Key: data.Key, Text: data.Text}
		if req.Action == "send" {
			if t.ID == "local" {
				return h.ask(s, q, data.Files, req.Addresses)
			}
			if len(data.Files) > 0 {
				if len(data.Files) != 1 {
					return nil, errors.New("电脑会话每条消息支持一个附件")
				}
				name, contents, err := rhyax.PhoneDocument(t.ID, data.Files[0])
				if err != nil {
					return nil, err
				}
				if !chatFilename(name) {
					return nil, errors.New("文件名不适用于电脑端，请重命名后再发")
				}
				_, err = s.mobileAction(ctx, t, mobileRequest{Action: "document", Key: q.Key, Text: q.Text, Name: name, File: contents})
				if err != nil {
					return nil, errors.New("尚未收到附件回执，附件与原文已保留，可重试")
				}
				return true, nil
			}
			payload, _ := json.Marshal(rhyax.DeviceInput{Key: data.Key, Text: data.Text})
			if _, err := s.callDesk(ctx, t.peer, deskRequest{Action: "send", Data: payload}); err != nil {
				return nil, errors.New("尚未收到电脑回执，请保持原文重试")
			}
			return true, nil
		}
		q.Kind = data.Kind
		switch q.Kind {
		case "swarm":
			q.Peer = data.Peer
			if data.Device == "local" {
				var ready bool
				var err error
				t, ready, err = reservePhoneSwarm(s, t, targets, q)
				if err != nil {
					return nil, err
				}
				if ready {
					id := "S-" + stampDesk([]string{t.peer, q.Key})
					return map[string]any{"result": map[string]string{"id": mobileRef("plan", id), "owner": mobileRef(t.peer)}}, nil
				}
			}
		case "plan", "project":
			// The existing inter-device plan RPC includes project support.
			// Keep the chosen computer as coordinator, never this phone.
			in := planInput{Goal: q.Text, Project: q.Kind == "project", Discover: true}
			index := s.deskIndex()
			choice := index.Choice
			if choice.Node != t.peer || choice.Pin != s.link.Pin(t.peer) {
				choice = deskChoice{t.peer, s.link.Pin(t.peer), 1, s.host.Node}
			}
			id := "S-" + stampDesk([]string{s.host.Node, q.Key})
			choice, err := s.reservePlan(id, in, choice)
			if err == nil && choice.Node != s.host.Node && choice.Pin != "" {
				if data.Device == "local" {
					in.Dialogue = s.engine.PlanContext(in.Goal)
				}
				if _, err = s.assignPlan(ctx, choice, in, id, ""); err == nil {
					for _, p := range s.allPlans() {
						if p.ID == id {
							if p.Detail != "" {
								p.Goal, p.Detail, p.Answer, p.Phase = in.Goal, "", "", "syncing"
							}
							s.projectChatTurn(p, false)
							break
						}
					}
					return map[string]any{"result": map[string]string{"id": mobileRef("plan", id), "owner": mobileRef(choice.Node)}}, nil
				}
			}
			return nil, errors.New("尚未收到计划回执，请核对司南的任务进度")
		default:
			return nil, errors.New("未知协作模式")
		}
	} else if !q.readOnly() {
		return nil, errors.New("手机仅支持查看、对话与发起协作")
	}
	result, err := s.mobileAction(ctx, t, q)
	if err != nil {
		return nil, errors.New("电脑暂未返回结果，请检查连接与设备状态")
	}
	if data.Device == "local" && req.Action == "start" && q.Kind == "swarm" {
		id := "S-" + stampDesk([]string{t.peer, q.Key})
		var receipt struct{ ID string }
		raw, _ := json.Marshal(result)
		if json.Unmarshal(raw, &receipt) != nil || receipt.ID != mobileRef("plan", id) {
			return nil, errors.New("正在核对蜂群回执，请保留本次请求重试")
		}
		if err := syncHandsetTurn(s, rhyax.PlanTurn{ID: id, Mode: "蜂群协作", Goal: q.Text, Phase: "syncing"}); err != nil {
			return nil, err
		}
	}
	return map[string]any{"result": result}, nil
}

func syncHandsetTurn(s *station, t rhyax.PlanTurn) error {
	path := filepath.Join(filepath.Dir(filepath.Dir(s.lighthouseFile)), "chat-"+mobileRef(s.host.Node)+".json")
	return s.engine.SyncHandsetTurn(path, t)
}

// A multiplexed desk read puts its deadline on the wire. The short gateway
// probe can already be expired at a PC whose clock leads the handset.
// Keep the authenticated studio request and retry only this read, never sends.
func handsetStudio(ctx context.Context, s *station, peer string) (any, error) {
	read, stop := context.WithTimeout(ctx, 4*time.Second)
	out, err := s.callDesk(read, peer, deskRequest{Action: "mobile.view", ID: "studio"})
	stop()
	if ctx.Err() == nil && (errors.Is(err, c.ErrOffline) || errors.Is(err, context.DeadlineExceeded)) {
		retry, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		return s.callDesk(retry, peer, deskRequest{Action: "mobile.view", ID: "studio"})
	}
	return out, err
}
