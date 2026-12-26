package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestClientLaunchArguments(t *testing.T) {
	old := flag.CommandLine
	defer func() { flag.CommandLine = old }()
	flags := flag.NewFlagSet("test-launch", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flag.CommandLine = flags
	// Stop before listening or creating a profile.
	err := runClient([]string{"-port", "47871", "-node", "auto", "-state", "study.json", "-workspace", "study", "unexpected"})
	if err == nil || flags.Arg(0) != "unexpected" {
		t.Fatalf("launch arguments were not parsed: %v", err)
	}
	for k, want := range map[string]string{"port": "47871", "node": "auto", "state": "study.json", "workspace": "study"} {
		if got := flags.Lookup(k).Value.String(); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestInstalledClientPaths(t *testing.T) {
	profile := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, profile)
	}
	f := flag.NewFlagSet("client", flag.ContinueOnError)
	state := f.String("state", "", "")
	work := f.String("workspace", "", "")
	if err := clientPaths(f, state, work); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{filepath.Dir(*state), *work} {
		if !strings.HasPrefix(dir, profile+string(os.PathSeparator)) {
			t.Fatal(dir)
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			t.Fatalf("missing %q", dir)
		}
	}
	if *work == filepath.Dir(*state) {
		t.Fatal("state in workspace")
	}
	if err := f.Parse([]string{"-state", "my.json", "-workspace", "."}); err != nil {
		t.Fatal(err)
	}
	if err := clientPaths(f, state, work); err != nil || *state != "my.json" || *work != "." {
		t.Fatalf("overrode explicit settings: %v", err)
	}
}

func TestClientConsole(t *testing.T) {
	e, err := rhyax.New("", offline{})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	s := localStation(e, "lab/server")
	s.coop.state.Jobs = map[string]*coopJob{"shared": {Spec: coopSpec{ID: "shared", Goal: "private body"}, Phase: "working", Paused: true, Child: "part", Updated: 91, Pins: []string{"private pin"}}}
	s.plans.items = []*voyage{
		{view: planProgress{ID: "part", Phase: "running", Updated: 70}},
		{view: planProgress{ID: "dispatch", Phase: "completed", Updated: 84, Swarm: true, Goal: "private goal", Answer: "private answer"}},
	}
	host := "127.0.0.1:47831"
	h := s.handler(e, host)
	get := func(view, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "http://"+host+"/api/console/"+view, nil)
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if get("status", "https://example.invalid").Code != 403 || get("unknown", "").Code != 404 {
		t.Fatal("local console guard")
	}
	var status consoleStatus
	if json.Unmarshal(get("status", "").Body.Bytes(), &status) != nil || status.Node != "lab/server" || status.Mesh || status.CPU < 1 {
		t.Fatalf("%+v", status)
	}
	for _, view := range []string{"tasks", "logs"} {
		body := get(view, "").Body
		var rows []consoleItem
		if strings.Contains(body.String(), "private") || json.Unmarshal(body.Bytes(), &rows) != nil || len(rows) != 2 || rows[0].ID != "shared" || rows[0].Phase != "paused" || rows[1].Kind != "蜂群" {
			t.Fatal(body)
		}
	}
	for i := range 40 {
		s.plans.items = append(s.plans.items, &voyage{view: planProgress{ID: fmt.Sprint(i), Updated: int64(i)}})
	}
	if len(s.consoleItems(true)) != 30 || len(s.consoleItems(false)) != 42 {
		t.Fatal("activity history bound applied to task list")
	}
}

func TestClientConsoleEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/console/status" {
			http.Redirect(w, r, "/api/console/status", 302)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		respond(w, consoleStatus{Node: "one\nline", Name: "name\x1b[31m"}, nil)
	}))
	defer server.Close()
	addr, _ := url.Parse(server.URL)
	var out bytes.Buffer
	if err := readConsole([]string{"status", "-port", addr.Port()}, &out); err != nil || strings.ContainsAny(out.String(), "\x1b\r") || !strings.Contains(out.String(), "one line") {
		t.Fatalf("%q %v", out.String(), err)
	}
	for _, args := range [][]string{{"tasks", "-port", addr.Port()}, {"status", "-port", "0"}, {"logs", "-port", "65536"}, {"tasks", "http://example.invalid"}} {
		if readConsole(args, &out) == nil {
			t.Fatal(args)
		}
	}
}
