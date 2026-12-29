package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	clientassets "github.com/doc66666/Rhyaxon"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Serve just the local enrollment form until a stable identity has been
// selected. Publish the fully initialized station in one step.
type stationBoot struct {
	mu       sync.Mutex
	dir      string
	open     func(string, json.RawMessage) (http.Handler, any, func(), error)
	running  http.Handler
	stop     func()
	closed   bool
	shutdown func()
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
	if b.shutdown != nil {
		b.shutdown()
	}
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

// Keep only a failed first-start reply in this process. Retrying it never
// accepts a new invitation or lets a caller choose a destination.
type enrollmentReceipt struct {
	mu      sync.Mutex
	until   time.Time
	peer    string
	reply   any
	send    func(context.Context) bool
	sending bool
}

func (s *station) keepReceipt(raw json.RawMessage, acc any, deliver func(context.Context, json.RawMessage, any) bool) {
	var inv struct {
		ExpiresAt time.Time
		Inviter   struct{ Node string }
	}
	if json.Unmarshal(raw, &inv) != nil || inv.Inviter.Node == "" || !time.Now().Before(inv.ExpiresAt) {
		return
	}
	s.receipt.mu.Lock()
	defer s.receipt.mu.Unlock()
	s.receipt.until, s.receipt.peer, s.receipt.reply = inv.ExpiresAt, inv.Inviter.Node, acc
	s.receipt.send = func(ctx context.Context) bool { return deliver(ctx, raw, acc) }
}

// A prior manual delivery or a lost acknowledgement can leave a valid session.
// Only a live authenticated link to the pinned inviter counts as confirmation.
func (r *enrollmentReceipt) observe(peers []localPeer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reply == nil {
		return
	}
	for _, p := range peers {
		if p.Node == r.peer && p.Online && p.Connected {
			r.reply, r.send = nil, nil
			return
		}
	}
}

func (r *enrollmentReceipt) pending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.sending && r.reply != nil && !time.Now().Before(r.until) {
		r.reply, r.send = nil, nil
	}
	return r.reply != nil
}

func (r *enrollmentReceipt) retry(ctx context.Context) (any, error) {
	r.mu.Lock()
	if r.sending || !time.Now().Before(r.until) {
		r.mu.Unlock()
		return nil, c.ErrConflict
	}
	if r.reply == nil {
		r.mu.Unlock()
		return nil, nil
	}
	r.sending = true
	send := r.send
	r.mu.Unlock()
	delivered := send(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sending = false
	if delivered {
		r.reply, r.send = nil, nil
	}
	return r.reply, nil
}
