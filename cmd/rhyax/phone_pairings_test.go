package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
)

func TestOwnPhonePersistence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "phones")
	load := func(pin string) *mobileHub {
		m := &mobileHub{phoneFile: file, sessions: map[string]*mobileSession{}}
		m.station.Store(&station{fingerprint: pin, host: &bridge.Host{Node: "alice/desk"}})
		if err := m.restorePhones(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			for _, s := range m.sessions {
				s.cancel()
			}
		})
		return m
	}
	m := load("a")
	m.pending = &mobileTicket{mobileGrant: mobileGrant{ID: "p", Name: "test", Own: true, Studio: true, Write: true, Until: time.Now().Add(time.Minute).Unix()}, code: "123456789012", attempts: 2}
	w := httptest.NewRecorder()
	m.pair(w, "123456789012")
	var pair struct{ Token string }
	if json.Unmarshal(w.Body.Bytes(), &pair) != nil || pair.Token == "" {
		t.Fatalf("pair failed: %d", w.Code)
	}
	raw, err := os.ReadFile(file)
	if err != nil || bytes.Contains(raw, []byte(pair.Token)) {
		t.Fatal("missing pairing or raw token on disk")
	}
	if len(load("other").sessions) != 0 {
		t.Fatal("paired phone crossed identity change")
	}
	m = load("a")
	key := phoneDigest(pair.Token)
	if s := m.sessions[key]; s == nil || !s.Studio || !s.Write || s.Until != 0 {
		t.Fatal("phone did not stay paired")
	}
	if err := m.savePhonesLocked(key); err != nil {
		t.Fatal(err)
	}
	if len(load("a").sessions) != 0 {
		t.Fatal("phone restored after removal")
	}
}
