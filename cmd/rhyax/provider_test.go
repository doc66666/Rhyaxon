package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestProviderSettingsPrivate(t *testing.T) {
	addr := "127.0.0.1:4567"
	p := &localProvider{active: providerConfig{Key: "should-never-appear"}}
	h := localOnly(addr, p.handler(nil, addr, http.NotFoundHandler()))
	for _, x := range []struct {
		origin, header string
		code           int
	}{
		{"http://" + addr, "settings", 200}, {"http://" + addr, "", 403}, {"", "settings", 403}, {"https://example.org", "settings", 403},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "http://"+addr+"/api/local-model", strings.NewReader(`{"action":"status"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", x.origin)
		r.Header.Set("X-Rhyaxon-Local", x.header)
		h.ServeHTTP(w, r)
		if w.Code != x.code || strings.Contains(w.Body.String(), p.active.Key) {
			t.Fatal("settings exposure or status mismatch", w.Code)
		}
	}
}

func TestProviderKeyReuse(t *testing.T) {
	const key = "test-secret-credential"
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("unexpected target or missing credentials")
		}
		w.Write([]byte(`{"data":[{"id":"demo"},{"id":"new"}]}`))
	}))
	defer src.Close()
	dst := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("contacted another service") }))
	defer dst.Close()
	e, err := rhyax.New("", offline{})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	p := &localProvider{path: filepath.Join(t.TempDir(), "settings.provider")}
	const addr = "127.0.0.1:4567"
	type status struct {
		Config providerConfig
		KeyRef string
		Saved  bool
	}
	request := func(action string, q providerConfig, ref string, save bool, want int) status {
		t.Helper()
		raw, err := json.Marshal(struct {
			providerConfig
			Action, KeyRef string
			Save           bool
		}{q, action, ref, save})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://"+addr+"/api/local-model", bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://"+addr)
		r.Header.Set("X-Rhyaxon-Local", "settings")
		w := httptest.NewRecorder()
		p.handler(e, addr, http.NotFoundHandler()).ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), key) {
			t.Fatal(action, "unexpected response or credential exposure", w.Code)
		}
		var result status
		if want == 200 && (json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Config.Key != "" || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatal("invalid settings metadata")
		}
		return result
	}
	cfg := providerConfig{Base: src.URL + "/v1", Name: "demo", Key: key, Protocol: "chat"}
	first := request("apply", cfg, "", false, 200)
	s := request("status", providerConfig{}, "", false, 200)
	if s.KeyRef == "" || s.KeyRef != first.KeyRef || s.Saved || s.Config != cfg.display() {
		t.Fatal("session key not reflected in status")
	}
	if _, err := os.Stat(p.path); !os.IsNotExist(err) {
		t.Fatal("session-only settings written to disk")
	}
	request("check", s.Config, s.KeyRef, false, 200)
	for _, action := range []string{"check", "apply"} {
		for _, base := range []string{dst.URL + "/v1", src.URL + "/v2"} {
			other := s.Config
			other.Base = base
			request(action, other, s.KeyRef, false, 400)
		}
		request(action, cfg, s.KeyRef, false, 400)
	}
	q := s.Config
	q.Name, q.Effort, q.Worker = "new", "high", "demo"
	updated := request("apply", q, s.KeyRef, canSaveProvider, 200)
	if updated.Config != q || updated.KeyRef == "" || updated.Saved != canSaveProvider {
		t.Fatal("could not edit non-secret settings")
	}
	request("check", q, s.KeyRef, false, 400)
	if canSaveProvider {
		p = &localProvider{path: p.path}
		if _, err := p.restore(); err != nil {
			t.Fatal(err)
		}
		restored := request("status", providerConfig{}, "", false, 200)
		if !restored.Saved || restored.Config != q || restored.KeyRef == "" || restored.KeyRef == updated.KeyRef {
			t.Fatal("saved configuration missing or stale reference after restore")
		}
		updated = restored
	}
	request("check", q, updated.KeyRef, false, 200)
	cleared := request("clear", providerConfig{}, "", false, 200)
	if cleared.KeyRef != "" || p.key != "" || cleared.Saved {
		t.Fatal("clear retained key")
	}
	request("check", q, updated.KeyRef, false, 400)
}

func TestProviderCatalogDoesNotFollowRedirects(t *testing.T) {
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("redirect followed") }))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/models" {
			t.Error("unexpected provider request")
		}
		http.Redirect(w, r, dst.URL, 307)
	}))
	defer src.Close()
	q := providerConfig{Base: src.URL, Name: "demo", Key: "fixture", Protocol: "chat"}
	if _, err := q.check(context.Background()); err == nil {
		t.Fatal("unexpected catalog success")
	}
	if _, err := q.model(); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{"http://example.org", "https://example.org/api?key=bad", "https://example.org/v1/responses", "https://user:pass@example.org"} {
		q.Base = base
		if _, err := q.model(); err == nil {
			t.Fatal("accepted ambiguous endpoint")
		}
	}
	b, _ := json.Marshal(q.display())
	if strings.Contains(string(b), "fixture") {
		t.Error("secret in metadata")
	}
}
