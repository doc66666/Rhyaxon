//go:build mesh

package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestFloodRecoveryTransport(t *testing.T) {
	p := runFlood(t, t.TempDir(), nil, func(name string) rhyax.Model {
		if name == "sinan" {
			return modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
				if in.Role == "navigator" {
					if strings.Contains(in.Goal, "lab/spring") || strings.Contains(in.Goal, "lab/busy") || strings.Contains(in.Goal, "lab/bare") {
						return "", errors.New("unavailable workers shown")
					}
					return `{"steps":[{"id":"a","node":"lab/route","check":"时间窗寻路"},{"id":"b","node":"lab/lake","check":"安置"},{"id":"test","node":"lab/tally","check":"verify","depends":["a","b"]}]}`, nil
				}
				if in.Role == "reschedule" {
					if !strings.Contains(in.Goal, "lab/spring") || !strings.Contains(in.Goal, "lab/brook") {
						return "", errors.New("no fresh discovery")
					}
					return `{"node":"lab/spring","reason":"available"}`, nil
				}
				return `{"answer":"integrated"}`, nil
			})
		}
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := int(calls.Add(1))
			if name == "route" {
				select {
				case <-r.Context().Done():
				case <-time.After(14 * time.Second):
				}
				return
			}
			if name == "tally" && n == 2 {
				replyProjectTool(w, n, "run_command", map[string]string{"command": "node --test"})
				return
			}
			if n > 1 {
				replyProjectTool(w, 0, "", nil)
				return
			}
			path, text := "a.cjs", "module.exports=40"
			if name == "lake" {
				path, text = "b.cjs", "module.exports=2"
				time.Sleep(2400 * time.Millisecond)
			}
			if name == "tally" {
				path, text = "end.test.cjs", "require('node:test')('merge',()=>require('node:assert').equal(require('./a.cjs')+require('./b.cjs'),42))"
			}
			if name == "spring" {
				time.Sleep(850 * time.Millisecond)
			}
			replyProjectTool(w, n, "write_file", map[string]string{"path": path, "text": text})
		}))
		t.Cleanup(server.Close)
		m, err := rhyax.NewChatModel(server.URL, "local-test", "fixture")
		mustPlan(t, err)
		return m
	})
	if !strings.Contains(p.Partial["test"], "node --test exit 0") {
		t.Fatal("consumer did not run its test on both upstream files", p.Partial)
	}
}
