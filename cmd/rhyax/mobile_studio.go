package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Mobile operations have no free-form desk, command, path, permission or RPC fields.
type mobileRequest struct {
	Action, Code, Device, Key, Text string
	Run, Card, Steer                string
	ID, Step, Attempt, Kind, Peer   string
	Revision                        uint64
	Name                            string `json:",omitempty"`
	File                            []byte `json:",omitempty"`
}

func (q mobileRequest) readOnly() bool {
	switch q.Action {
	case "panel", "file", "screen", "result", "history", "method", "attachment":
		return true
	}
	return false
}
func mobileRef(parts ...string) string {
	d := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return fmt.Sprintf("%x", d[:16])
}

type mobileEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type mobileStep struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Deps       []string `json:"deps"`
	Identity   string   `json:"identity"`
	Actor      string   `json:"actor"`
	State      string   `json:"state"`
	Status     string   `json:"status"`
	Attempt    string   `json:"attempt,omitempty"`
	Notes      []string `json:"notes,omitempty"`
	Detail     string   `json:"detail,omitempty"`
	Subnet     bool     `json:"subnet,omitempty"`
	Reassigned bool     `json:"reassigned,omitempty"`
}

func mobileDeps(deps []string) []string {
	ids := []string{}
	for _, d := range deps {
		ids = append(ids, mobileRef("step", d))
	}
	return ids
}
func mobileFlow(f c.Flow) mobileTask {
	t := mobileTask{Kind: "本机", Title: "本机任务", Phase: mobilePhase(f.Phase, false), Updated: f.Updated, ID: mobileRef("flow", f.TaskID), Revision: f.Revision, Editable: true, Total: len(f.Steps)}
	labels := map[string]string{"dispatch": "接收需求", "result": "交付结果", "plan": "准备方案", "contract": "约定接口", "tests": "检查用例", "review": "验收", "task": "执行", "ruling": "协调", "report": "汇总"}
	for i, e := range f.Steps {
		label := labels[e.StepID]
		if label == "" {
			label = fmt.Sprintf("步骤 %d", i+1)
		}
		step := mobileStep{ID: mobileRef("step", e.StepID), Name: label, Deps: mobileDeps(f.Links[e.StepID]), Identity: "local", Actor: "本机", State: e.State, Status: mobilePhase(e.State, false), Attempt: mobileRef("attempt", e.AttemptID)}
		for _, m := range f.Marks {
			if m.StepID == e.StepID {
				step.Notes = append(step.Notes, mobileText(m.Text, 240))
			}
		}
		if e.State == "completed" {
			t.Done++
		}
		t.Steps = append(t.Steps, step)
	}
	return t
}
func mobileParties(t *mobileTask, j *coopJob) {
	t.ID = mobileRef("coop", j.Spec.ID, fmt.Sprint(j.Spec.Round))
	if j.Phase == "invited" && j.Index >= 0 {
		t.Phase = "待你确认"
		t.Project = j.Spec.Project
		t.InviteFrom = mobileRef(j.Spec.Origin)
		t.Invitation = mobileText(j.Spec.Goal+"\n"+strings.Join(j.Notes, "\n"), 12000)
	}
	for i, p := range j.Spec.Parties {
		label := mobileText(p.Role, 64)
		if label == "" {
			label = fmt.Sprintf("协作方 %d", i+1)
		}
		step := mobileStep{ID: fmt.Sprint(i), Name: label, Actor: fmt.Sprintf("协作方 %d", i+1), Identity: mobileRef(p.Peer), State: "waiting", Status: "待确认", Deps: []string{}, Subnet: true}
		for _, d := range p.Depends {
			step.Deps = append(step.Deps, fmt.Sprint(d))
		}
		if i < len(j.Reports) {
			r := j.Reports[i]
			step.State = r.State
			step.Status = mobilePhase(r.State, false)
			if step.State == "done" {
				step.State = "completed"
			}
			if r.Progress != nil {
				step.Detail = fmt.Sprintf("完成 %d / %d 步，执行中 %d 步", r.Progress.Done, r.Progress.Steps, r.Progress.Active)
			}
		}
		t.Steps = append(t.Steps, step)
	}
}
func mobilePlan(t *mobileTask, p planProgress) {
	t.ID = mobileRef("plan", p.ID)
	t.Revision = p.Revision
	t.Editable = p.Editable
	t.Control = p.Parent == ""
	t.Resumable = p.Resumable
	t.Project = p.Project
	for _, a := range p.Steps {
		name := mobileText(p.Assignments[a.ID].Name, 64)
		if name == "" {
			name = "设备 " + mobileRef(a.Node)[:5]
		}
		st := p.State[a.ID]
		e := mobileStep{ID: mobileRef("step", a.ID), Name: mobileText(a.ID, 64), Identity: mobileRef(a.Node), Actor: name, Deps: mobileDeps(a.Depends), State: st, Status: mobilePhase(st, p.Paused), Detail: mobileText(p.Partial[a.ID], 460)}
		if p.Paused && st == "running" {
			e.State = "paused"
		}
		if attempt := p.Targets[a.ID]; attempt != "" {
			e.Attempt = mobileRef("attempt", attempt)
		}
		for _, m := range p.Changes {
			if m.Origin == a.ID || slices.Contains(m.Affected, a.ID) {
				e.Notes = append(e.Notes, mobileText(m.Text, 240))
			}
		}
		if len(e.Notes) > 6 {
			e.Notes = e.Notes[len(e.Notes)-6:]
		}
		e.Reassigned = slices.ContainsFunc(p.Takeovers, func(x takeover) bool { return x.Step == a.ID })
		t.Steps = append(t.Steps, e)
	}
}
func (s *station) mobileEntries() []mobileEntry {
	if s.link == nil {
		return nil
	}
	var entries []mobileEntry
	for _, p := range s.link.localPeers().Peers {
		for _, g := range p.Shares {
			if g.Kind != "swarm" || g.Peer != s.host.Node || g.BoundTask != "" || !g.Expires.After(time.Now()) {
				continue
			}
			name := "设备 " + mobileRef(p.Node)[:5]
			if g.Profile != nil && g.Profile.DisplayName != "" {
				name = mobileText(g.Profile.DisplayName, 60)
			}
			entries = append(entries, mobileEntry{mobileRef(p.Node), name})
			break
		}
	}
	return entries
}

// Index notifications by the phone grant, never by raw peer names or station grants.
func (s *station) mobileIndex(targets map[string]mobileTarget, reply map[string]any) {
	desk := s.deskIndex()
	ids := map[string]string{}
	for id, t := range targets {
		ids[t.peer] = id
	}
	var notices []map[string]any
	for _, n := range desk.Notices {
		if id := ids[n.Source]; id != "" {
			notices = append(notices, map[string]any{"device": id, "id": n.ID, "title": mobileText(n.Title, 160), "at": n.At, "failed": n.Failed, "read": n.Read})
			if len(notices) >= 40 {
				break
			}
		}
	}
	reply["notices"] = notices
}
func (s *station) mobileAction(ctx context.Context, target mobileTarget, q mobileRequest) (any, error) {
	if q.Action == "screen" {
		if s.link == nil || target.peer == s.host.Node {
			return nil, c.ErrDenied
		}
		for pass := 0; pass < 2; pass++ {
			if pass > 0 {
				if err := s.link.refresh(ctx, target.peer); err != nil {
					return nil, err
				}
			}
			for _, p := range s.link.localPeers().Peers {
				if p.Node != target.peer {
					continue
				}
				for _, g := range p.Shares {
					if g.Kind != "screen" || g.Peer != s.host.Node || !g.Expires.After(time.Now()) {
						continue
					}
					var data []byte
					if err := s.host.Call(ctx, s.link, p.Node, g, "screen.preview", nil, &data); err != nil {
						return nil, err
					}
					if s.mobileTargets()[target.ID].peer != target.peer || len(data) == 0 {
						return nil, c.ErrDenied
					}
					return data, nil
				}
			}
		}
		return nil, c.ErrDenied
	}
	b, _ := json.Marshal(q)
	result, err := s.callDesk(ctx, target.peer, deskRequest{Action: "mobile.studio", Data: b})
	if err != nil {
		return nil, err
	}
	if s.mobileTargets()[target.ID].peer != target.peer {
		return nil, c.ErrDenied
	}
	return result, nil
}
func (s *station) serveMobile(ctx context.Context, actor string, q mobileRequest) (any, error) {
	q.Text = strings.TrimSpace(q.Text)
	if !q.readOnly() && (q.Key == "" || len(q.Key) > 96 || len(q.Text) > 16000) {
		return nil, c.ErrInvalid
	}
	if len(q.File) > 512<<10 || q.Name != "" && (!chatFilename(q.Name) || len(q.File) == 0) || len(q.File) > 0 && q.Name == "" {
		return nil, c.ErrInvalid
	}
	switch q.Action {
	case "collaboration":
		if q.Kind != "accept" && q.Kind != "decline" {
			return nil, c.ErrInvalid
		}
		s.coop.Lock()
		id := ""
		for _, j := range s.coop.state.Jobs {
			if j.Phase == "invited" && j.Index >= 0 && mobileRef("coop", j.Spec.ID, fmt.Sprint(j.Spec.Round)) == q.ID {
				id = j.Spec.ID
				break
			}
		}
		s.coop.Unlock()
		if id == "" {
			return nil, c.ErrNotFound
		}
		return s.coopAction(ctx, request{Op: "coop." + q.Kind, ID: id})
	case "document":
		if q.Name == "" {
			return nil, c.ErrInvalid
		}
		_, err := s.engine.SubmitDeviceDocument(actor, rhyax.DeviceInput{Key: q.Key, Text: q.Text}, q.Name, q.File)
		return true, err
	case "panel":
		return s.mobilePanel(actor, q.Kind)
	case "history", "direct", "attachment":
		return s.mobileThread(ctx, actor, q)
	case "file":
		return s.serveDesk(ctx, actor, deskRequest{Action: "file", ID: q.ID})
	case "result":
		detail, err := s.engine.RunDetail(q.ID)
		if err != nil {
			return nil, err
		}
		return map[string]string{"title": mobileText(detail.Title, 180), "body": mobileText(detail.Body, 12000)}, nil
	case "method", "adopt":
		for _, m := range s.deskIndex().Methods {
			if mobileRef(m.Source, m.ID, m.Version) != q.ID {
				continue
			}
			op := "methods.preview"
			if q.Action == "adopt" {
				op = "methods.adopt"
			}
			data, _ := json.Marshal(map[string]string{"version": m.Version})
			return s.methodAction(ctx, request{Op: op, ID: m.ID, Peer: m.Source, Payload: data})
		}
		return nil, c.ErrNotFound
	case "start":
		if s.link == nil || q.Text == "" {
			return nil, c.ErrInvalid
		}
		in := planInput{Goal: q.Text, Discover: true}
		switch q.Kind {
		case "plan":
		case "swarm":
			in.Swarm = true
			for _, p := range s.link.localPeers().Peers {
				if mobileRef(p.Node) == q.Peer {
					in.Entry = p.Node
					in.Peers = []string{p.Node}
					break
				}
			}
			if in.Entry == "" {
				return nil, c.ErrDenied
			}
		default:
			return nil, c.ErrInvalid
		}
		id, err := s.routePlan(ctx, in, q.Key)
		if err != nil {
			return nil, err
		}
		owner := s.planOwner(id)
		if owner == "" {
			owner = s.host.Node
		}
		return map[string]string{"id": mobileRef("plan", id), "owner": mobileRef(owner)}, nil
	case "edit", "pause", "resume", "stop":
		return s.mobileChange(ctx, actor, q)
	}
	return nil, c.ErrUnsupported
}
func (s *station) mobileChange(ctx context.Context, actor string, q mobileRequest) (any, error) {
	if q.Action == "edit" {
		for _, f := range s.engine.Flows() {
			if mobileRef("flow", f.TaskID) != q.ID {
				continue
			}
			for _, e := range f.Steps {
				if mobileRef("step", e.StepID) != q.Step || mobileRef("attempt", e.AttemptID) != q.Attempt {
					continue
				}
				data, _ := json.Marshal(q.Text)
				_, err := s.host.Store.Commit(ctx, s.host.OwnerFor(f.TaskID), c.Intent{TaskID: f.TaskID, ExpectedRevision: q.Revision, PlanVersion: f.PlanVersion, StepID: e.StepID, AttemptID: e.AttemptID, OperationID: q.Key, Kind: q.Kind, Data: data})
				return true, err
			}
		}
	}
	for _, p := range s.plans.list() {
		if mobileRef("plan", p.ID) != q.ID || p.Parent != "" || p.Revision != q.Revision {
			continue
		}
		req := deskRequest{ID: p.ID, Action: q.Action + "Plan"}
		if q.Action == "edit" {
			for _, step := range p.Steps {
				if mobileRef("step", step.ID) != q.Step {
					continue
				}
				e := bridge.PlanEdit{ID: q.Key, Revision: q.Revision, Step: step.ID, Kind: q.Kind, Text: q.Text}
				if a := p.Targets[step.ID]; a != "" && q.Kind == "guide" {
					if q.Attempt != mobileRef("attempt", a) {
						return nil, c.ErrConflict
					}
					e.Attempt = a
				}
				req.Data, _ = json.Marshal(e)
			}
			if req.Data == nil {
				return nil, c.ErrInvalid
			}
		}
		return s.servePlan(ctx, actor, req)
	}
	return nil, c.ErrConflict
}

func mobileName(name string) string {
	return mobileText(path.Base(strings.ReplaceAll(name, "\\", "/")), 110)
}

func mobileProfile(r c.Resources) map[string]any {
	var devices []map[string]any
	for _, d := range r.Devices {
		devices = append(devices, map[string]any{"ref": mobileRef(d.Ref), "kind": mobileText(d.Kind, 48), "source": mobileText(d.Source, 64), "unit": mobileText(d.Unit, 20), "online": d.Online, "busy": d.Busy, "viewOnly": d.ViewOnly, "checkedAt": d.CheckedAt})
	}
	return map[string]any{"node": mobileRef(r.Node), "displayName": mobileText(r.DisplayName, 64), "role": mobileText(r.Role, 72), "description": mobileText(r.Description, 200), "os": r.OS, "arch": r.Arch, "cpu": r.CPU, "slots": r.Slots, "tools": r.Tools, "tags": r.Tags, "devices": devices}
}

func (s *station) mobilePanel(actor, kind string) (any, error) {
	out := map[string]any{}
	switch kind {
	case "devices", "memory":
		local := s.host.Node
		index := s.deskIndex()
		out["local"] = mobileRef(local)
		out["leader"] = mobileRef(index.Choice.Node)
		out["profile"] = mobileProfile(s.localResources())
		var peers []map[string]any
		if s.link != nil {
			canChat := actor == local || s.chatAllowed(actor)
			for _, p := range s.link.localPeers().Peers {
				id := mobileRef(p.Node)
				card := map[string]any{"node": id, "displayName": "设备 " + id[:5]}
				for _, g := range p.Shares {
					if g.Profile != nil && g.Expires.After(time.Now()) && g.Peer == local {
						card = mobileProfile(*g.Profile)
						break
					}
				}
				if card["displayName"] == "" {
					card["displayName"] = "设备 " + id[:5]
				}
				epoch, _ := s.chatPeer(p.Node, true)
				peers = append(peers, map[string]any{"node": id, "subject": "子网 " + mobileRef(p.Subject)[:5], "own": p.Subject == s.host.Owner, "online": p.Online, "connected": p.Connected, "route": p.Route, "profile": card, "direct": canChat && epoch != ""})
			}
		}
		slices.SortFunc(peers, func(a, b map[string]any) int { return strings.Compare(a["node"].(string), b["node"].(string)) })
		out["peers"] = peers
		if kind == "memory" {
			var list []map[string]any
			for _, m := range index.Methods {
				adopted := []string{}
				for _, n := range m.AdoptedBy {
					adopted = append(adopted, mobileRef(n))
				}
				if m.Adopted {
					adopted = append(adopted, mobileRef(local))
				}
				id := mobileRef(m.Source, m.ID, m.Version)
				list = append(list, map[string]any{"id": id, "method": id, "summary": mobileText(m.Title, 120), "adoptedBy": adopted, "source": mobileRef(m.Source), "adopted": m.Adopted, "uses": m.Uses, "expiresAt": m.ExpiresAt})
			}
			for _, k := range index.Knowledge {
				adopted := []string{}
				if k.Source != local {
					adopted = append(adopted, mobileRef(local))
				}
				list = append(list, map[string]any{"id": mobileRef(k.ID, k.Source), "summary": mobileText(k.Summary, 160), "source": mobileRef(k.Source), "adoptedBy": adopted, "route": true, "lastUsed": k.LastUsed, "expiresAt": k.ExpiresAt})
			}
			out["knowledge"] = list
		}
	case "abilities":
		out["profile"] = mobileProfile(s.localResources())
		var entries []map[string]any
		for _, v := range s.services() {
			entries = append(entries, map[string]any{"name": mobileText(v.ID, 80), "kind": "MCP", "online": v.Online, "disabled": v.Paused})
		}
		for _, it := range s.skillList().(map[string]any)["items"].([]map[string]any) {
			entries = append(entries, map[string]any{"name": mobileText(fmt.Sprint(it["id"]), 80), "kind": "技能", "online": it["disabled"] != true, "disabled": it["disabled"] == true, "description": mobileText(fmt.Sprint(it["description"]), 160)})
		}
		out["items"] = entries
	case "results":
		var v struct{ Deliveries []rhyax.Delivery }
		if err := json.Unmarshal(s.engine.Console(), &v); err != nil {
			return nil, err
		}
		var files []map[string]any
		for _, f := range v.Deliveries[max(0, len(v.Deliveries)-50):] {
			files = append(files, map[string]any{"id": f.ID, "name": mobileName(f.Path), "at": f.At})
		}
		slices.Reverse(files)
		out["files"] = files
	case "transfers":
		items := s.transfers.list()
		for i := range items {
			items[i].Name = mobileName(items[i].Name)
			items[i].Peer = mobileRef(items[i].Peer)
		}
		out["items"] = items
	case "schedule":
		v, err := s.serveDesk(context.Background(), actor, deskRequest{Action: "schedule"})
		if err != nil {
			return nil, err
		}
		out["timers"] = v
		for _, g := range s.host.List(actor) {
			if g.Kind == "screen" && g.Peer == actor && g.Expires.After(time.Now()) {
				out["screen"] = true
			}
		}
	default:
		return nil, c.ErrInvalid
	}
	return out, nil
}

func (t *chatThread) storeMobileFile(f chatFile, b []byte) error {
	t.stage.Lock()
	defer t.stage.Unlock()
	target := t.blob(f)
	if _, err := os.Stat(target); err == nil {
		return nil
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".phone-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(b)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), target)
}
func (s *station) mobileThread(ctx context.Context, actor string, q mobileRequest) (any, error) {
	direct := q.Kind == "direct"
	if s.link == nil || (!direct && q.Kind != "nodes") || direct && actor != s.host.Node && !s.chatAllowed(actor) {
		return nil, c.ErrDenied
	}
	for _, p := range s.link.localPeers().Peers {
		if mobileRef(p.Node) != q.Peer {
			continue
		}
		epoch, _ := s.chatPeer(p.Node, direct)
		t, err := s.chatRoom(p.Node, epoch, direct)
		if err != nil {
			return nil, err
		}
		if q.Action == "direct" {
			if !direct || q.ID != mobileRef(epoch) {
				return nil, c.ErrDenied
			}
			m := chatMessage{ID: mobileRef(q.Key), Text: q.Text}
			if len(q.File) > 0 {
				f := chatFile{ID: m.ID + ".0", Name: q.Name, Bytes: int64(len(q.File)), Digest: fmt.Sprintf("%x", sha256.Sum256(q.File))}
				m.Attachments = []chatFile{f}
				if !validMessage(m) {
					return nil, c.ErrInvalid
				}
				if err := t.storeMobileFile(f, q.File); err != nil {
					return nil, err
				}
			}
			if !validMessage(m) {
				return nil, c.ErrInvalid
			}
			return true, s.chat.append(t, chatEntry{chatMessage: m, Mine: true, From: s.host.Owner})
		}
		history, err := t.page(!direct, 0)
		if err != nil {
			return nil, err
		}
		items := history.Items
		for i := range items {
			msg := &items[i]
			msg.Text = mobileText(msg.Text, 2200)
			msg.From = ""
			msg.Task = mobileText(msg.Task, 60)
			for j, f := range msg.Attachments {
				ref := mobileRef(epoch, f.ID, fmt.Sprint(msg.Mine))
				if direct && q.Action == "attachment" && q.ID == ref && f.Bytes <= 512<<10 {
					file, err := s.fetchChat(ctx, t, f, msg.Mine)
					if err != nil {
						return nil, err
					}
					if _, err = s.chatRoom(t.peer, epoch, true); err != nil || actor != s.host.Node && !s.chatAllowed(actor) {
						return nil, c.ErrDenied
					}
					return os.ReadFile(file)
				}
				msg.Attachments[j] = chatFile{ID: ref, Name: mobileName(f.Name), Bytes: f.Bytes}
			}
		}
		if q.Action == "history" {
			return map[string]any{"items": items, "epoch": mobileRef(epoch)}, nil
		}
	}
	return nil, c.ErrDenied
}
