//go:build mesh

package main

import (
	"strings"
	"sync"
	"time"
)

// Pick one common neighbor, without expanding the overlay. A graph row is
// only a hint. Each hop still requires a live paired QUIC connection.
func (l *meshLink) fileHelper(target string) (string, func(bool)) {
	epochs := l.ownerEpochs()
	if epochs[target] == "" {
		return "", nil
	}
	now := time.Now()
	net := l.localPeers()
	rows := l.mapRows(&net, epochs, "", now, true)
	links := map[string]map[string]bool{}
	for _, r := range rows {
		for _, e := range r.Links {
			if e.Route != "direct" {
				continue
			}
			if links[r.ID] == nil {
				links[r.ID] = map[string]bool{}
			}
			links[r.ID][e.To] = true
		}
	}
	dst := mapKey(target)
	var ids []string
	for id := range epochs {
		k := mapKey(id)
		if id != target && links[k][dst] && links[dst][k] && l.HasDirectPath(id) {
			ids = append(ids, id)
		}
	}
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, winner := range p.rankLocked(ids, now) {
		id := winner.id
		r := p.history[id]
		trusted, ok := l.known[id]
		if !ok || pairingPin(trusted) != epochs[id] || r == nil || !strings.HasPrefix(epochs[id], r.pin+"@") || r.lending || now.Before(r.relayRetry) {
			continue
		}
		r.lending = true
		var once sync.Once
		return id, func(failed bool) {
			once.Do(func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				r.lending = false
				if failed {
					r.relayRetry = time.Now().Add(30 * time.Second)
				} else if p.history[id] == r {
					// One heat sample per independent use, never per chunk.
					if v := p.peers[id]; v != nil && v.pin == r.pin {
						p.touchLocked(id, v, time.Now())
					}
				}
			})
		}
	}
	return "", nil
}
