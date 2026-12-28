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
)

type sensorFunc func(context.Context) (c.Observation, error)

func (f sensorFunc) Read(ctx context.Context) (c.Observation, error) { return f(ctx) }

func coreObservation() c.Observation {
	zero := 0.0
	return c.Observation{Device: bridge.GPUCore, Source: "nvidia-smi", Unit: "°C", Quality: "valid", Value: &zero, ObservedAt: time.Now().UTC()}
}

func TestSensorRegistry(t *testing.T) {
	ctx := t.Context()
	s := &station{host: &bridge.Host{Owner: "lab", Node: "lab/pc"}}
	var mode string
	var calls int
	driver := sensorFunc(func(context.Context) (c.Observation, error) {
		calls++
		o := coreObservation()
		switch mode {
		case "missing":
			o.Value = nil
			o.Quality = "missing"
		case "busy":
			return o, c.ErrBusy
		case "offline":
			return o, errors.New("vendor failure with private identifiers")
		case "stale":
			o.ObservedAt = o.ObservedAt.Add(-time.Minute)
		}
		return o, nil
	})
	d, err := s.registerSensor(ctx, bridge.GPUCore, driver)
	if err != nil || !d.Online || d.LastValidAt != 0 {
		t.Fatal("mount", err)
	}
	defer s.peripherals.remove(d.Ref)
	if _, err := s.sampleDevice(ctx, d.Ref); !errors.Is(err, c.ErrDenied) || calls != 1 {
		t.Fatal("physical driver used for lab correction")
	}
	q := localRead{Capability: "device.read", Provider: bridge.GPUCore, Version: 1, Arguments: json.RawMessage(`{"device":"gpu-core"}`)}
	if _, err := s.read(ctx, q); !errors.Is(err, c.ErrInvalid) {
		t.Fatal("accepted v1")
	}
	q.Version = 2
	p, err := s.read(ctx, q)
	if err != nil || !strings.Contains(string(p.Result.Data), `"value":0`) || sampleProof(bridge.GPUCore, string(p.Result.Data)) == "" {
		t.Fatal("zero rejected", err)
	}
	last := s.peripherals.snapshot()[0].LastValidAt
	if last == 0 {
		t.Fatal("valid time")
	}
	q.Arguments = json.RawMessage(`{"device":"gpu-core","uuid":"override"}`)
	if _, err := s.read(ctx, q); !errors.Is(err, c.ErrInvalid) || calls != 2 {
		t.Fatal("driver binding override")
	}
	mode = "missing"
	args, _ := json.Marshal(map[string]string{"ref": d.Ref})
	out, err := s.agentCapability(ctx, "invoke_capability", args)
	if err != nil || !strings.Contains(out, `"value":null`) || sampleProof(bridge.GPUCore, out) != "" || s.peripherals.snapshot()[0].LastValidAt != last {
		t.Fatal("missing misreported", err)
	}
	mode = "busy"
	if data, err := s.readPeripheral(ctx, d.Ref, false); len(data) > 0 || !errors.Is(err, c.ErrBusy) || !s.peripherals.snapshot()[0].Online {
		t.Fatal("busy treated as offline", err)
	}
	mode = "offline"
	if data, err := s.readPeripheral(ctx, d.Ref, false); len(data) > 0 || err != c.ErrOffline || s.peripherals.snapshot()[0].Online {
		t.Fatal("failure leaked details or cached result", err)
	}
	mode = "stale"
	if err := s.peripherals.check(ctx, d.Ref); err != c.ErrInvalid {
		t.Fatal("accepted stale observation", err)
	}
	mode = ""
	if err := s.peripherals.check(ctx, d.Ref); err != nil {
		t.Fatal(err)
	}
	if got := s.peripherals.snapshot()[0]; !got.Online || got.Busy || got.LastValidAt != last {
		t.Fatal("recovery supplied a cached reading")
	}
	port, _ := s.delegatedResources(nil, bridge.TextWork{GrantedDevices: []c.Peripheral{d}, DeviceAllowed: func(ref string, _ bool) bool { return ref == d.Ref }})
	if raw, err := port.Call(ctx, "invoke_capability", args); err != nil || sampleProof(bridge.GPUCore, raw) == "" {
		t.Fatal("delegation", err)
	}
}

func TestSensorScope(t *testing.T) {
	d := c.Peripheral{Sample: bridge.GPUCore, Kind: "sensor.temperature", Source: "nvidia-smi", Ref: "ref", Unit: "°C", Online: true, CheckedAt: time.Now().UnixMilli()}
	now := time.Now()
	a := c.Resources{Node: "lab/a", Subject: "lab", Fingerprint: "pin", Expires: now.Add(time.Minute), Online: true, Slots: 1, Devices: []c.Peripheral{d}}
	b := a
	b.Node = "lab/b"
	n := c.Needs{Sample: bridge.GPUCore}
	if opts := eligible([]candidate{{Resources: b}, {Resources: a}}, c.PlanStep{Node: a.Node, Requires: &n}, now); len(opts) != 1 || opts[0].Node != a.Node {
		t.Fatal("substituted another GPU")
	}
	if equivalentSamples([]swarmRequest{{Kind: "consult", Node: a.Node, Requires: n}, {Kind: "consult", Node: b.Node, Requires: n}}) {
		t.Fatal("raced different GPUs")
	}
	if !supportsNeed(a, bridge.GPUTemperature) || supportsNeed(a, "sensor.temperature") {
		t.Fatal("capability separation")
	}
	for _, mutate := range []func(*c.Peripheral){
		func(p *c.Peripheral) { p.Source = "simulated" }, func(p *c.Peripheral) { p.Sample = "lab07.S3" },
		func(p *c.Peripheral) { p.Source = "untrusted" }, func(p *c.Peripheral) { p.Unit = "F" },
	} {
		x := d
		mutate(&x)
		if len(bridge.DeviceView([]c.Peripheral{x}, false)) != 0 {
			t.Fatal("forged metadata")
		}
	}
	for _, mutate := range []func(*c.Observation){
		func(o *c.Observation) { o.Device = "lab07.S5" }, func(o *c.Observation) { o.Value = nil },
		func(o *c.Observation) { o.Quality = "missing" }, func(o *c.Observation) { o.SampledAt = &o.ObservedAt },
	} {
		o := coreObservation()
		mutate(&o)
		raw, _ := json.Marshal(o)
		if sampleProof(bridge.GPUCore, string(raw)) != "" {
			t.Fatal("forged observation")
		}
	}
	a.Tags = []string{"显卡温度"}
	for _, devices := range [][]c.Peripheral{nil, bridge.DeviceView([]c.Peripheral{d}, true)} {
		a.Devices = devices
		if bridge.HasCapabilities(a, []string{"显卡温度"}) || supportsNeed(a, bridge.GPUTemperature) {
			t.Fatal("tag bypassed grant")
		}
	}
}
