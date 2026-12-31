//go:build mesh && client

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestLinuxTerminalTaskLifecycle(t *testing.T) {
	engine, err := rhyax.New("", modelFunc(func(ctx context.Context, _ rhyax.Input) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	h := handler(engine, "localhost")
	client := &localClient{http: &http.Client{Transport: desktopTransport(func(r *http.Request) (*http.Response, error) {
		r.Host = "localhost"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})}}
	var text strings.Builder
	term := terminal{localClient: client, out: &text}
	run := func(args ...string) {
		t.Helper()
		if err := term.execute(args); err != nil {
			t.Fatal(args, err)
		}
	}
	run("send", "后台执行，整理一份详细的部署报告")
	id := strings.TrimSpace(text.String())
	if id == "" {
		t.Fatal("no receipt")
	}
	run("pause", id)
	run("guide", id, "增加 Linux 部署")
	text.Reset()
	run("flow", id)
	if !strings.Contains(text.String(), "paused") {
		t.Fatal(text.String())
	}
	run("resume", id)
	run("cancel", id)
	text.Reset()
	run("flow", id)
	if !strings.Contains(text.String(), "cancelled") {
		t.Fatal(text.String())
	}
	if term.execute([]string{"resume", id}) == nil {
		t.Fatal("stale task accepted")
	}
}

func TestLinuxAccountStore(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := linuxHome()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sealProvider([]byte("missing"), true); err == nil {
		t.Fatal("missing key accepted")
	}
	raw := []byte("test-api-token-1234567890")
	sealed, err := sealProvider(raw, false)
	if err != nil || strings.Contains(string(sealed), string(raw)) {
		t.Fatal("credential not sealed", err)
	}
	if b, err := sealProvider(sealed, true); err != nil || string(b) != string(raw) {
		t.Fatal("failed to load saved profile", err)
	}
	key := filepath.Join(dir, ".model-key")
	st, err := os.Stat(key)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("key is not private")
	}
	if err = os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = sealProvider(sealed, true); err == nil {
		t.Fatal("accepted shared key")
	}
	if err = os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err = linuxHome(); err == nil {
		t.Fatal("accepted shared socket directory")
	}
}

type desktopTransport func(*http.Request) (*http.Response, error)

func (f desktopTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLinuxDesktopSession(t *testing.T) {
	const addr = "127.0.0.1:58012"
	n := 0
	client := localClient{http: &http.Client{Transport: desktopTransport(func(r *http.Request) (*http.Response, error) {
		n++
		if r.Header.Get("Cookie") != "" || r.Header.Get("X-Rhyaxon-Window") != "" {
			t.Error("leaked desktop session")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: http.Header{}}, nil
	})}}
	handler := client.windowHandler(addr, "init", "session", "")
	request := func(path, token, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://"+addr+path, nil)
		r.Header.Set("X-Rhyaxon-Window", token)
		r.Header.Set("Origin", origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if request("/", "", "", nil).Code != 403 || request("/api/state", "init", "", nil).Code != 403 {
		t.Fatal("anonymous access")
	}
	w := request("/", "init", "", nil)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("no session cookie")
	}
	if request("/api/state", "", "http://other.invalid", cookies[0]).Code != 403 {
		t.Fatal("foreign origin")
	}
	if request("/api/state", "", "", cookies[0]).Code != 200 || n != 2 {
		t.Fatal("desktop session did not reach engine")
	}
}

func TestLinuxPromptAndControlCharacters(t *testing.T) {
	var text strings.Builder
	term := terminal{out: &text}
	term.heading("实验室\x1b[2J\n侧栏")
	if strings.Contains(text.String(), "\x1b") || strings.Contains(text.String(), "\n侧栏") {
		t.Fatal("untrusted terminal escape")
	}
}

func TestLinuxLifecycleConsole(t *testing.T) {
	var text strings.Builder
	var called []string
	plan := `{"id":"S-01","phase":"running","paused":true,"assignments":{"a":{"name":"Ubuntu"}},"steps":[{"id":"a","node":"lab/server","pinned":true}],"state":{"a":"recovering"},"targets":{"a":"try-7"}}`
	client := &localClient{http: &http.Client{Transport: desktopTransport(func(r *http.Request) (*http.Response, error) {
		response := "{}"
		switch r.URL.Path {
		case "/api/console/status":
			response = `{"queueable":true,"free":0}`
		case "/api/state":
		case "/api/flows":
			response = `{"plans":[` + plan + `]}`
		case "/api/station":
			var q struct {
				Op, ID, Peer, Task string
				Payload            struct {
					Goal, Text, Attempt string
					Swarm, Discover     bool
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				t.Fatal(err)
			}
			called = append(called, q.Op)
			switch q.Op {
			case "plans":
				response = "[" + plan + "]"
			case "guidePlan":
				if q.ID != "S-01" || q.Task != "a" || q.Peer != "lab/server" || q.Payload.Text != "补充" || q.Payload.Attempt != "try-7" {
					t.Fatal(q)
				}
			case "plan":
				if !q.Payload.Swarm || !q.Payload.Discover || q.Payload.Goal != "检查" {
					t.Fatal(q)
				}
				response = `"S-02"`
			default:
				t.Fatal(q.Op)
			}
		default:
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})}}
	term := terminal{localClient: client, out: &text}
	for _, a := range [][]string{{"status"}, {"flow", "S-01"}, {"guide", "S-01/a", "补充"}, {"swarm", "检查"}} {
		if err := term.execute(a); err != nil {
			t.Fatal(a, err)
		}
	}
	for _, want := range []string{"可排队", "paused", "指定", "Ubuntu", "recovering", "S-02"} {
		if !strings.Contains(text.String(), want) {
			t.Fatal(text.String())
		}
	}
	if term.execute([]string{"guide", "S-01/stale", "补充"}) == nil || strings.Join(called, ",") != "plans,guidePlan,plan,plans" {
		t.Fatal(called)
	}
}
