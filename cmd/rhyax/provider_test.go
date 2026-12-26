package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
