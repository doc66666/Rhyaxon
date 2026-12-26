package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"

	clientassets "github.com/doc66666/Rhyaxon"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Serve just the local enrollment form until a stable identity has been
// selected. Publish the fully initialized station in one step.
type stationBoot struct {
	mu      sync.Mutex
	dir     string
	open    func(string, json.RawMessage) (http.Handler, any, func(), error)
	running http.Handler
	stop    func()
	closed  bool
}

func (b *stationBoot) start(id string) error {
	if id == "auto" {
		saved, err := savedStation(b.dir)
		if err != nil || saved == "" {
			return err
		}
		id = saved
	}
	var err error
	b.running, _, b.stop, err = b.open(id, nil)
	return err
}
func (b *stationBoot) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	if b.stop != nil {
		b.stop()
	}
}
func (b *stationBoot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	h := b.running
	if b.closed {
		b.mu.Unlock()
		http.Error(w, "已退出", 503)
		return
	}
	if h != nil {
		b.mu.Unlock()
		h.ServeHTTP(w, r)
		return
	}
	defer b.mu.Unlock()
	if r.Method == "GET" {
		if r.URL.Path == "/api/console/status" {
			respond(w, consoleStatus{Setup: true}, nil)
			return
		}
		file := map[string]string{"/": "web/enroll.html", "/enroll.js": "web/dist/enroll.js", "/noto-sans-sc.woff2": "assets/noto-sans-sc.woff2", "/noto-sans-sc-OFL.txt": "assets/noto-sans-sc-OFL.txt", "/station.css": "web/station.css", "/beacons.svg": "assets/beacons.svg"}[r.URL.Path]
		if file != "" {
			http.ServeFileFS(w, r, clientassets.Files, file)
			return
		}
	}
	if r.Method != "POST" || r.URL.Path != "/api/enroll" || strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		http.NotFound(w, r)
		return
	}
	var q struct {
		Mode       string
		Invitation json.RawMessage
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || decodeLocal(raw, &q) != nil {
		respond(w, nil, c.ErrInvalid)
		return
	}
	id, err := enrollIdentity(b.dir, q.Mode, q.Invitation)
	if err != nil {
		respond(w, nil, err)
		return
	}
	var acc any
	b.running, acc, b.stop, err = b.open(id, q.Invitation)
	respond(w, map[string]any{"node": id, "acceptance": acc}, err)
}
