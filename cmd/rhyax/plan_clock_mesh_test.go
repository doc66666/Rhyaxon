//go:build mesh

package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
)

func TestProjectClockOnlyOwnDeviceSync(t *testing.T) {
	ctx := t.Context()
	owner := freshID("u-")
	worker := enrolledStation(t, owner+"/"+freshID("d-"), offline{})
	for _, tc := range []struct {
		op, subject string
		own         bool
	}{{"inviteOwn", owner, true}, {"invite", freshID("u-"), false}} {
		peer := enrolledStation(t, tc.subject+"/"+freshID("d-"), offline{})
		inv, err := worker.action(ctx, request{Op: tc.op})
		mustPlan(t, err)
		raw, err := json.Marshal(inv)
		mustPlan(t, err)
		acc, err := peer.action(ctx, request{Op: "accept", Payload: raw})
		mustPlan(t, err)
		ack, err := json.Marshal(acc)
		mustPlan(t, err)
		_, err = worker.action(ctx, request{Op: "complete", Payload: ack})
		mustPlan(t, err)
		link := peer.link.(*meshLink)
		var digest string
		for range 2 {
			var ans syncAnswer
			start := time.Now().UnixMilli()
			mustPlan(t, link.control(ctx, worker.host.Node, "directory.sync", syncQuery{digest}, &ans))
			if tc.own {
				if ans.WorkerTime < start || ans.WorkerTime > time.Now().UnixMilli() {
					t.Fatal("missing current worker sample")
				}
			} else if ans.WorkerTime != 0 {
				t.Fatal("clock disclosed to a different user")
			}
			digest = ans.Digest
		}
	}
}

func TestProjectClockSkew(t *testing.T) {
	start := time.Unix(100, 0)
	ms := time.Millisecond
	for _, tc := range []struct {
		name             string
		rtt, clock, want time.Duration
	}{
		{"lagging", 100 * ms, -4 * time.Second, 4100 * ms},
		{"small", 100 * ms, 20 * ms, 0},
		{"ahead", 100 * ms, time.Second, 0},
		{"too slow", 2 * time.Second, -2 * time.Second, 0},
		{"skew outside window", 100 * ms, -5 * time.Second, 0},
		{"invalid interval", -ms, -time.Second, 0},
		{"older worker", ms, -100 * time.Second, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			end := start.Add(tc.rtt)
			sample := start.Add(tc.clock)
			got := projectClockLag(start, end, sample.UnixMilli())
			if got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
			if got != 0 {
				if left := end.Add(bridge.ProjectLease - got).Sub(sample); left > bridge.ProjectLease || left <= 0 {
					t.Fatalf("lease outside worker limit: %v", left)
				}
			}
		})
	}
}

func TestProjectClockBoundToFreshPeer(t *testing.T) {
	r := &peerRecord{pin: "key", synced: time.Now(), leaseLag: 4 * time.Second}
	link := &meshLink{pool: &peerPool{history: map[string]*peerRecord{"worker": r}}}
	if link.projectLeaseLag("worker", "key") != r.leaseLag {
		t.Fatal("missing measured lag")
	}
	if link.projectLeaseLag("worker", "other") != 0 || link.projectLeaseLag("other", "key") != 0 {
		t.Fatal("peer identity changed")
	}
	r.synced = time.Now().Add(-directoryTTL)
	if link.projectLeaseLag("worker", "key") != 0 {
		t.Fatal("sample expired")
	}
}
