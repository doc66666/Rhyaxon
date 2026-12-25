package rhyax

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestProviderWait(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	if delay, ok := providerWait(now.Add(7*time.Second).Format(http.TimeFormat), now); !ok || delay != 7*time.Second {
		t.Fatal("date", delay)
	}
	if _, ok := providerWait("-1", now); ok {
		t.Fatal("negative delay")
	}
	var delays []time.Duration
	var bodies []string
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		switch len(bodies) {
		case 1:
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(429)
		case 2:
			w.Header().Set("Retry-After", "6")
			w.WriteHeader(503)
		default:
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		}
	})
	m.retryWait = func(ctx context.Context, d time.Duration) error { delays = append(delays, d); return ctx.Err() }
	var u Usage
	_, err := m.Generate(t.Context(), Input{Role: "chat", Goal: "hello", Usage: &u})
	if err != nil || !slices.Equal(delays, []time.Duration{2 * time.Second, 6 * time.Second}) || u.Calls != 3 || u.Retries != 2 || bodies[0] != bodies[2] {
		t.Fatal(delays, u, err)
	}
	for _, v := range []struct{ header, body string }{{"2", "insufficient_quota"}, {"999", ""}, {"bad", ""}} {
		blocked := patrolModel(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", v.header)
			w.WriteHeader(429)
			io.WriteString(w, v.body)
		})
		var usage Usage
		blocked.retryWait = func(context.Context, time.Duration) error { t.Fatal("unexpected retry", v); return nil }
		if _, err := blocked.Generate(t.Context(), Input{Role: "chat", Goal: "hello", Usage: &usage}); err == nil || usage.Calls != 1 {
			t.Fatal(err, usage)
		}
	}
}
