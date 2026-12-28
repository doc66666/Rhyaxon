// natlab runs bounded transport checks with throwaway pairs. It has no
// executor, shell, user directory, desk, discovery or model integration.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/mesh"
)

type profile struct {
	Run           string
	Role          string
	Until         time.Time
	ExistingEntry bool `json:",omitempty"`
}

func (p profile) id(label string) string { return p.Run + "/" + label }

func prepare(dir, roles string, lifetime time.Duration, source string) error {
	if len(roles) < 2 || len(roles) > 4 || !strings.HasPrefix(roles, "A") || lifetime <= 0 || lifetime > mesh.TrialWindow {
		return errors.New("use distinct roles from ASGD starting with A and a lifetime of up to 24h")
	}
	for _, role := range roles {
		if !strings.ContainsRune("ASGD", role) || strings.Count(roles, string(role)) != 1 {
			return errors.New("invalid role")
		}
	}
	// Never enroll an existing user or copy their profile to a test device.
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	p := profile{ExistingEntry: source == "", Run: "trial-" + rand.Text()[:12], Until: time.Now().UTC().Add(lifetime)}
	var prev []*mesh.Node
	for _, role := range roles {
		p.Role = string(role)
		root := filepath.Join(dir, p.Role)
		n, err := mesh.NewNode(mesh.Config{Dir: root, Node: p.id(p.Role), Subject: p.Run, UDPAddr: "0.0.0.0:0"})
		if err != nil {
			return err
		}
		defer n.Close()
		if err = n.Start(); err != nil {
			return err
		}
		for _, other := range prev {
			inv, err := other.CreateInvitation(time.Minute, "own-device")
			if err != nil {
				return err
			}
			acc, err := n.AcceptInvitation(inv, mesh.AcceptOptions{InviterAudience: "own-device"})
			if err != nil {
				return err
			}
			if _, err = other.CompleteInvitation(acc); err != nil {
				return err
			}
		}
		prev = append(prev, n)
		b, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(root, "trial.json"), b, 0600); err != nil {
			return err
		}
	}
	if source != "" {
		var keys []ed25519.PublicKey
		var controller ed25519.PublicKey
		for _, peer := range prev[0].TrustedPeers() {
			keys = append(keys, peer.PublicKey)
		}
		for _, peer := range prev[1].TrustedPeers() {
			if peer.Node == p.id("A") {
				keys = append(keys, peer.PublicKey)
				controller = peer.PublicKey
			}
		}
		if len(keys) != len(roles) {
			return errors.New("incomplete roster")
		}
		if err := mesh.WriteTrialEnrollment(dir, source, keys, controller, p.Until); err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(dir, "lighthouse.json"))
		if err != nil {
			return err
		}
		for _, role := range roles {
			if err = os.WriteFile(filepath.Join(dir, string(role), "lighthouse.json"), data, 0600); err != nil {
				return err
			}
		}
	}
	return nil
}

type lab struct {
	profile
	ctx    context.Context
	n      *mesh.Node
	mu     sync.Mutex
	out    *json.Encoder
	recent []event
	seen   map[string]bool
	// A starts a new bounded round by sending a fresh batch ID. Only the
	// pre-paired nodes in this run are ever contacted.
	batch  string
	mode   string
	stop   context.CancelFunc
	proofs map[transfer]uint8
}
type event struct {
	At                      time.Time
	Role, Peer, Kind, Batch string
	Path                    string `json:",omitempty"`
	Comparison              string `json:",omitempty"`
	Hash                    string `json:",omitempty"`
	Bytes                   int    `json:",omitempty"`
	MS                      int64  `json:",omitempty"`
	TCP, UDP                bool
	ICE                     *mesh.ICEReport `json:",omitempty"`
}

func (l *lab) mark(e event) {
	w := l.n.WANStatus()
	e.At = time.Now().UTC()
	e.Role = l.Role
	if w != nil {
		e.TCP, e.UDP = w.Reserved, w.Observed
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if e.Batch == "" {
		e.Batch = l.batch
	}
	if e.Peer != "" && (e.Kind == "sent" || e.Kind == "received" || e.Kind == "ice" || e.Kind == "failed" || e.Kind == "port-check" || e.Kind == "coordination-failed") {
		l.recent = append(l.recent, e)
		if len(l.recent) > 128 {
			l.recent = l.recent[len(l.recent)-128:]
		}
	}
	l.recordLocked(e)
}
func (l *lab) remote(peer string, rows []event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range rows {
		if r.Role != peer || r.Batch != l.batch || r.Peer == peer || len(r.Peer) != 1 || !strings.Contains("ASGD", r.Peer) {
			continue
		}
		b, err := json.Marshal(r)
		if err != nil || len(b) > 2200 || l.seen[string(b)] {
			continue
		}
		l.seen[string(b)] = true
		l.recordLocked(r)
	}
}
func (l *lab) batchID() string { l.mu.Lock(); defer l.mu.Unlock(); return l.batch }

func (l *lab) survey(peer string, count int, pause time.Duration) {
	var batch string
	var ready time.Time
	var done, failures, checks int
	for l.ctx.Err() == nil {
		next := l.batchID()
		if batch != next {
			batch = next
			done = l.confirmed(peer)
			ready = time.Time{}
			failures = 0
			checks = 0
		}
		switch {
		case batch == "":
		case done < count || l.Role == "A":
			status := l.n.WANStatus()
			if status != nil && status.Reserved {
				start := time.Now()
				ctx, cancel := context.WithTimeout(l.ctx, 45*time.Second)
				// Establish the batch and exchange ICE candidates before either
				// side fills a slow relay with synthetic artifacts.
				sample := done < count && (l.mode == "relay" || !ready.IsZero() && !start.Before(ready))
				result, err := l.exchange(ctx, peer, batch, sample, nil)
				cancel()
				if err != nil {
					failures++
					if failures == 1 || failures%4 == 0 {
						l.mark(event{Batch: batch, Kind: "failed", Peer: peer, MS: time.Since(start).Milliseconds()})
					}
				} else {
					failures = 0
					if ready.IsZero() {
						ready = time.Now().Add(18 * time.Second)
						if l.Role > peer {
							ready = ready.Add(6 * time.Second)
						}
					}
					if l.Role == "A" {
						l.remote(peer, result.Recent)
					}
					if sample {
						done++
					}
					if checks < count && l.mode != "relay" && l.Role < peer && result.Network != "" && (checks == 0 || sample || !l.n.HasDirectPath(l.id(peer))) {
						if l.n.BeginICE(l.id(peer), result.Network, func(ctx context.Context, o mesh.ICEExchange) (mesh.ICEExchange, error) {
							res, err := l.exchange(ctx, peer, next, false, &o)
							if err != nil || res.Answer == nil {
								l.mark(event{Batch: next, Kind: "coordination-failed", Peer: peer})
								return mesh.ICEExchange{}, errors.New("coordination unavailable")
							}
							return *res.Answer, nil
						}, l.onICE(peer, next)) {
							checks++
						}
					}
				}
			}
		}
		wait := pause
		if batch == "" || done == 0 && failures < 3 {
			wait = time.Second
		}
		if l.mode != "relay" && time.Now().Before(ready) {
			wait = time.Until(ready)
		}
		select {
		case <-l.ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
func (l *lab) onICE(peer, batch string) mesh.ICENotify {
	return func(_ context.Context, r mesh.ICEReport) {
		l.mark(event{Batch: batch, Kind: "ice", Peer: peer, ICE: &r})
	}
}

func run(dir, light, mode, observer string, duration, pause time.Duration, count int, resume bool) error {
	var p profile
	b, err := os.ReadFile(filepath.Join(dir, "trial.json"))
	if err != nil {
		return err
	}
	if json.Unmarshal(b, &p) != nil || !strings.HasPrefix(p.Run, "trial-") || len(p.Role) != 1 || !strings.Contains("ASGD", p.Role) || !time.Now().Before(p.Until) {
		return errors.New("invalid or expired test profile")
	}
	if duration <= 0 || count < 1 || count > 12 || pause < 3*time.Second || !slices.Contains([]string{"auto", "v4", "relay"}, mode) {
		return errors.New("invalid test limits")
	}
	ctx, stop := context.WithTimeout(context.Background(), min(duration, time.Until(p.Until)))
	defer stop()
	f, err := os.OpenFile(filepath.Join(dir, "records.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	l := &lab{profile: p, ctx: ctx, stop: stop, out: json.NewEncoder(f), seen: map[string]bool{}, mode: mode}
	if p.Role == "A" {
		l.batch = rand.Text()[:12]
		l.proofs = make(map[transfer]uint8)
	}
	if resume {
		if err := l.restore(filepath.Join(dir, "records.jsonl")); err != nil {
			return err
		}
	}
	if light == "" {
		light = filepath.Join(dir, "lighthouse.json")
	}
	cfg := mesh.Config{Node: p.id(p.Role), Subject: p.Run, Dir: dir, LighthouseFile: light, ICEDiagnostics: observer, MuxHandler: l.serve}
	if mode == "auto" {
		cfg.UDP6Addr = "[::]:0"
	}
	if mode == "relay" {
		cfg.UDPAddr = "127.0.0.1:0"
		cfg.ICEDiagnostics = ""
	}
	l.n, err = mesh.NewNode(cfg)
	if err != nil {
		return err
	}
	if err = l.n.Start(); err != nil {
		l.n.Close()
		return err
	}
	defer l.n.Close()
	fmt.Printf("NAT lab %s %s %s, records.jsonl\n", p.Role, mode, l.batchID())
	if resume {
		l.mark(event{Kind: "resume"})
	} else {
		l.mark(event{Kind: "start-" + mode})
	}
	var wg sync.WaitGroup
	roles := []string{l.Role}
	for _, peer := range l.n.TrustedPeers() {
		label := strings.TrimPrefix(peer.Node, p.Run+"/")
		if len(label) != 1 || !strings.Contains("ASGD", label) || peer.Subject != p.Run || peer.Audience != "own-device" || !slices.Equal(peer.Addresses, []string{"quic://return"}) {
			return errors.New("unexpected peer in trial")
		}
		roles = append(roles, label)
		wg.Go(func() { l.survey(label, count, pause) })
	}
	if len(roles) < 2 {
		return errors.New("trial has no paired peers")
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	tcp, udp := false, false
	for {
		select {
		case <-interrupt:
			var finishErr error
			if l.Role == "A" {
				finishErr = l.finish(roles[1:])
			}
			stop()
			wg.Wait()
			l.mark(event{Kind: "end"})
			return finishErr
		case <-ctx.Done():
			wg.Wait()
			l.mark(event{Kind: "end"})
			if !tcp {
				return errors.New("no active lighthouse registration at exit; check cloud TCP policy and enrollment")
			}
			return nil
		case <-ticker.C:
			if l.Role == "A" {
				if token, err := os.ReadFile(filepath.Join(dir, "finish.batch")); err == nil && strings.TrimSpace(string(token)) == l.batchID() {
					select {
					case interrupt <- os.Interrupt:
					default:
					}
					continue
				}
			}
			w := l.n.WANStatus()
			if w != nil && (tcp != w.Reserved || udp != w.Observed) {
				tcp, udp = w.Reserved, w.Observed
				fmt.Printf("lighthouse registered=%v udp-observed=%v\n", tcp, udp)
				l.mark(event{Kind: "link"})
			}
			if l.Role == "A" && l.complete(roles, count) {
				l.mark(event{Kind: "complete"})
				err := l.finish(roles[1:])
				stop()
				wg.Wait()
				l.mark(event{Kind: "end"})
				return err
			}
		}
	}
}

func main() {
	dir := flag.String("dir", ".", "isolated profile directory")
	init := flag.String("prepare", "", "create throwaway pairs, e.g. ASGD")
	life := flag.Duration("lifetime", mesh.TrialWindow, "test profile validity")
	light := flag.String("light", "", "existing lighthouse enrollment (default: next to trial.json)")
	mode := flag.String("mode", "auto", "auto, v4, or relay (loopback-only UDP control)")
	duration := flag.Duration("duration", mesh.TrialWindow, "maximum run time within the enrollment window; stops on completion")
	pause := flag.Duration("interval", 12*time.Second, "delay between samples")
	count := flag.Int("count", 5, "fresh artifacts per direction per batch")
	observer := flag.String("observer", "stun.miwifi.com:3478", "IPv4 diagnostic STUN server, empty disables diagnostics")
	resume := flag.Bool("resume", false, "continue the current controller batch from its evidence")
	finish := flag.Bool("finish", false, "ask the running controller to finish this batch and release enrollment")
	flag.Parse()
	var err error
	if *init != "" {
		err = prepare(*dir, *init, *life, *light)
	} else if *finish {
		err = requestFinish(*dir)
	} else {
		err = run(*dir, *light, *mode, *observer, *duration, *pause, *count, *resume)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
