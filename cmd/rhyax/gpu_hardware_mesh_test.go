//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const gpuNode = "lab/gpu"

// Deliberately return a value after cancellation. The host must discard it
// even when the vendor implementation ignores cancellation.
func TestSensorWithdrawDuringRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	a := planNode(t, "reader", offline{})
	b := planNode(t, "source", offline{})
	pairPlan(t, a, b)
	started, returned := make(chan struct{}), make(chan struct{})
	first := true
	driver := sensorFunc(func(call context.Context) (c.Observation, error) {
		if first {
			first = false
			return coreObservation(), nil
		}
		close(started)
		<-call.Done()
		close(returned)
		return coreObservation(), nil
	})
	d, err := b.registerSensor(ctx, bridge.GPUCore, driver)
	mustPlan(t, err)
	defer b.peripherals.remove(d.Ref)
	out, err := b.action(ctx, request{Op: "allowPlan", Peer: a.host.Node, Devices: []string{d.Ref}})
	mustPlan(t, err)
	g := out.(bridge.Share)
	args, _ := json.Marshal(bridge.TextWork{Instruction: "读温度", Requires: c.Needs{Sample: bridge.GPUCore}})
	req := c.Request{ProtocolVersion: c.Version, From: a.host.Node, To: b.host.Node, TaskID: "live", GrantRef: g.ID, Provider: "host", Capability: bridge.PlanCapability, CapabilityVersion: 1, StepID: "sample", AttemptID: "01", PlanVersion: 1, MessageID: "msg", OperationID: bridge.PlanPrefix + "withdraw", ExpiresAt: time.Now().Add(time.Minute), Arguments: args}
	who := a.host.OwnerFor(req.TaskID)
	_, err = a.link.Send(ctx, who, req)
	mustPlan(t, err)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("driver never called")
	}
	mustPlan(t, b.host.WithdrawDevice(g.ID, d.Ref))
	select {
	case <-returned:
	case <-ctx.Done():
		t.Fatal("driver never cancelled")
	}
	for b.peripherals.snapshot()[0].Busy && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	rec, err := a.link.Query(ctx, who, req.Operation())
	mustPlan(t, err)
	if rec.Status != c.Cancelled || rec.Code != "resource_denied" || rec.Result != nil {
		t.Fatal("late result escaped", rec.Status, rec.Code)
	}
	if status := b.peripherals.snapshot()[0]; status.LastValidAt != 0 || status.Busy || !status.Online {
		t.Fatal("cancelled result changed sensor state")
	}
}

// Run a real station in its own process. Stdio is only the owner's console
// for pairing, grants and fault injection. All remote reads use the mesh.
func TestGPUHardwarePeer(t *testing.T) {
	if os.Getenv("RHYAX_GPU_PEER") != "1" {
		t.Skip("mesh helper")
	}
	dir := t.TempDir()
	b := planNodeAt(t, "gpu", offline{}, dir)
	ctx := t.Context()
	path := filepath.Join(dir, "extensions.json")
	mount := func(uuid string) func() {
		body, err := json.Marshal(extensionManifest{Sensors: []sensorBinding{{Driver: "nvidia-smi", Path: os.Getenv("RHYAX_GPU_SMI"), UUID: uuid}}})
		mustPlan(t, err)
		mustPlan(t, os.WriteFile(path, body, 0600))
		close, err := b.mountExtensions(ctx, path)
		mustPlan(t, os.Remove(path))
		mustPlan(t, err)
		return close
	}
	if absent := os.Getenv("RHYAX_GPU_ABSENT_UUID"); absent != "" {
		stop := mount(absent)
		devices := b.peripherals.snapshot()
		if len(devices) != 1 || devices[0].Online {
			t.Fatal("unbound GPU advertised online")
		}
		if raw, err := b.readPeripheral(ctx, devices[0].Ref, false); !errors.Is(err, c.ErrOffline) || len(raw) != 0 {
			t.Fatal("offline value")
		}
		stop()
	}
	stop := mount(os.Getenv("RHYAX_GPU_UUID"))
	defer func() { stop() }()
	addr := b.link.(*meshLink).Addr()
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var r request
		if err := in.Decode(&r); errors.Is(err, io.EOF) {
			return
		} else {
			mustPlan(t, err)
		}
		var result any = true
		var err error
		switch r.Op {
		case "drop":
			err = b.link.Close()
		case "rejoin":
			err = b.connect(dir, addr)
			result = b.fingerprint
		case "remount":
			stop()
			stop = mount(os.Getenv("RHYAX_GPU_UUID"))
			result = b.peripherals.snapshot()
		default:
			result, err = b.action(ctx, r)
		}
		mustPlan(t, err)
		mustPlan(t, out.Encode(result))
	}
}

func TestGPUHardwareMesh(t *testing.T) {
	uuid, path := os.Getenv("RHYAX_GPU_UUID"), os.Getenv("RHYAX_GPU_SMI")
	if uuid == "" && path == "" {
		t.Skip("local GPU not selected")
	}
	if uuid == "" || path == "" {
		t.Fatal("select one local GPU and nvidia-smi")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	exe, err := os.Executable()
	mustPlan(t, err)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestGPUHardwarePeer$")
	cmd.Env = append(os.Environ(), "RHYAX_GPU_PEER=1")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	mustPlan(t, err)
	out, err := cmd.StdoutPipe()
	mustPlan(t, err)
	mustPlan(t, cmd.Start())
	defer func() {
		in.Close()
		io.Copy(io.Discard, out)
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	enc, dec := json.NewEncoder(in), json.NewDecoder(out)
	console := func(r request, v any) {
		t.Helper()
		mustPlan(t, enc.Encode(r))
		var raw json.RawMessage
		mustPlan(t, dec.Decode(&raw))
		privatePath, _ := json.Marshal(path)
		if bytes.Contains(raw, []byte(uuid)) || bytes.Contains(raw, privatePath[1:len(privatePath)-1]) {
			t.Fatal("private binding exposed")
		}
		if v != nil {
			mustPlan(t, json.Unmarshal(raw, v))
		}
	}
	var devices []c.Peripheral
	console(request{Op: "probe.devices"}, &devices)
	if len(devices) != 1 || !devices[0].Online || devices[0].LastValidAt != 0 || bridge.DeviceCapability(devices[0]) != bridge.GPUTemperature {
		t.Fatal("GPU registration")
	}
	ref := devices[0].Ref
	a := planNode(t, "desk", offline{})
	invite, err := a.action(ctx, request{Op: "invite"})
	mustPlan(t, err)
	raw, err := json.Marshal(invite)
	mustPlan(t, err)
	var accepted json.RawMessage
	console(request{Op: "accept", Payload: raw}, &accepted)
	_, err = a.action(ctx, request{Op: "complete", Payload: accepted})
	mustPlan(t, err)
	pin := a.link.Pin(gpuNode)
	if pin == "" {
		t.Fatal("no paired identity")
	}
	grant := func(op string, refs ...string) bridge.Share {
		t.Helper()
		var g bridge.Share
		console(request{Op: op, Peer: a.host.Node, Devices: refs}, &g)
		return g
	}
	if len(grant("profile").Profile.Devices) != 0 {
		t.Fatal("public on pairing")
	}
	view := grant("profile", ref)
	var shares []bridge.Share
	mustPlan(t, a.host.Call(ctx, a.link, gpuNode, bridge.Share{Task: "directory"}, "share.list", nil, &shares))
	if len(shares) != 1 || len(shares[0].Profile.Devices) != 1 || !shares[0].Profile.Devices[0].ViewOnly || supportsNeed(*shares[0].Profile, bridge.GPUTemperature) {
		t.Fatal("status only")
	}
	args, _ := json.Marshal(bridge.TextWork{Instruction: "读取这台显卡的核心温度", Requires: c.Needs{Sample: bridge.GPUCore}})
	req := c.Request{ProtocolVersion: c.Version, From: a.host.Node, To: gpuNode, TaskID: "temperature", Provider: "host", Capability: bridge.PlanCapability, CapabilityVersion: 1, StepID: "core", AttemptID: "01", PlanVersion: 1, MessageID: "msg", OperationID: bridge.PlanPrefix + "read", ExpiresAt: time.Now().Add(time.Minute), Arguments: args}
	send := func(g bridge.Share) (c.Receipt, error) {
		req.GrantRef = g.ID
		return a.link.Send(ctx, a.host.OwnerFor(req.TaskID), req)
	}
	query := func() (c.Receipt, error) { return a.link.Query(ctx, a.host.OwnerFor(req.TaskID), req.Operation()) }
	if _, err := send(view); !errors.Is(err, c.ErrDenied) {
		t.Fatal("status allowed read", err)
	}
	if _, err := send(grant("allowPlan")); err == nil {
		t.Fatal("read without resource grant")
	}
	console(request{Op: "probe.devices"}, &devices)
	if devices[0].LastValidAt != 0 {
		t.Fatal("unauthorized sampling")
	}
	g := grant("allowPlan", ref)
	ready := func(want bool) {
		t.Helper()
		peers := a.available(ctx, req.TaskID, map[string]string{gpuNode: pin})
		ok := len(peers) == 1 && supportsNeed(peers[0].Resources, bridge.GPUTemperature) && !supportsNeed(peers[0].Resources, "sensor.temperature")
		if ok != want {
			t.Fatal("unexpected GPU availability", len(peers), want)
		}
	}
	ready(true)
	found, err := a.link.lookup(ctx, searchSpec{Kind: "plan", Tags: []string{"显卡温度"}})
	mustPlan(t, err)
	if len(found.Hints) != 1 || found.Hints[0].Node != gpuNode {
		t.Fatal("discover authorized GPU", found.Status)
	}
	t.Log("paired, private by default, view-only and unscoped reads denied, discovered by 显卡温度")
	rec, err := send(g)
	mustPlan(t, err)
	if rec.Status != c.Accepted {
		t.Fatal("admission", rec.Status)
	}
	console(request{Op: "drop"}, nil)
	ready(false)
	if _, err := query(); err == nil {
		t.Fatal("listener still reachable")
	}
	var rejoined string
	console(request{Op: "rejoin"}, &rejoined)
	if pin != rejoined {
		t.Fatal("identity changed")
	}
	wait := func() c.Observation {
		t.Helper()
		for until := time.Now().Add(8 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			r, err := query()
			mustPlan(t, err)
			if r.Status == c.Accepted && time.Now().Before(until) {
				continue
			}
			if r.Status != c.Committed || r.Result == nil || sampleProof(bridge.GPUCore, r.Result.Summary) == "" {
				t.Fatal("no valid GPU receipt", r.Status, r.Code)
			}
			var obs c.Observation
			mustPlan(t, json.Unmarshal([]byte(r.Result.Summary), &obs))
			if obs.SampledAt != nil || sampleProof("lab07.S3", r.Result.Summary) != "" {
				t.Fatal("fabricated fields")
			}
			return obs
		}
	}
	first := wait()
	ready(true)
	rec, err = send(g)
	mustPlan(t, err)
	if rec.Status != c.Committed {
		t.Fatal("duplicate admission")
	}
	console(request{Op: "probe.devices"}, &devices)
	if devices[0].LastValidAt != first.ObservedAt.UnixMilli() || devices[0].CheckedAt != devices[0].LastValidAt {
		t.Fatal("wrong timestamp or repeated sample")
	}
	req.OperationID += "2"
	req.MessageID += "2"
	req.StepID += "2"
	_, err = send(g)
	mustPlan(t, err)
	second := wait()
	if !second.ObservedAt.After(first.ObservedAt) {
		t.Fatal("stale reading")
	}
	t.Logf("listener down and restored with same pin, replay deduplicated, GPU %.0f °C, fresh %.0f °C", *first.Value, *second.Value)
	body, _ := json.Marshal(map[string]string{"ref": ref})
	console(request{Op: "probe.withdraw", ID: g.ID, Payload: body}, nil)
	ready(false)
	rec, err = query()
	mustPlan(t, err)
	if rec.Status != c.Cancelled || rec.Code != "resource_denied" || rec.Result != nil {
		t.Fatal("receipt after withdrawal", rec.Status, rec.Code)
	}
	req.OperationID += "3"
	req.MessageID += "3"
	req.StepID += "3"
	if _, err = send(g); err == nil {
		t.Fatal("revoked grant read again")
	}
	console(request{Op: "drop"}, nil)
	console(request{Op: "rejoin"}, nil)
	if _, err = send(g); err == nil {
		t.Fatal("connection restored withdrawn access")
	}
	old := grant("allowPlan", ref)
	console(request{Op: "remount"}, &devices)
	if len(devices) != 1 || devices[0].Ref == ref || !devices[0].Online {
		t.Fatal("replacement identity")
	}
	if _, err = send(old); err == nil {
		t.Fatal("new binding inherited permission")
	}
	t.Log("withdrawal removed receipts, survived reconnect, replacement requires a new grant")
}
