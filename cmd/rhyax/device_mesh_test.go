//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestDeviceMeshLifecycle(t *testing.T) {
	ctx := t.Context()
	a := planNode(t, "leader", offline{})
	dir := t.TempDir()
	e, err := rhyax.New("", offline{})
	mustPlan(t, err)
	defer e.Close()
	b := localStation(e, "lab/sensor")
	mustPlan(t, b.connect(dir, "127.0.0.1:0"))
	defer func() { b.link.Close() }()
	pairPlan(t, a, b)
	d := demoRegister(t, b)
	grant := func(op string, refs ...string) bridge.Share {
		t.Helper()
		out, err := b.action(ctx, request{Op: op, Peer: a.host.Node, Devices: refs})
		mustPlan(t, err)
		return out.(bridge.Share)
	}
	if len(grant("profile").Profile.Devices) != 0 {
		t.Fatal("public by default")
	}
	view := grant("profile", d.Ref)
	var shares []bridge.Share
	mustPlan(t, a.host.Call(ctx, a.link, b.host.Node, bridge.Share{Task: "directory"}, "share.list", nil, &shares))
	if len(shares) != 1 || len(shares[0].Profile.Devices) != 1 || !shares[0].Profile.Devices[0].ViewOnly {
		t.Fatal("status grant")
	}
	args, _ := json.Marshal(bridge.TextWork{Instruction: "测温", Requires: c.Needs{Devices: []string{d.Ref}}})
	req := c.Request{ProtocolVersion: c.Version, From: a.host.Node, To: b.host.Node, TaskID: "lab07", Provider: "host", Capability: bridge.PlanCapability, CapabilityVersion: 1, StepID: "sample", AttemptID: "01", PlanVersion: 1, MessageID: "msg", OperationID: bridge.PlanPrefix + "read", ExpiresAt: time.Now().Add(time.Minute), Arguments: args}
	send := func(g bridge.Share) (c.Receipt, error) {
		req.GrantRef = g.ID
		return a.link.Send(ctx, a.host.OwnerFor(req.TaskID), req)
	}
	if _, err := send(view); !errors.Is(err, c.ErrDenied) {
		t.Fatal("status allowed sample", err)
	}
	if _, err := send(grant("allowPlan")); err == nil {
		t.Fatal("plain plan allowed sample")
	}
	g := grant("allowPlan", d.Ref)
	pins := map[string]string{b.host.Node: a.link.Pin(b.host.Node)}
	ready := func(want bool) {
		t.Helper()
		peers := a.available(ctx, req.TaskID, pins)
		step := c.PlanStep{Node: b.host.Node, Requires: &c.Needs{Devices: []string{d.Ref}}}
		if (len(eligible(peers, step, time.Now())) > 0) != want {
			t.Fatal("eligibility", want, peers)
		}
	}
	ready(true)
	p, err := b.peripherals.acquire(d.Ref, false)
	mustPlan(t, err)
	ready(false)
	if _, err := send(g); err == nil {
		t.Fatal("busy")
	}
	mustPlan(t, b.peripherals.release(p, nil, false))
	p.probe.Disconnect()
	if _, err := b.sampleDevice(ctx, d.Ref); err == nil {
		t.Fatal("probe down")
	}
	ready(false)
	mustPlan(t, b.peripherals.check(ctx, d.Ref))
	ready(true)
	// Drop the actual listener after admission, before collecting a result.
	// The accepted operation belongs to its grant, not to the socket.
	rec, err := send(g)
	mustPlan(t, err)
	if rec.Status != c.Accepted {
		t.Fatal(rec)
	}
	addr := b.link.(*meshLink).Addr()
	mustPlan(t, b.link.Close())
	ready(false)
	mustPlan(t, b.connect(dir, addr))
	if b.fingerprint != pins[b.host.Node] {
		t.Fatal("pin changed")
	}
	// A reconnected endpoint may still be sampling. Query the accepted
	// operation independently of eligibility for another assignment.
	query := func() (c.Receipt, error) { return a.link.Query(ctx, a.host.OwnerFor(req.TaskID), req.Operation()) }
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		rec, err = query()
		mustPlan(t, err)
		if rec.Status == c.Committed {
			break
		}
		if rec.Status != c.Accepted || time.Now().After(until) {
			t.Fatal(rec)
		}
	}
	ready(true)
	stamp := b.peripherals.snapshot()[0].LastValidAt
	if stamp == 0 {
		t.Fatal("no sample")
	}
	if rec, err = send(g); err != nil || rec.Status != c.Committed || b.peripherals.snapshot()[0].LastValidAt != stamp {
		t.Fatal("replay", rec, err)
	}
	b.host.Revoke(g.ID)
	ready(false)
	if _, err = query(); err == nil {
		t.Fatal("old receipt")
	}
	if _, err = send(g); err == nil {
		t.Fatal("old grant")
	}
	g = grant("allowPlan", d.Ref)
	ready(true)
	mustPlan(t, b.peripherals.remove(d.Ref))
	replacement := demoRegister(t, b)
	if replacement.Ref == d.Ref {
		t.Fatal("stale identity")
	}
	ready(false)
	if _, err = send(g); err == nil {
		t.Fatal("replacement inherited access")
	}
	// Revoke the peer itself with a still-live plan grant, then restart
	// the mesh transport. An address alone must never restore trust.
	fresh := grant("allowPlan", replacement.Ref)
	req.Arguments, _ = json.Marshal(bridge.TextWork{Instruction: "read", Requires: c.Needs{Devices: []string{replacement.Ref}}})
	mustPlan(t, b.link.(*meshLink).RevokePeer(a.host.Node))
	if _, err = send(fresh); err == nil {
		t.Fatal("revoked pin")
	}
	mustPlan(t, b.link.Close())
	mustPlan(t, b.connect(dir, addr))
	if _, ok := b.link.Identity(a.host.Node); ok {
		t.Fatal("revoked pairing restored")
	}
	if _, err = send(fresh); err == nil {
		t.Fatal("restart restored grant")
	}
}

func TestDeviceMeshNavigator(t *testing.T) {
	ctx := t.Context()
	a := planNode(t, "sinan", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Capabilities != nil {
			return "", errors.New("network inherited owner tools")
		}
		if in.Role == "navigator" {
			var data struct{ Devices []c.Resources }
			if json.Unmarshal([]byte(in.Goal), &data) != nil {
				return "", errors.New("roster")
			}
			for _, node := range data.Devices {
				for _, d := range node.Devices {
					if d.Online && !d.Busy && !d.ViewOnly && d.Source == "simulated" && node.Slots > 0 {
						return `{"steps":[{"id":"read","node":"` + node.Node + `","check":"采集模拟读数","requires":{"devices":["` + d.Ref + `"]}},{"id":"review","node":"lab/review","check":"复核模拟读数","depends":["read"]}]}`, nil
					}
				}
			}
			return "", errors.New("no device")
		}
		if !strings.Contains(in.Goal, "S3=29.9") {
			return "", errors.New("no evidence")
		}
		return `{"answer":"S3=29.9"}`, nil
	}))
	b := planNode(t, "sensor", offline{})
	pairPlan(t, a, b)
	d := demoRegister(t, b)
	_, err := b.action(ctx, request{Op: "allowPlan", Peer: a.host.Node, Devices: []string{d.Ref}})
	mustPlan(t, err)
	review := planNode(t, "review", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		var job bridge.TextWork
		var r c.Reading
		if in.Capabilities != nil || strings.Contains(in.Goal, d.Ref) || json.Unmarshal([]byte(in.Goal), &job) != nil || len(job.Inputs) != 1 || json.Unmarshal([]byte(job.Inputs["read"]), &r) != nil || r.Source != "simulated" || r.Value == nil || *r.Value != 29.9 {
			return "", errors.New("bad handoff")
		}
		return "S3=29.9", nil
	}))
	grantPlan(t, a, review, "review")
	payload, _ := json.Marshal(planInput{Goal: "请用模拟探头读取实验 07 的 S3，交给复核设备检查。", Peers: []string{b.host.Node, review.host.Node}})
	_, err = a.action(ctx, request{Op: "plan", Payload: payload})
	mustPlan(t, err)
	v := a.plans.items[0]
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(15 * time.Second):
		t.Fatal("stalled", v.snapshot())
	}
	out := v.snapshot()
	if out.Phase != "completed" || out.Answer != "S3=29.9" {
		t.Fatal(out)
	}
}
