package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A payload counts only once, with independent evidence for its direction,
// digest and path. ICE summaries alone must never finish a trial.
type transfer struct {
	src, dst, hash, path string
}

func (l *lab) recordLocked(e event) {
	if err := l.out.Encode(e); err == nil {
		l.note(e)
	}
}
func (l *lab) note(e event) {
	if l.proofs == nil || e.Batch != l.batch ||
		e.Bytes != fileSize || len(e.Hash) != 64 || e.Role == e.Peer {
		return
	}
	if _, err := hex.DecodeString(e.Hash); err != nil {
		return
	}
	switch e.Path {
	case "quic4", "quic6", "relay", "tcp":
	default:
		return
	}
	key := transfer{e.Role, e.Peer, e.Hash, e.Path}
	switch e.Kind {
	case "sent":
		l.proofs[key] |= 1
	case "received":
		key.src, key.dst = key.dst, key.src
		l.proofs[key] |= 2
	}
}

func (l *lab) confirmed(peer string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for k, v := range l.proofs {
		if v == 3 && k.src == l.Role && k.dst == peer {
			n++
		}
	}
	return n
}

// Resume only a controller's own unfinished batch. A replacement controller
// must not silently reset workers or re-send payloads they already verified.
func (l *lab) restore(path string) error {
	if l.Role != "A" {
		return errors.New("only the controller can resume a batch")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	l.batch = ""
	s := bufio.NewScanner(f)
	var mode string
	for s.Scan() {
		var e event
		if err := json.Unmarshal(s.Bytes(), &e); err != nil {
			return err
		}
		if e.Role == "A" && strings.HasPrefix(e.Kind, "start-") {
			mode = strings.TrimPrefix(e.Kind, "start-")
			l.batch = e.Batch
			l.proofs = make(map[transfer]uint8)
			l.seen = make(map[string]bool)
		}
		if e.Batch != l.batch {
			continue
		}
		if e.Role == "A" && (e.Kind == "revoked" || e.Kind == "complete") {
			l.batch = ""
			continue
		}
		if e.Role != "A" {
			b, _ := json.Marshal(e)
			l.seen[string(b)] = true
		}
		l.note(e)
	}
	if err := s.Err(); err != nil {
		return err
	}
	if len(l.batch) != 12 || l.mode != "" && l.mode != mode {
		return errors.New("no matching unfinished controller batch")
	}
	return nil
}

func requestFinish(dir string) error {
	l := lab{profile: profile{Role: "A"}}
	if err := l.restore(filepath.Join(dir, "records.jsonl")); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "finish.batch"), []byte(l.batch), 0600)
}

func (l *lab) complete(roles []string, count int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	totals := map[[2]string]int{}
	for k, v := range l.proofs {
		if v == 3 {
			totals[[2]string{k.src, k.dst}]++
		}
	}
	for _, a := range roles {
		for _, b := range roles {
			if a != b && totals[[2]string{a, b}] < count {
				return false
			}
		}
	}
	return len(roles) > 1
}

func (l *lab) finish(peers []string) error {
	ctx, cancel := context.WithTimeout(l.ctx, 20*time.Second)
	defer cancel()
	var missing []string
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, peer := range peers {
		wg.Go(func() {
			if !l.notifyFinish(ctx, peer) {
				mu.Lock()
				missing = append(missing, peer)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	var err error
	if len(missing) != 0 {
		err = errors.New("no finish acknowledgement from " + strings.Join(missing, ","))
	}
	// Only a trial issued by -prepare -light has an enrollment to revoke.
	// A pair using their own existing entries must leave those entries alone.
	if l.ExistingEntry {
		l.mark(event{Kind: "pair-finished"})
		return err
	}
	if revoke := l.n.EndTrial(l.ctx); revoke != nil {
		return errors.Join(err, errors.New("lighthouse cancellation not acknowledged"), revoke)
	}
	l.mark(event{Kind: "revoked"})
	return err
}

func (l *lab) notifyFinish(ctx context.Context, peer string) bool {
	s, err := l.n.DialMux(ctx, l.id(peer))
	if err != nil {
		return false
	}
	defer s.Close()
	req := request{Batch: l.batchID(), Finish: true}
	if send(ctx, s, l.id(l.Role), l.id(peer), req) != nil {
		return false
	}
	var reply response
	if read(ctx, s, &reply) != nil || !reply.Finished {
		return false
	}
	l.mark(event{Kind: "finish-ack", Peer: peer})
	return true
}
