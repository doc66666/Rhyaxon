package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

type offline struct{}

func (offline) Name() string                                          { return "stub" }
func (offline) Generate(context.Context, rhyax.Input) (string, error) { return "ok", nil }

func TestLocalConsole(t *testing.T) {
	e, err := rhyax.New("", offline{})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	addr := "127.0.0.1:47831"
	h := handler(e, addr)
	for _, tc := range []struct {
		path, host, origin, content string
		want                        int
	}{
		{"/api/state", addr, "", "", 200},
		{"/api/state", "example.invalid", "", "", 403},
		{"/api/command", addr, "https://example.invalid", "application/json", 403},
		{"/api/command", addr, "", "text/plain", 415},
		{"/api/command", addr, "http://" + addr, "application/json", 200},
		{"/.local/state.json", addr, "", "", 404},
	} {
		method := "GET"
		if tc.content != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "http://"+tc.host+tc.path, strings.NewReader(`{"op":"chat","text":"进度"}`))
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Content-Type", tc.content)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%+v got %d", tc, w.Code)
		}
		if tc.want == http.StatusOK && w.Header().Get("Cache-Control") != "no-store" {
			t.Error("state must not be cached")
		}
	}
}
