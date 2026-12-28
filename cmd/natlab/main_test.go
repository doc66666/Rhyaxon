package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/mesh"
)

func TestFourRoleProof(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	root := t.TempDir()
	host, lab := filepath.Join(root, "host"), filepath.Join(root, "lab")
	if err = mesh.InitLighthouse(host, addr); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(host, "lighthouse.json")
	if err = prepare(lab, "ASGD", mesh.TrialWindow, source); err != nil {
		t.Fatal(err)
	}
	if prepare(lab, "AS", time.Hour, source) == nil {
		t.Fatal("overwrote existing identities")
	}
	a, _ := os.ReadFile(source)
	b, _ := os.ReadFile(filepath.Join(lab, "D", "lighthouse.json"))
	if bytes.Equal(a, b) {
		t.Fatal("reused normal access")
	}
	roster, err := os.ReadFile(filepath.Join(lab, "natlab.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(host, "natlab.json"), roster, 0600); err != nil {
		t.Fatal(err)
	}
	var enrollment mesh.TrialEnrollment
	if err = json.Unmarshal(roster, &enrollment); err != nil || time.Until(enrollment.Until) < 24*time.Hour-time.Minute {
		t.Fatal("expected a full day for the trial")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- mesh.ServeLighthouse(ctx, host, addr, false) }()
	var wg sync.WaitGroup
	for _, role := range []string{"A", "S", "G", "D"} {
		wg.Go(func() {
			if err := run(filepath.Join(lab, role), "", "relay", "", 20*time.Second, 3*time.Second, 1, false); err != nil {
				t.Errorf("%s: %v", role, err)
			}
		})
	}
	wg.Wait()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(host, "natlab.json")); !os.IsNotExist(err) {
		t.Fatal("trial still enrolled after successful run")
	}
	if _, err = os.Stat(source); err != nil {
		t.Fatal("regular access removed", err)
	}
	f, err := os.Open(filepath.Join(lab, "A", "records.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	proofs := map[string]string{}
	closed := map[string]bool{}
	revoked := false
	for dec.More() {
		var x event
		if err := dec.Decode(&x); err != nil {
			t.Fatal(err)
		}
		if x.Kind == "finish-ack" {
			closed[x.Peer] = true
		}
		if x.Kind == "revoked" {
			revoked = true
		}
		if x.Kind == "sent" || x.Kind == "received" {
			if x.Path != "relay" || x.Bytes != fileSize || len(x.Hash) != 64 {
				t.Fatal("invalid proof", x)
			}
			proofs[x.Role+x.Peer+x.Kind] = x.Hash
		}
	}
	if len(closed) != 3 || !revoked {
		t.Fatal("missing shutdown evidence", closed, revoked)
	}
	for _, i := range "ASGD" {
		for _, j := range "ASGD" {
			if i == j {
				continue
			}
			sent := proofs[string(i)+string(j)+"sent"]
			if sent == "" || sent != proofs[string(j)+string(i)+"received"] {
				t.Errorf("missing proof %c->%c, got %d records", i, j, len(proofs))
			}
		}
	}
}

func TestExistingEntriesFinishWithoutRevoking(t *testing.T) {
	root := t.TempDir()
	host, dir := filepath.Join(root, "host"), filepath.Join(root, "lab")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	if err = mesh.InitLighthouse(host, addr); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(host, "lighthouse.json")
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = prepare(dir, "AS", mesh.TrialWindow, ""); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"natlab.json", "A/lighthouse.json", "S/lighthouse.json"} {
		if _, err = os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Fatal("unexpected enrollment", f, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- mesh.ServeLighthouse(ctx, host, addr, false) }()
	var wg sync.WaitGroup
	for _, role := range []string{"A", "S"} {
		wg.Go(func() {
			if err := run(filepath.Join(dir, role), source, "relay", "", 20*time.Second, 3*time.Second, 1, false); err != nil {
				t.Errorf("%s: %v", role, err)
			}
		})
	}
	wg.Wait()
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(dir, "A", "records.jsonl"))
	if err != nil || !bytes.Contains(log, []byte(`"pair-finished"`)) || bytes.Contains(log, []byte(`"revoked"`)) {
		t.Fatal("incorrect finish for existing entry", err)
	}
	if b, err := os.ReadFile(source); err != nil || !bytes.Equal(b, original) {
		t.Fatal("existing entry modified", err)
	}
}

func TestNoEarlyFinish(t *testing.T) {
	l := lab{batch: "sample", proofs: make(map[transfer]uint8), out: json.NewEncoder(io.Discard)}
	roles := []string{"A", "S"}
	tx := event{Role: "A", Peer: "S", Batch: "sample", Kind: "sent", Hash: strings.Repeat("a", 64), Bytes: fileSize, Path: "relay"}
	rx := tx
	rx.Kind, rx.Role, rx.Peer = "received", "S", "A"
	l.recordLocked(tx)
	l.recordLocked(rx)
	l.recordLocked(rx)
	if l.complete(roles, 1) {
		t.Fatal("one-way evidence ended the run")
	}
	tx.Peer, tx.Role, tx.Hash = "A", "S", strings.Repeat("b", 64)
	rx.Peer, rx.Role, rx.Hash, rx.Path = "S", "A", tx.Hash, "quic4"
	l.recordLocked(tx)
	l.recordLocked(rx)
	if l.complete(roles, 1) {
		t.Fatal("different paths accepted")
	}
	rx.Path = "relay"
	l.recordLocked(rx)
	if !l.complete(roles, 1) || l.complete(roles, 2) || l.complete(append(roles, "D"), 1) {
		t.Fatal("wrong completion threshold")
	}
}

func TestResumeWithoutResending(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "records.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	out := json.NewEncoder(f)
	const batch = "ABCDEFGHIJKL"
	for _, row := range []event{
		{Role: "A", Kind: "start-auto", Batch: batch},
		{Role: "A", Peer: "S", Kind: "sent", Path: "quic4", Bytes: fileSize, Hash: strings.Repeat("1", 64), Batch: batch},
		{Role: "S", Peer: "A", Kind: "received", Path: "quic4", Bytes: fileSize, Hash: strings.Repeat("1", 64), Batch: batch},
		{Role: "S", Peer: "A", Kind: "received", Path: "relay", Bytes: fileSize, Hash: strings.Repeat("2", 64), Batch: batch},
	} {
		if err = out.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	l := lab{profile: profile{Role: "A"}, mode: "auto"}
	if err = l.restore(path); err != nil || l.confirmed("S") != 1 || l.batch != batch {
		t.Fatal("did not resume confirmed transfers", err)
	}
	if err = requestFinish(dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "finish.batch")); err != nil || string(b) != batch {
		t.Fatal("wrong stop request", err)
	}
	if err = out.Encode(event{Role: "A", Kind: "revoked", Batch: batch}); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if l.restore(path) == nil {
		t.Fatal("restored revoked enrollment")
	}
}
