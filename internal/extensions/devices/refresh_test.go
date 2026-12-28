package devices_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestCanceledRefreshKeepsLastObservation(t *testing.T) {
	s := start(t)
	owner := s.lab.Owner
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.write(t, "mode", "pause-list")
	done := make(chan error, 1)
	go func() { done <- s.probe.Reconnect(ctx) }()
	deadline := time.Now().Add(4 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(s.cmd.Dir, "listed")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("simulator did not begin discovery")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	s.write(t, "mode", "")
	check := func(online bool) {
		t.Helper()
		if err := s.probe.Reconnect(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		got, err := s.probe.List(t.Context(), owner)
		if err != nil || len(got) != 1 || got[0].Online != online {
			t.Fatalf("want online=%t, list=%v err=%v", online, got, err)
		}
	}
	check(true)
	if _, err := s.probe.Invoke(t.Context(), owner, s.req); err != nil {
		t.Fatal(err)
	}
	s.write(t, "mode", "no-tool")
	if err := s.probe.Reconnect(t.Context()); !errors.Is(err, c.ErrUnsupported) {
		t.Fatalf("driver failure: %v", err)
	}
	check(false)
}

func TestSampleIDSchemaLength(t *testing.T) {
	s := start(t)
	for _, id := range []string{strings.Repeat("A", 64), strings.Repeat("测", 22), strings.Repeat("测", 64), strings.Repeat("测", 65)} {
		reading := s.lab.Reading
		reading.SampleID = id
		data, err := json.Marshal(reading)
		if err != nil {
			t.Fatal(err)
		}
		s.write(t, "sample.json", string(data))
		if len([]rune(id)) > 64 {
			rejected(t, s.probe, s.lab.Owner, s.req, c.ErrInvalid)
			continue
		}
		result, err := s.probe.Invoke(t.Context(), s.lab.Owner, s.req)
		var got c.Reading
		if err != nil || json.Unmarshal(result.Data, &got) != nil || got.SampleID != id {
			t.Fatalf("sample ID with %d characters: %s err=%v", len([]rune(id)), result.Data, err)
		}
	}
}
