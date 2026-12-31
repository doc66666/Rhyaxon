package webtrial

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestDeployment(t *testing.T) {
	f := map[string]string{"public/index.html": "shell", "public/main.js": "fine", "secret.js": "not served"}
	s, err := Deploy(f, Config{Entry: "public/index.html", Mount: "journal"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f["public/main.js"] = "overwritten"
	if err := s.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	for route, want := range map[string]string{"/journal/": "shell", "/journal?term=x": "shell", "/journal/main.js?abc": "fine", "/journal/%2e%2e/secret.js": "", "/journal/secret.js": "", "/journalX/main.js": "", "/main.js": ""} {
		r, e := http.Get(s.Origin + route)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if want != "" && (r.StatusCode != 200 || string(b) != want) || want == "" && r.StatusCode != 404 {
			t.Fatal(route, r.StatusCode, string(b))
		}
	}
}
func TestBrowser(t *testing.T) {
	if os.Getenv("RHYAXON_BROWSER_TEST") == "" {
		t.Skip("requires installed Chromium")
	}
	// Reproduce a freshly provisioned desktop client, not the developer's home.
	home := t.TempDir()
	for _, k := range []string{"USERPROFILE", "LOCALAPPDATA", "APPDATA", "HOME"} {
		t.Setenv(k, home)
	}
	for _, tt := range []struct {
		name, js string
		steps    []string
		want     bool
	}{
		{"real", "document.querySelector('button').onclick=()=>location.hash='news'", []string{"click button", "return location.hash", "reload", "return location.hash==='#news'"}, true},
		{"covered", "document.body.insertAdjacentHTML('beforeend', '<div style=\"position:fixed;inset:0\"></div>')", []string{"click button"}, false},
		{"blocked", "const el=document.createElement('script');el.src='https://example.invalid/never.js';document.head.append(el)", []string{"return document.title"}, false},
		{"missing", "", []string{"return document.title"}, false},
		{"broken", "throw Error('actual failure')", []string{"return 1"}, false},
		{"wrong", "document.title='stale'", []string{"return document.title==='new'"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"index.html": `<!doctype html><title>hello</title><button>open</button><script src="./app.js"></script>`}
			if tt.js != "" {
				files["app.js"] = tt.js
			}
			s, err := Deploy(files, Config{"index.html", "/notes/"})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			r, e := s.Run(t.Context(), Request{Steps: tt.steps, Width: 390})
			t.Log(r.String())
			if e != nil || r.Passed != tt.want || !strings.Contains(r.String(), "/notes/") {
				t.Fatal(e, r.Passed)
			}
		})
	}
}
