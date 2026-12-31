//go:build linux && mesh && netaudit

package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// One fixed synthetic workload, never a general-purpose proxy. No address,
// operation, grants or user-provided contents are accepted from the driver.
type routePiece struct {
	Path []int
	ID   int
	Body []byte
}
type routeReceipt struct {
	Hash      [32]byte
	Duplicate bool
}
type routeTransport struct {
	c.Transport
	rpc interface {
		Send(context.Context, c.Principal, c.Request) (c.Receipt, error)
	}
}

func (s routeTransport) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	return s.rpc.Send(ctx, p, r)
}

type routeExperiment struct {
	l    *meshLink
	id   int
	name func(int) string
	ord  map[string]int
	key  cipher.AEAD
	mu   sync.Mutex
	seen map[int][32]byte
}

const routeAuditCapability = "directory.audit.block"

func fixtureRoutes(t *testing.T, s *station, id int, ids map[string]int, name func(int) string) *routeExperiment {
	x := &routeExperiment{l: s.link.(*meshLink), id: id, name: name, ord: ids, seen: make(map[int][32]byte)}
	if id == 1 || id == 4 {
		k, err := os.ReadFile("route.key")
		mustPlan(t, err)
		block, err := aes.NewCipher(k)
		mustPlan(t, err)
		x.key, err = cipher.NewGCMWithRandomNonce(block)
		mustPlan(t, err)
	}
	base := s.host.DirectoryRPC
	s.host.DirectoryRPC = func(ctx context.Context, p c.Principal, r c.Request) (any, error) {
		if r.Capability != routeAuditCapability {
			return base(ctx, p, r)
		}
		var b routePiece
		if json.Unmarshal(r.Arguments, &b) != nil || len(b.Body) > 33000 || b.ID < 0 || b.ID >= 500 || len(b.Path) < 2 || len(b.Path) > 5 || b.Path[0] != 1 || b.Path[len(b.Path)-1] != 4 {
			return nil, c.ErrInvalid
		}
		for i, n := range b.Path {
			if n < 1 || n > 9 || slices.Contains(b.Path[:i], n) {
				return nil, c.ErrInvalid
			}
		}
		idx := slices.Index(b.Path, id)
		if idx < 1 || ids[p.Node] != b.Path[idx-1] || p.Subject != s.host.Owner {
			return nil, c.ErrDenied
		}
		if id != 4 {
			next := b.Path[idx+1]
			// Do not nest a lighthouse relay inside a peer relay.
			ans, _, err := x.send(ctx, next, b)
			return ans, err
		}
		body, err := x.key.Open(nil, nil, b.Body, []byte(fmt.Sprint(b.ID)))
		if err != nil {
			return nil, c.ErrDenied
		}
		sum := sha256.Sum256(body)
		x.mu.Lock()
		defer x.mu.Unlock()
		prior, dup := x.seen[b.ID]
		if dup && prior != sum {
			return nil, c.ErrConflict
		}
		x.seen[b.ID] = sum
		fmt.Printf("%d 4 commit id=%d bytes=%d duplicate=%t sha=%x\n", time.Now().UnixMilli(), b.ID, len(body), dup, sum)
		return routeReceipt{sum, dup}, nil
	}
	return x
}

// Keep a lease on the exact session measured. Nested calls only ride existing
// authenticated direct paths. Failed setup cannot open a nested relay.
func (x *routeExperiment) send(ctx context.Context, next int, b routePiece) (routeReceipt, bool, error) {
	var out routeReceipt
	id := x.name(next)
	if len(b.Path) > 2 && !x.l.HasDirectPath(id) {
		return out, false, c.ErrOffline
	}
	sess, release, err := x.l.acquire(ctx, id)
	if err != nil {
		return out, false, err
	}
	defer release()
	via := sess.Relayed()
	if via && len(b.Path) > 2 {
		return out, false, c.ErrOffline
	}
	err = x.l.station.host.Call(ctx, routeTransport{x.l, sess}, id, bridge.Share{Task: "directory"}, routeAuditCapability, b, &out)
	fmt.Printf("%d %d hop id=%d to=%d relay=%t bytes=%d ok=%t\n", time.Now().UnixMilli(), x.id, b.ID, next, via, len(b.Body), err == nil)
	return out, via, err
}

// Build the adjacency only from this observer's actual reports, requiring
// both directions. No driver-provided hints about NAT, faults or node 7.
func (x *routeExperiment) route(ctx context.Context, exclude int) []int {
	direct := []int{1, 4}
	if x.l.HasDirectPath(x.name(4)) {
		return direct
	}
	res, err := x.l.station.action(ctx, request{Op: "network", ID: "visible"})
	if err != nil {
		return direct
	}
	ids := map[string]int{}
	for name, i := range x.ord {
		ids[mapKey(name)] = i
	}
	edges := map[[2]int]bool{}
	for _, row := range res.(localNetwork).Topology {
		for _, edge := range row.Links {
			if edge.Route == "direct" {
				edges[[2]int{ids[row.ID], ids[edge.To]}] = true
			}
		}
	}
	queue := [][]int{{1}}
	seen := map[int]bool{1: true}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		a := p[len(p)-1]
		if len(p) >= 5 {
			continue
		}
		for b := 2; b <= 9; b++ {
			if seen[b] || b == exclude || !edges[[2]int{a, b}] || !edges[[2]int{b, a}] {
				continue
			}
			if a == 1 && !x.l.HasDirectPath(x.name(b)) {
				continue
			}
			path := append(slices.Clone(p), b)
			if b == 4 {
				return path
			}
			seen[b] = true
			queue = append(queue, path)
		}
	}
	return direct
}

func (x *routeExperiment) drive(ctx context.Context, t *testing.T, ready func(string) bool) {
	for phase := 0; phase < 5; phase++ {
		name := fmt.Sprintf("phase.%d", phase)
		for !ready(name) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
		order, err := os.ReadFile(name)
		if err != nil || len(order) != 1 {
			t.Error("phase", err)
			return
		}
		modes := 2
		if ready("bounded") {
			modes = 3
		}
		for turn := 0; turn < modes; turn++ {
			mode := (turn + int(order[0]-'0')) % modes
			path := []int{1, 4}
			if mode != 0 {
				path = x.route(ctx, 0)
				if mode == 2 && len(path) > 3 {
					path = []int{1, 4}
				}
			}
			preferred := path
			for k := 0; k < 12; k++ {
				if mode == 2 {
					path = preferred
					if k < 4 {
						path = []int{1, 4}
					}
				}
				n := 32768
				if k < 4 {
					n = 768
				}
				id := phase*100 + mode*20 + k
				plain := make([]byte, n)
				for j := range plain {
					plain[j] = byte(j*17 + phase*31 + k)
				}
				sum := sha256.Sum256(plain)
				sealed := x.key.Seal(nil, nil, plain, []byte(fmt.Sprint(id)))
				start := time.Now()
				for attempt := 0; attempt < 3; attempt++ {
					budget := 3500 * time.Millisecond
					if len(path) > 2 {
						budget = 1100 * time.Millisecond
						if mode == 2 {
							budget = 150 * time.Millisecond
						}
					}
					call, cancel := context.WithTimeout(ctx, budget)
					ans, via, err := x.send(call, path[1], routePiece{path, id, sealed})
					cancel()
					success := err == nil && ans.Hash == sum
					fmt.Printf("%d 1 sample phase=%d mode=%d turn=%d id=%d try=%d path=%v relay=%t size=%d us=%d ok=%t sha=%x\n", time.Now().UnixMilli(), phase, mode, turn, id, attempt, path, via, n, time.Since(start).Microseconds(), success, sum)
					if success {
						break
					}
					if err == nil || attempt == 2 {
						t.Error("no verified acknowledgement", id, err)
						break
					}
					if mode == 2 {
						preferred = []int{1, 4}
						path = preferred
					} else if attempt == 0 && len(path) > 2 {
						path = x.route(ctx, path[1])
					} else {
						path = []int{1, 4}
					}
				}
			}
		}
		if err := os.WriteFile(fmt.Sprintf("done.%d", phase), nil, 0600); err != nil {
			t.Error(err)
			return
		}
	}
}
