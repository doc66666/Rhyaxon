//go:build mesh

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestMobileGatewayNotAnExecutor(t *testing.T) {
	n := enrolledStation(t, freshID("u-")+"/"+freshID("d-"), gatewayModel{})
	if n.localResources().Slots != 0 || n.engine.FreeSlots() != 0 {
		t.Fatal("a network-only gateway advertised execution capacity")
	}
}

func TestMobileCollaboration(t *testing.T) {
	j := &coopJob{Spec: coopSpec{Project: true, Goal: "生成汇总表", Parties: make([]coopParty, 2)}, Phase: "running",
		Reports: []coopReport{{State: "done"}, {State: "left"}}}
	row := mobileCollaboration(j)
	if row.Phase != "待选接手方" || row.Done != 1 || row.Total != 2 {
		t.Fatalf("unexpected handoff progress %#v", row)
	}
	j.Paused = true
	if mobileCollaboration(j).Phase != "已暂停" {
		t.Fatal("ignored pause")
	}
	j.Phase = "done"
	j.Answer = "报表已生成"
	if row = mobileCollaboration(j); row.Phase != "已完成" || row.Answer != j.Answer || row.Total != 0 {
		t.Fatalf("outdated progress %#v", row)
	}
	for phase, want := range map[string]string{"invited": "请在电脑确认", "hung": "已挂起", "asking": "等待各方同意", "left": "已退出"} {
		if mobilePhase(phase, false) != want {
			t.Fatalf("%s not reflected in mobile view", phase)
		}
	}
}

func TestMobileGateway(t *testing.T) {
	owner := freshID("u-") + "/"
	var calls atomic.Int32
	laptop := enrolledStation(t, owner+freshID("d-"), modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		calls.Add(1)
		return "已收到，回复测试正常。", nil
	}))
	server := enrolledStation(t, owner+freshID("d-"), gatewayModel{})
	ungranted := enrolledStation(t, owner+freshID("d-"), offline{})
	deskPair(t, server, laptop)
	pairForProfile(t, server, ungranted)
	m := &mobileHub{gateway: true, listen: "127.0.0.1:0"}
	m.station.Store(server)
	mustPlan(t, m.start())
	defer m.close()
	root, _ := x509.ParseCertificate(m.server.TLSConfig.Certificates[0].Certificate[0])
	roots := x509.NewCertPool()
	roots.AddCert(root)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 12 * time.Second}
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		localOnly(r.Host, m.local(http.NotFoundHandler(), r.Host)).ServeHTTP(w, r)
	}))
	defer admin.Close()
	post := func(url, origin, token string, payload any, want int) []byte {
		t.Helper()
		r, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(deskJSON(payload)))
		mustPlan(t, err)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := client.Do(r)
		mustPlan(t, err)
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		mustPlan(t, err)
		if res.StatusCode != want {
			t.Fatalf("%s got %d want %d", url, res.StatusCode, want)
		}
		return b
	}
	ownerCall := func(payload any, want int) []byte {
		t.Helper()
		return post(admin.URL+"/api/mobile-admin", admin.URL, "", payload, want)
	}
	phone := func(token string, payload any, want int) []byte {
		t.Helper()
		return post(m.url+"/api/mobile", m.url, token, payload, want)
	}
	var initial struct{ Devices map[string]mobileTarget }
	mustPlan(t, json.Unmarshal(ownerCall(map[string]string{"action": "status"}, 200), &initial))
	if len(initial.Devices) != 2 || initial.Devices["local"].ID != "" {
		t.Fatal("missing owner device or gateway exposed")
	}
	var id string
	for key := range initial.Devices {
		if server.mobileTargets()[key].peer == laptop.host.Node {
			id = key
		}
	}
	if id == "" {
		t.Fatal("laptop missing")
	}
	control := map[string]string{"action": "status", "device": id}
	phone("", control, 401)
	ownerCall(map[string]any{"action": "invite", "name": "手机", "devices": []string{"local"}}, 409)
	post(m.url+"/api/mobile", "https://other.invalid", "", control, 403)
	for _, path := range []string{"/api/mobile-admin", "/api/command", "/api/state", "/api/station", "/mobile"} {
		post(m.url+path, m.url, "", control, 404)
	}
	join := func(write, studio bool) (string, string) {
		var out struct {
			Code   string
			Invite mobileGrant
		}
		mustPlan(t, json.Unmarshal(ownerCall(map[string]any{"action": "invite", "name": "手机", "devices": []string{id}, "write": write, "studio": studio}, 200), &out))
		if len(out.Code) != 12 {
			t.Fatal("no code")
		}
		q := map[string]string{"action": "pair", "code": out.Code}
		var pair struct{ Token string }
		mustPlan(t, json.Unmarshal(phone("", q, 200), &pair))
		var second struct{ Token string }
		mustPlan(t, json.Unmarshal(phone("", q, 200), &second))
		if pair.Token == "" || second.Token == "" || second.Token == pair.Token || time.Until(time.Unix(out.Invite.Until, 0)) < 23*time.Hour {
			t.Fatal("missing independent credentials or short lifetime")
		}
		m.mu.Lock()
		firstID := m.sessions[phoneDigest(pair.Token)].ID
		nextID := m.sessions[phoneDigest(second.Token)].ID
		m.mu.Unlock()
		if firstID == nextID {
			t.Fatal("shared session ID")
		}
		ownerCall(map[string]string{"action": "revoke", "id": nextID}, 200)
		phone(second.Token, control, 401)
		phone(pair.Token, control, 200)
		ownerCall(map[string]string{"action": "cancel"}, 200)
		phone("", q, 401)
		return pair.Token, firstID
	}
	reader, readerID := join(false, false)
	writer, _ := join(true, false)
	studio, _ := join(false, true)
	panel := map[string]string{"action": "panel", "device": id, "kind": "devices"}
	phone(writer, panel, 403)
	phone(studio, map[string]string{"action": "start", "device": id, "kind": "plan", "text": "只读不能派工", "key": strings.Repeat("f", 32)}, 403)
	phone(studio, map[string]string{"action": "adopt", "device": id}, 403)
	for _, kind := range []string{"devices", "schedule", "memory", "abilities", "results", "transfers"} {
		panel["kind"] = kind
		raw := string(phone(studio, panel, 200))
		if !strings.Contains(raw, `"result"`) || strings.Contains(raw, owner) || strings.Contains(raw, "fingerprint") {
			t.Fatal("invalid phone panel", kind)
		}
	}
	if !strings.Contains(string(phone(studio, control, 200)), `"view":{"studio":true`) {
		t.Fatal("missing extended projection")
	}
	phone(studio, map[string]string{"action": "panel", "device": id, "kind": "admin"}, 409)
	send := map[string]string{"action": "send", "device": id, "text": "你好", "key": strings.Repeat("a", 32)}
	phone(reader, send, 403)
	phone(writer, map[string]string{"action": "send", "op": "approve"}, 400)
	phone(writer, send, 200)
	phone(writer, send, 200)
	deskWait(t, "mobile reply", func() bool {
		result := string(phone(reader, control, 200))
		for _, private := range []string{"workspace", "preferences", "approval", owner, laptop.host.Node, reader, writer} {
			if strings.Contains(result, private) {
				t.Fatal("private field exposed")
			}
		}
		return strings.Contains(result, "回复测试正常")
	})
	if calls.Load() != 1 {
		t.Fatalf("duplicate submission %d", calls.Load())
	}
	ownerCall(map[string]string{"action": "revoke", "id": readerID}, 200)
	phone(reader, control, 401)
	phone(writer, control, 200)
	mustPlan(t, laptop.grantDesk(server.host.Node, false))
	if !strings.Contains(string(phone(writer, control, 200)), "unavailable") {
		t.Fatal("revoked remote view disclosed")
	}
	mustPlan(t, server.grantDesk(laptop.host.Node, false))
	phone(writer, send, 403)
	phone(writer, map[string]string{"action": "logout"}, 200)
	phone(writer, control, 401)
}
