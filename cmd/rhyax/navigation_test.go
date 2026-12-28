package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWorkbenchNavigation(t *testing.T) {
	const addr = "127.0.0.1:47861"
	h := localOnly(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		method, path, site, mode, dest, user, origin, host string
		want                                               int
	}{
		{"GET", "/", "cross-site", "navigate", "document", "?1", "", addr, 204},
		{"GET", "/", "same-origin", "navigate", "document", "", "", addr, 204},
		{"GET", "/", "cross-site", "navigate", "document", "", "", addr, 403},
		{"GET", "/", "cross-site", "navigate", "iframe", "?1", "", addr, 403},
		{"GET", "/?test=1", "cross-site", "navigate", "document", "?1", "", addr, 403},
		{"GET", "/api/state", "cross-site", "navigate", "document", "?1", "", addr, 403},
		{"POST", "/", "cross-site", "navigate", "document", "?1", "", addr, 403},
		{"GET", "/", "cross-site", "navigate", "document", "?1", "https://outside.invalid", addr, 403},
		{"GET", "/", "cross-site", "navigate", "document", "?1", "", "localhost:47861", 403},
	} {
		r := httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, nil)
		for field, value := range map[string]string{"Sec-Fetch-Site": tc.site, "Sec-Fetch-Dest": tc.dest, "Sec-Fetch-User": tc.user, "Sec-Fetch-Mode": tc.mode, "Origin": tc.origin} {
			r.Header.Set(field, value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%+v: got %d", tc, w.Code)
		}
	}
}
