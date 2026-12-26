package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
)

type catalogProbe struct{ *ct.ReadProvider }

func (p catalogProbe) Reconnect(context.Context) error { return nil }
func (p catalogProbe) Disconnect()                     {}
func (p catalogProbe) Revoke()                         { p.Revoked.Store(true) }

func TestLocalCatalogHandoff(t *testing.T) {
	l := ct.Load(t)
	s := &station{host: &bridge.Host{Owner: l.Owner.Subject, Node: l.Owner.Node}}
	const addr = "127.0.0.1:47831"
	api := s.handler(nil, addr)
	send := func(body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://"+addr+"/api/station", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	list := func(n int) {
		t.Helper()
		var got []c.Capability
		if err := json.Unmarshal(send(`{"op":"capabilities"}`, 200), &got); err != nil || len(got) != n {
			t.Fatal(got, err)
		}
		if n == 2 && (got[0].Name != "learning.search" || got[1].Name != "device.read") {
			t.Fatal(got)
		}
	}
	list(0)
	unmount, err := s.mountGuides(t.Context(), filepath.Join(l.Dir, "guides.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer unmount()
	list(1)
	raw, _ := json.Marshal(l.Reading)
	p := s.host.OwnerFor("directory")
	dev := &ct.ReadProvider{Owner: p, Item: l.Capability("device.read"), Reply: c.Result{Data: raw}}
	revoke, err := s.catalog.Mount(bridge.ReadGrant{Principal: p, Provider: l.Reading.Device, Capability: "device.read", Version: 1, ExpiresAt: time.Now().Add(time.Minute)}, dev)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	list(2)
	read := func(name string, args any) string {
		item := l.Capability(name)
		payload, _ := json.Marshal(args)
		msg, _ := json.Marshal(map[string]any{"op": "read", "payload": localRead{Provider: item.Provider, Capability: name, Version: 1, Arguments: payload}})
		return string(msg)
	}
	search := read("learning.search", l.Query)
	verify := func() {
		var q c.Proposal
		if err := json.Unmarshal(send(search, 200), &q); err != nil || q.Result == nil || q.Pending != nil || len(q.Result.Sources) != 2 {
			t.Fatal(q, err)
		}
		for i, want := range l.ExpectedSources {
			if q.Result.Sources[i].Source != want {
				t.Fatal(q.Result.Sources)
			}
		}
	}
	verify()
	sample := read("device.read", c.DeviceQuery{Device: l.Reading.Device})
	// Catalog membership alone does not authorize peripheral reads.
	send(sample, 400)
	revoke()
	registered, err := s.mountDevice(l.Reading.Device, 1, catalogProbe{dev}, c.Peripheral{
		Sample: "lab07." + l.Reading.SampleID, Source: l.Reading.Source, Unit: l.Reading.Unit, Online: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(send(sample, 200), raw) {
		t.Fatal("missing reading")
	}
	send(`{"op":"read","peer":"B/node","payload":{}}`, 400)
	send(`{"op":"read","payload":{"from":"A/workstation"}}`, 400)
	send(`{"op":"read","payload":{"path":"unapproved"}}`, 400)
	send(`{"op":"read","payload":{"provider":"receiver","capability":"artifact.import","version":1}}`, 400)
	if err := s.peripherals.remove(registered.Ref); err != nil {
		t.Fatal(err)
	}
	list(1)
	send(sample, 400)
	if dev.Calls.Load() != 1 {
		t.Fatal("unexpected device calls")
	}
	verify()
	unmount()
	list(0)
	send(search, 400)
}

func TestGuideManifestIsLocalAndAtomic(t *testing.T) {
	s := &station{host: &bridge.Host{Owner: "a", Node: "a/pc"}}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.md"), []byte("## 1.1\nexample"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "manifest.json")
	for _, raw := range []string{
		`{"collection":"a","current":"v","guides":{"v":"../escape.md"}}`,
		`{"collection":"a","current":"v","guides":{"v":"ok.md","old":"missing.md"}}`,
		`{"collection":"a","current":"v","guides":{"v":"ok.md"},"extra":true}`,
		`{"collection":"a","current":"bad","guides":{"v":"ok.md"}}`,
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.mountGuides(t.Context(), path); err == nil {
			t.Fatal("unexpected mount")
		}
		if items, _ := s.catalog.List(t.Context(), s.host.OwnerFor("directory")); len(items) != 0 {
			t.Fatal(items)
		}
	}
}
