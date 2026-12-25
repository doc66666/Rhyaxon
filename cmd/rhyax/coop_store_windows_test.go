//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCoopShortWindowsReader(t *testing.T) {
	dir := t.TempDir()
	b := coopBook{dir: dir}
	b.state.Local = "before"
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "collaboration.json")
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(45 * time.Millisecond)
		reader.Close()
		close(released)
	}()
	b.state.Local = "after"
	err = b.save()
	<-released
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	var got coopState
	if err != nil || json.Unmarshal(raw, &got) != nil || got.Local != "after" {
		t.Fatal("new state missing", err)
	}
}
