package rhyax

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// This opt-in experiment guard is not a product spending limit. Reserve the
// entire output and conservative cold input before admitting concurrent work.
// Provider receipts can be delayed or absent. This is not a billing oracle.
type strictMeter struct {
	mu                               sync.Mutex
	sol                              bool
	currency, dir, stop              string
	cap, spent, pending, unconfirmed float64
	changed                          chan struct{}
	calls, reported, partial         int
	seen                             map[[32]byte]int
}

func newStrictMeter(dir, provider string) *strictMeter {
	g := &strictMeter{sol: provider == "openai", currency: "CNY", cap: 7.50, dir: dir, changed: make(chan struct{}), seen: map[[32]byte]int{}}
	if g.sol {
		g.currency = "USD"
		g.cap = 5
	}
	return g
}

func (g *strictMeter) price(u responseUsage, at time.Time) float64 {
	read := 0
	if c := u.InputDetails.Cached; c != nil && *c >= 0 && *c <= u.Input {
		read = *c
	}
	miss := u.Input - read
	if g.sol {
		write := miss
		if v := u.InputDetails.Written; v != nil && *v >= 0 && *v <= miss {
			write = *v
		}
		factor := 1.
		if u.Input > 272000 {
			factor = 2
		}
		output := 10.
		if factor > 1 {
			output = 15
		}
		return (factor*(float64(miss-write)*2+float64(read)*.1+float64(write)*2.5) + float64(u.Output)*output) / 1e6
	}
	cn := at.In(time.FixedZone("CST", 8*3600))
	h := cn.Hour()
	mult := 1.
	if cn.Weekday() != time.Sunday && cn.Weekday() != time.Saturday && (h >= 9 && h < 12 || h >= 14 && h < 18) {
		mult = 2
	}
	return mult * (float64(miss) + float64(read)*.02 + float64(u.Output)*4) / 1e6
}

func (g *strictMeter) halt(reason string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stop == "" {
		g.stop = reason
		close(g.changed)
		g.changed = make(chan struct{})
	}
}

func (g *strictMeter) status() (string, map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stop, map[string]any{"currency": g.currency, "spent": g.spent, "reserved": g.pending, "uncertainReserve": g.unconfirmed, "limit": g.cap, "calls": g.calls, "reported": g.reported, "reason": g.stop}
}

func (g *strictMeter) begin(ctx context.Context, b []byte) (func(responseReceipt), error) {
	var p struct {
		Max       int `json:"max_output_tokens"`
		Model     string
		Reasoning struct{ Effort string }
		Options   struct{ Mode string } `json:"prompt_cache_options"`
	}
	if json.Unmarshal(b, &p) != nil || p.Max <= 0 || g.sol && p.Model != comparisonGPT || !g.sol && p.Model != "deepseek-flash" {
		g.halt("unmetered model or output")
		return nil, errors.New("invalid trial request")
	}
	key := sha256.Sum256(b)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, err := os.Stat(filepath.Join(g.dir, "STOP")); err == nil {
			g.halt("observer stopped trial")
		}
		g.mu.Lock()
		reserve := g.price(responseUsage{Input: len(b) + 1024, Output: p.Max}, time.Now())
		if g.stop == "" && g.seen[key] >= 3 {
			g.stop = "same request repeated without new information"
		}
		if g.stop == "" && g.spent+g.unconfirmed+reserve > g.cap {
			g.stop = "insufficient headroom for another full request"
		}
		if g.stop != "" {
			reason := g.stop
			g.mu.Unlock()
			return nil, errors.New(reason)
		}
		if g.spent+g.unconfirmed+g.pending+reserve <= g.cap {
			g.pending += reserve
			g.seen[key]++
			g.calls++
			g.mu.Unlock()
			return func(r responseReceipt) {
				g.mu.Lock()
				defer g.mu.Unlock()
				g.pending = max(0., g.pending-reserve)
				close(g.changed)
				g.changed = make(chan struct{})
				paid := 0.
				if r.Usage.Input+r.Usage.Output > 0 {
					paid = g.price(r.Usage, r.At)
					g.spent += paid
					g.reported++
				} else if r.HTTP == 200 || r.HTTP == 0 && r.Elapsed > 25 {
					g.unconfirmed += reserve
				}
				if r.Finish == "incomplete" {
					g.partial++
				} else if r.Finish == "completed" {
					g.partial = 0
				}
				row := struct {
					responseReceipt
					Cost   float64 `json:"estimatedCost"`
					Limit  int     `json:"maxOutput"`
					Effort string  `json:"effort"`
					Cache  string  `json:"cacheMode,omitempty"`
				}{r, paid, p.Max, p.Reasoning.Effort, p.Options.Mode}
				f, err := os.OpenFile(filepath.Join(g.dir, "requests.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if err == nil {
					err = json.NewEncoder(f).Encode(row)
					f.Close()
				}
				if g.stop == "" {
					switch {
					case err != nil:
						g.stop = "cannot record receipts"
					case g.partial >= 2:
						g.stop = "consecutive truncated generations"
					case g.spent+g.unconfirmed >= g.cap:
						g.stop = "trial cost limit"
					case r.HTTP >= 400 && r.HTTP < 500:
						g.stop = "provider rejected request"
					case r.Finish == "failed":
						g.stop = "provider failed response"
					}
				}
			}, nil
		}
		done := g.changed
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-done:
		}
	}
}

func TestStrictMeterGuard(t *testing.T) {
	const raw = `{"model":"gpt-6.2-sol","max_output_tokens":16384}`
	receipt := responseReceipt{Finish: "completed", HTTP: 200}
	coldCheck(t, json.Unmarshal([]byte(`{"input_tokens":67175,"output_tokens":5671,"input_tokens_details":{"cached_tokens":57623,"cache_write_tokens":9507}}`), &receipt.Usage))
	m := newStrictMeter(t.TempDir(), "openai")
	if math.Abs(m.price(receipt.Usage, time.Now())-.0863298) > 1e-9 {
		t.Fatal("cache write counted twice")
	}
	d := newStrictMeter(t.TempDir(), "deepseek")
	coldCheck(t, json.Unmarshal([]byte(`{"input_tokens":951455,"output_tokens":40846,"input_tokens_details":{"cached_tokens":931200}}`), &receipt.Usage))
	if math.Abs(d.price(receipt.Usage, time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC))-.202263) > 1e-9 {
		t.Fatal("wrong weekend tariff")
	}
	m.cap = .26
	finish, err := m.begin(t.Context(), []byte(raw))
	coldCheck(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, err = m.begin(ctx, []byte(raw)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("concurrent work exceeded reserved limit")
	}
	finish(responseReceipt{HTTP: 200, Usage: responseUsage{Output: 12000}})
	if _, err = m.begin(t.Context(), []byte(raw)); err == nil {
		t.Fatal("budget not enforced")
	}
	for _, tc := range []struct {
		status string
		n      int
	}{{"incomplete", 2}, {"completed", 3}} {
		g := newStrictMeter(t.TempDir(), "openai")
		for i := 0; i < tc.n; i++ {
			f, e := g.begin(t.Context(), []byte(raw))
			coldCheck(t, e)
			f(responseReceipt{HTTP: 200, Finish: tc.status, Usage: responseUsage{Input: 100}})
		}
		if _, e := g.begin(t.Context(), []byte(raw)); e == nil {
			t.Error("did not stop", tc)
		}
	}
	g := newStrictMeter(t.TempDir(), "openai")
	coldCheck(t, os.WriteFile(filepath.Join(g.dir, "STOP"), nil, 0600))
	if _, err = g.begin(t.Context(), []byte(raw)); err == nil {
		t.Fatal("manual stop ignored")
	}
}
