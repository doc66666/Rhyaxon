package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/extensions/devices/gpu"
)

// Only the trusted local launch manifest can construct a hardware binding.
type sensorBinding struct {
	Driver string `json:"driver"`
	Path   string `json:"path"`
	UUID   string `json:"uuid"`
}

type gpuDriver struct{ device *gpu.Thermometer }

func (g gpuDriver) Read(ctx context.Context) (c.Observation, error) {
	r, err := g.device.Read(ctx)
	if errors.Is(err, gpu.ErrBusy) {
		return c.Observation{}, c.ErrBusy
	}
	if err != nil {
		return c.Observation{}, err
	}
	return c.Observation{Device: r.Device, Source: r.Source, Unit: r.Unit, Value: r.Value, Quality: r.Quality, ObservedAt: r.ObservedAt}, nil
}

func (s *station) bindSensor(ctx context.Context, b sensorBinding) (c.Peripheral, error) {
	base := strings.ToLower(filepath.Base(b.Path))
	if b.Driver != "nvidia-smi" || (base != "nvidia-smi" && base != "nvidia-smi.exe") {
		return c.Peripheral{}, c.ErrInvalid
	}
	device, err := gpu.New(b.Path, b.UUID)
	if err != nil {
		return c.Peripheral{}, err
	}
	return s.registerSensor(ctx, bridge.GPUCore, gpuDriver{device})
}

func (s *station) registerSensor(ctx context.Context, alias string, driver c.SensorDriver) (c.Peripheral, error) {
	spec, ok := bridge.SensorFor(alias)
	if !ok || driver == nil {
		return c.Peripheral{}, c.ErrInvalid
	}
	p := &sensorProvider{owner: s.host.OwnerFor("directory"), spec: spec, driver: driver}
	// A missing device can come back without restarting the host. No
	// measurement from registration or the health loop is retained.
	online := p.Reconnect(ctx) == nil
	if err := ctx.Err(); err != nil {
		return c.Peripheral{}, err
	}
	return s.mountDevice(alias, 2, p, c.Peripheral{Sample: alias, Kind: spec.Kind, Source: spec.Source, Unit: spec.Unit, Online: online})
}

// The catalog owns local read grants and cancellation. Remote requests must
// first resolve the peer's grant to this exact registration in the host.
type sensorProvider struct {
	owner           c.Principal
	spec            bridge.SensorSpec
	driver          c.SensorDriver
	online, revoked atomic.Bool
}

func (p *sensorProvider) Revoke()     { p.revoked.Store(true); p.Disconnect() }
func (p *sensorProvider) Disconnect() { p.online.Store(false) }

func (p *sensorProvider) read(ctx context.Context) (c.Observation, error) {
	start := time.Now()
	obs, err := p.driver.Read(ctx)
	if ctx.Err() != nil {
		return c.Observation{}, ctx.Err()
	}
	if p.revoked.Load() {
		return c.Observation{}, c.ErrDenied
	}
	if err != nil {
		// Never forward vendor diagnostics, command paths or hardware IDs.
		for _, known := range []error{c.ErrBusy, c.ErrOffline, c.ErrInvalid, c.ErrUnsupported, context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, known) {
				return c.Observation{}, known
			}
		}
		return c.Observation{}, c.ErrOffline
	}
	if !p.spec.Valid(obs) || obs.ObservedAt.Before(start) {
		return c.Observation{}, c.ErrInvalid
	}
	return obs, nil
}

func (p *sensorProvider) Reconnect(ctx context.Context) error {
	if p.revoked.Load() {
		return c.ErrDenied
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var err error
	if health, ok := p.driver.(c.SensorHealth); ok {
		err = health.Check(ctx)
		if err != nil && !errors.Is(err, c.ErrBusy) {
			err = c.ErrOffline
		}
	} else {
		_, err = p.read(ctx)
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if p.revoked.Load() {
		return c.ErrDenied
	}
	if !errors.Is(err, c.ErrBusy) && !errors.Is(err, context.Canceled) {
		p.online.Store(err == nil)
	}
	return err
}

func (p *sensorProvider) List(ctx context.Context, owner c.Principal) ([]c.Capability, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.revoked.Load() || owner != p.owner {
		return nil, nil
	}
	return []c.Capability{{Name: "device.read", Provider: p.spec.Device, Version: 2, Kind: "read", Scope: "owner", Online: p.online.Load(),
		InputSchema:  json.RawMessage(`{"type":"object","required":["device"],"properties":{"device":{"type":"string"}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["device","source","unit","quality","value","observedAt"],"properties":{"device":{"type":"string"},"source":{"type":"string"},"unit":{"type":"string"},"quality":{"enum":["valid","missing"]},"value":{"type":["number","null"]},"observedAt":{"type":"string","format":"date-time"},"sampledAt":{"type":"string","format":"date-time"}},"additionalProperties":false}`)}}, nil
}

func (p *sensorProvider) Invoke(ctx context.Context, owner c.Principal, r c.Request) (c.Result, error) {
	if owner != p.owner || p.revoked.Load() || r.Provider != p.spec.Device || r.Capability != "device.read" || r.CapabilityVersion != 2 {
		return c.Result{}, c.ErrDenied
	}
	if err := c.ValidateLocalRead(owner, r, time.Now()); err != nil {
		return c.Result{}, err
	}
	var q c.DeviceQuery
	if decodeLocal(r.Arguments, &q) != nil || q.Device != p.spec.Device {
		return c.Result{}, c.ErrInvalid
	}
	if !p.online.Load() {
		return c.Result{}, c.ErrOffline
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	obs, err := p.read(ctx)
	if err != nil {
		if !errors.Is(err, c.ErrBusy) && !errors.Is(err, context.Canceled) {
			p.Disconnect()
		}
		return c.Result{}, err
	}
	data, err := json.Marshal(obs)
	return c.Result{Data: data}, err
}
