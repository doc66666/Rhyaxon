//go:build mesh

package main

import (
	"testing"
	"time"
)

func TestFileRelayCooldownFollowsTransport(t *testing.T) {
	now := time.Now()
	r := peerRecord{relayFailure: now}
	if !r.failedLeg(now.Add(-time.Second), now.Add(time.Second)) {
		t.Fatal("retried the failed path immediately")
	}
	if r.failedLeg(now.Add(time.Second), now.Add(2*time.Second)) {
		t.Fatal("replacement path inherited old cooldown")
	}
	if r.failedLeg(now.Add(-time.Second), now.Add(time.Minute)) {
		t.Fatal("stalled path never retried")
	}
}
