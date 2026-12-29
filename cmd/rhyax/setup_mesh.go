//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	clientassets "github.com/doc66666/Rhyaxon"
	"github.com/doc66666/Rhyaxon/internal/mesh"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// The invitation and the station are separate. A failed connection or a
// restart must never turn a partially paired identity into a ready desktop.
type networkState struct {
	Profile    string   `json:",omitempty"`
	LastChange string   `json:",omitempty"`
	Outboxes   []string `json:",omitempty"`

	Network, Mode, JoinCode, Offer, OfferID string
	Expires                                 time.Time
	Done                                    bool
	Draft                                   profileDraft
}
type networkWizard struct {
	root             string
	state            networkState
	b                *stationBoot
	engine           *rhyax.Engine
	provider         *localProvider
	hub              *mobileHub
	addr, file, path string
}
type setupRequest struct {
	Op, Address, Code, Name, Hint string
	Device, Peer, Pin             string
	Draft                         profileDraft
}

func setupNetwork(b *stationBoot, e *rhyax.Engine, p *localProvider, m *mobileHub, addr, file string) (func(http.Handler) http.Handler, error) {
	a := &networkWizard{root: b.dir, b: b, engine: e, provider: p, hub: m, addr: addr, file: file, path: filepath.Join(b.dir, "setup.json")}
	data, err := os.ReadFile(a.path)
	if err == nil {
		if err = decodeLocal(data, &a.state); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if a.state.Profile != "" {
		if !validProfileDir(a.state.Profile) {
			return nil, errors.New("本机网络档案无效")
		}
		b.dir = filepath.Join(a.root, "profiles", a.state.Profile)
	}
	id, err := savedStation(b.dir)
	if err != nil {
		return nil, err
	}
	if id == "" && a.state.Done {
		return nil, errors.New("网络档案缺少设备身份，请恢复原有配置")
	}
	if id != "" && a.state.Mode == "" {
		a.state.Mode = "upgrade"
	}
	if a.state.Done && a.configured() {
		if err = b.start(id); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.shutdown = cancel
	go a.membershipLoop(ctx)
	return a.wrap, nil
}
func (a *networkWizard) configured() bool {
	a.provider.mu.Lock()
	defer a.provider.mu.Unlock()
	return a.provider.active.Name != "" && mesh.LighthouseAddress(a.file) != ""
}
func (a *networkWizard) save(st networkState) error {
	f, err := os.CreateTemp(a.root, ".setup-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(st)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), a.path)
	}
	if err == nil {
		a.state = st
	}
	return err
}
func (a *networkWizard) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		w.Header().Set("Cache-Control", "no-store")
		if path == "/api/setup" {
			if r.Method != "POST" || r.Header.Get("Origin") != "http://"+a.addr || r.Header.Get("X-Rhyaxon-Local") != "settings" || strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
				http.Error(w, "请从本机设置操作", 403)
				return
			}
			var q setupRequest
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
			dec.DisallowUnknownFields()
			if dec.Decode(&q) != nil {
				http.Error(w, "请检查输入", 400)
				return
			}
			a.b.mu.Lock()
			defer a.b.mu.Unlock()
			if a.b.closed {
				http.Error(w, "已退出", 503)
				return
			}
			status, err := a.do(r.Context(), q)
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(status)
			return
		}
		a.b.mu.Lock()
		ready := a.state.Done && a.b.running != nil
		a.b.mu.Unlock()
		if ready && path != "/setup" && path != "/setup.js" && path != "/setup.css" && path != "/beacons.svg" && path != "/noto-sans-sc.woff2" && a.configured() {
			next.ServeHTTP(w, r)
			return
		}
		if path == "/api/flows" || path == "/api/station" && r.Method == "POST" {
			w.Header().Set("X-Rhyaxon-Setup", "required")
			http.Error(w, "网络成员状态已变化", 409)
			return
		}
		if r.Method == "GET" {
			if path == "/api/console/status" {
				respond(w, consoleStatus{Setup: true}, nil)
				return
			}
			file := map[string]string{"/": "web/setup.html", "/setup": "web/setup.html", "/setup.css": "web/setup.css", "/setup.js": "web/dist/setup.js", "/noto-sans-sc.woff2": "assets/noto-sans-sc.woff2", "/beacons.svg": "assets/beacons.svg"}[path]
			if file != "" {
				http.ServeFileFS(w, r, clientassets.Files, file)
				return
			}
		}
		http.NotFound(w, r)
	})
}
func (a *networkWizard) start(raw []byte) error {
	if a.b.running != nil {
		return nil
	}
	mode := "create"
	if len(raw) > 0 {
		mode = "join"
	}
	id, err := enrollIdentity(a.b.dir, mode, raw)
	if err != nil {
		return err
	}
	return a.b.start(id)
}

func (a *networkWizard) publish(ctx context.Context) error {
	st := a.state
	l := a.hub.station.Load().link.(*meshLink)
	inv, err := l.OwnInvitation()
	if err != nil {
		return errors.New("设备尚未接入灯塔，请稍后重试")
	}
	code, err := mesh.PublishNetwork(ctx, a.file, st.Network, *inv)
	if err != nil {
		l.CancelOwnInvitation(inv.ID)
		return err
	}
	if err = l.SaveNetworkOffer(inv.ID); err != nil {
		l.CancelOwnInvitation(inv.ID)
		_ = mesh.CancelNetwork(ctx, a.file, code)
		return err
	}
	old := st.Offer
	st.Offer, st.OfferID, st.Expires = code, inv.ID, inv.ExpiresAt
	if err = a.save(st); err != nil {
		l.CancelOwnInvitation(inv.ID)
		_ = mesh.CancelNetwork(ctx, a.file, code)
		return err
	}
	if old != "" {
		_ = mesh.CancelNetwork(ctx, a.file, old)
	}
	return nil
}
func (a *networkWizard) do(ctx context.Context, q setupRequest) (any, error) {
	st := a.state
	invalid := errors.New("这一步已变化，请刷新后继续")
	q.Name = strings.TrimSpace(q.Name)
	q.Code = strings.TrimSpace(q.Code)
	if q.Op == "leave" || q.Op == "switch" || q.Op == "remove" || q.Op == "replaceLight" {
		if err := a.changeNetwork(ctx, q); err != nil {
			return nil, err
		}
		st = a.state
		q.Op = "status"
	}
	if q.Op == "register" {
		if mesh.LighthouseAddress(a.file) != "" {
			return nil, invalid
		}
		if err := mesh.RegisterLighthouse(ctx, a.file, q.Address, q.Code); err != nil {
			return nil, err
		}
	}
	configured := a.configured()
	if !configured && q.Op != "status" && q.Op != "register" {
		return nil, errors.New("请先接入灯塔并配置模型 API")
	}
	if configured && a.b.running == nil && (st.Done || st.Mode == "create") {
		if err := a.start(nil); err != nil {
			return nil, err
		}
	}
	switch q.Op {
	case "status", "register":
	case "check":
		if err := mesh.CheckLighthouse(ctx, a.file); err != nil {
			return nil, err
		}
	case "create":
		if st.Done || (st.Mode != "" && st.Mode != "upgrade") {
			return nil, invalid
		}
		if q.Name == "" || !validCardText(q.Name, "", "") {
			return nil, errors.New("请为子网取一个 48 字以内的名称")
		}
		st.Network, st.Mode = q.Name, "create"
		if err := a.save(st); err != nil {
			return nil, err
		}
		if err := a.start(nil); err != nil {
			return nil, err
		}
		if err := a.publish(ctx); err != nil {
			return nil, err
		}
	case "join":
		if st.Done || (st.Mode != "" && st.Mode != "join") {
			return nil, invalid
		}
		v, err := mesh.ReadNetwork(ctx, a.file, q.Code, false)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(v.Invite)
		if _, err = enrollIdentity(a.b.dir, "join", raw); err != nil {
			return nil, errors.New("邀请码不属于当前设备的子网")
		}
		if v.Network == "" || !validCardText(v.Network, "", "") {
			return nil, invalid
		}
		if st.JoinCode != q.Code {
			st.Draft = profileDraft{}
		}
		st.Network, st.Mode, st.JoinCode, st.Expires = v.Network, "join", q.Code, v.Invite.ExpiresAt
		if err := a.save(st); err != nil {
			return nil, err
		}
	case "back":
		if st.Mode != "join" || st.Done || a.b.running != nil || q.Device != "" && q.Device != st.Profile {
			return nil, invalid
		}
		// A previous claim may already have persisted a partial identity.
		// Never reuse it for the next, possibly unrelated subnet.
		next := networkState{Profile: freshID(""), Outboxes: st.Outboxes}
		dir := filepath.Join(a.root, "profiles", next.Profile)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		if err := a.save(next); err != nil {
			return nil, err
		}
		a.b.dir = dir
	case "renew", "revoke":
		if a.b.running == nil || (!st.Done && st.Mode != "create") {
			return nil, invalid
		}
		if q.Op == "renew" {
			if err := a.publish(ctx); err != nil {
				return nil, err
			}
		} else if st.Offer != "" {
			l := a.hub.station.Load().link.(*meshLink)
			if l.OwnInvitationPending(st.OfferID) && !l.CancelOwnInvitation(st.OfferID) {
				return nil, errors.New("未能撤销邀请")
			}
			_ = mesh.CancelNetwork(ctx, a.file, st.Offer)
			st.Offer, st.OfferID = "", ""
			if err := a.save(st); err != nil {
				return nil, err
			}
		}
	case "scan", "finish", "retry":
		if st.Done || st.Network == "" || (st.Mode != "create" && st.Mode != "join") {
			return nil, invalid
		}
		var raw []byte
		if q.Op == "retry" {
			q.Draft = st.Draft
		}
		q.Draft.Version = 0
		q.Draft.Tools = nil
		if q.Draft.normalize() != nil {
			return nil, errors.New("请检查设备名称、职责和能力标签")
		}

		if q.Op == "scan" {
			if !validCardText("", "", q.Hint) {
				return nil, errors.New("设备用途请控制在 240 字以内")
			}
			hints := profileHints{Description: q.Hint, Tools: discoverTools()}
			resources := c.Resources{OS: runtime.GOOS, Arch: runtime.GOARCH, CPU: runtime.NumCPU()}
			if s := a.hub.station.Load(); s != nil {
				resources = s.localResources()
			}
			result, err := (&station{engine: a.engine}).inferProfile(ctx, hints, profileFacts(resources, hints))
			if err != nil {
				return nil, errors.New("模型未返回可用的档案。可以检查 API 后重新生成，或直接编辑下方内容")
			}
			return result, nil
		}
		if q.Draft.Role == "" || q.Draft.Description == "" || len(q.Draft.Tags) == 0 {
			return nil, errors.New("请补充设备职责、简介和能力标签")
		}
		if st.Mode == "join" {
			v, err := mesh.ReadNetwork(ctx, a.file, st.JoinCode, true)
			if err != nil {
				return nil, err
			}
			raw, _ = json.Marshal(v.Invite)
			if _, err = enrollIdentity(a.b.dir, "join", raw); err != nil {
				return nil, invalid
			}
		}
		st.Draft = q.Draft
		if err := a.save(st); err != nil {
			return nil, err
		}
		if err := a.start(raw); err != nil {
			return nil, err
		}
		s := a.hub.station.Load()
		r := s.reviewCard()
		q.Draft.Version = r.Draft.Version
		q.Draft.Tools = r.Found
		if q.Op != "retry" || r.Draft.Name != q.Draft.Name || r.Draft.Version == 0 {
			if err := s.saveCard(q.Draft, r.Scan); err != nil {
				return nil, errors.New("设备档案未能保存，请检查名称和能力标签")
			}
		}
		if st.Mode == "join" {
			l := s.link.(*meshLink)
			acc, err := s.pairStation(request{Op: "accept", Payload: raw})
			if err != nil {
				return nil, errors.New("无法验证子网邀请，请检查邀请是否有效")
			}
			if !l.returnEnrollment(ctx, raw, acc) {
				return map[string]any{"waiting": true}, nil
			}
		}
		st.Done, st.JoinCode, st.LastChange = true, "", ""
		st.Draft = profileDraft{}
		if err := a.save(st); err != nil {
			return nil, err
		}
	default:
		return nil, invalid
	}
	st = a.state
	address := mesh.LighthouseAddress(a.file)
	result := map[string]any{"address": address, "configured": configured, "done": st.Done, "network": st.Network, "mode": st.Mode, "draft": st.Draft}
	result["lastChange"] = st.LastChange
	result["profile"] = st.Profile
	if st.Mode == "join" && !st.Done {
		result["pending"] = st.Draft.Name != ""
	}
	if a.b.running != nil {
		s := a.hub.station.Load()
		result["device"] = s.reviewCard().Draft.Name
		result["node"] = s.host.Node
		if st.Done {
			a.manageStatus(s, result)
		}
		if st.Offer != "" && s.link.(*meshLink).OwnInvitationPending(st.OfferID) {
			result["offer"] = st.Offer
			result["expires"] = st.Expires
		}
	}
	return result, nil
}
