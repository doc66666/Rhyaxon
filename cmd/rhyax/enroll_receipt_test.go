package main

import (
	"context"
	"errors"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestPendingReceiptRecovery(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	r := enrollmentReceipt{peer: "origin", reply: "signed", until: time.Now().Add(time.Hour)}
	r.send = func(context.Context) bool {
		close(started)
		<-release
		return false
	}
	result := make(chan any, 1)
	go func() {
		value, _ := r.retry(context.Background())
		result <- value
	}()
	<-started
	if !r.pending() {
		t.Fatal("missing reply while sending")
	}
	if _, err := r.retry(context.Background()); !errors.Is(err, c.ErrConflict) {
		t.Fatal("concurrent retries should not send a second reply")
	}
	close(release)
	if value := <-result; value != "signed" || !r.pending() {
		t.Fatal("could not recover original signed reply")
	}
	r.observe([]localPeer{
		{VisiblePeer: c.VisiblePeer{Node: "other", Online: true}, Connected: true},
		{VisiblePeer: c.VisiblePeer{Node: "origin", Online: true}},
	})
	if !r.pending() {
		t.Fatal("unrelated device or a cached route cleared the reply")
	}
	r.send = func(context.Context) bool { return true }
	if value, err := r.retry(context.Background()); err != nil || value != nil || r.pending() {
		t.Fatal("successful retry should clear the reply")
	}
	if value, err := r.retry(context.Background()); err != nil || value != nil {
		t.Fatal("previously delivered retry was not idempotent")
	}
}

func TestReceiptExpiryAndManualReturn(t *testing.T) {
	r := enrollmentReceipt{peer: "origin", reply: "signed", until: time.Now().Add(-time.Second)}
	if r.pending() || r.reply != nil {
		t.Fatal("expired reply retained")
	}
	if _, err := r.retry(context.Background()); !errors.Is(err, c.ErrConflict) {
		t.Fatal("expired reply reported delivered")
	}
	r.until, r.reply = time.Now().Add(time.Hour), "signed"
	r.observe([]localPeer{{VisiblePeer: c.VisiblePeer{Node: "origin", Online: true}, Connected: true}})
	if r.pending() {
		t.Fatal("manual return was not noticed")
	}
}
