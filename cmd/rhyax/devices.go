package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/extensions/devices"
)

// The host keeps the registration. Model calls cannot choose executable,
// credentials, principal, task grant or an arbitrary remote destination.
type deviceRegistry struct {
	mu      sync.Mutex
	entries map[string]*registeredDevice
}
type registeredDevice struct {
	checking chan struct{}
	info     c.Peripheral
	provider string
	version  uint32
	probe    managedDevice
	unmount  func()
}

type managedDevice interface {
	c.Provider
	Reconnect(context.Context) error
	Disconnect()
	Revoke()
}

func (d *deviceRegistry) snapshot() []c.Peripheral {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []c.Peripheral
	for _, p := range d.entries {
		out = append(out, p.info)
	}
	return bridge.DeviceView(out, false)
}
func (s *station) registerDemo(ctx context.Context) (c.Peripheral, error) {
	return s.registerPoint(ctx, "S3")
}
func (s *station) registerPoint(ctx context.Context, point string) (c.Peripheral, error) {
	exe, err := os.Executable()
	if err != nil {
		return c.Peripheral{}, err
	}
	if point != "S3" && point != "S5" {
		return c.Peripheral{}, c.ErrInvalid
	}
	return s.registerProbe(ctx, point, devices.Command{Path: exe, Dir: filepath.Dir(exe), Args: []string{"--rhyaxon-lab07-simulator", point}})
}
func (s *station) registerProbe(ctx context.Context, point string, cmd devices.Command) (c.Peripheral, error) {
	owner := s.host.OwnerFor("directory")
	id := probeSample(point).Device
	p, err := devices.Register(ctx, id, owner, cmd, nil)
	if err != nil {
		return c.Peripheral{}, err
	}
	info := c.Peripheral{Sample: "lab07." + point, Kind: "sensor.temperature", Unit: "°C", Source: "simulated", Online: true}
	return s.mountDevice(id, 1, p, info)
}

func (s *station) mountDevice(id string, version uint32, p managedDevice, info c.Peripheral) (c.Peripheral, error) {
	d := &s.peripherals
	d.mu.Lock()
	defer d.mu.Unlock()
	unmount, err := s.catalog.Mount(bridge.ReadGrant{Principal: s.host.OwnerFor("directory"), Provider: id, Capability: "device.read", Version: version}, p)
	if err != nil {
		p.Revoke()
		return c.Peripheral{}, err
	}
	if d.entries == nil {
		d.entries = make(map[string]*registeredDevice)
	}
	info.Ref, info.CheckedAt = rand.Text(), time.Now().UnixMilli()
	d.entries[info.Ref] = &registeredDevice{info: info, provider: id, version: version, probe: p, unmount: unmount}
	return info, nil
}
func (d *deviceRegistry) remove(ref string) error {
	d.mu.Lock()
	p := d.entries[ref]
	if p != nil {
		delete(d.entries, ref)
		p.finishCheck()
	}
	d.mu.Unlock()
	if p == nil {
		return c.ErrDenied
	}
	p.unmount()
	p.probe.Revoke()
	return nil
}
func (d *deviceRegistry) acquire(ref string, check bool) (*registeredDevice, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.acquireLocked(ref, check)
}
func (d *deviceRegistry) acquireLocked(ref string, check bool) (*registeredDevice, error) {
	p := d.entries[ref]
	if p == nil || p.info.ViewOnly {
		return nil, c.ErrDenied
	}
	if p.info.Busy || p.checking != nil {
		return nil, c.ErrConflict
	}
	if !check && (!p.info.Online || time.Since(time.UnixMilli(p.info.CheckedAt)) > 45*time.Second) {
		return nil, c.ErrOffline
	}
	if check {
		p.checking = make(chan struct{})
	} else {
		p.info.Busy = true
	}
	return p, nil
}

// Health probes serialize access to the driver, but do not reserve a work
// slot. A real sample waits for the check and rechecks freshness and access.
func (p *registeredDevice) finishCheck() {
	if p.checking != nil {
		close(p.checking)
		p.checking = nil
	}
}
func (d *deviceRegistry) acquireRead(ctx context.Context, ref string) (*registeredDevice, error) {
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		d.mu.Lock()
		p := d.entries[ref]
		if p == nil {
			d.mu.Unlock()
			return nil, c.ErrDenied
		}
		check := p.checking
		if check == nil {
			p, err := d.acquireLocked(ref, false)
			d.mu.Unlock()
			return p, err
		}
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-check:
		}
	}
}
func (d *deviceRegistry) release(p *registeredDevice, err error, valid bool) error {
	return d.releaseAt(p, err, valid, time.Now())
}
func (d *deviceRegistry) releaseAt(p *registeredDevice, err error, valid bool, checked time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.entries[p.info.Ref] != p {
		return c.ErrDenied
	}
	p.info.Busy = false
	p.finishCheck()
	if !errors.Is(err, context.Canceled) && !errors.Is(err, c.ErrBusy) {
		p.info.CheckedAt = checked.UnixMilli()
		p.info.Online = err == nil
		if valid && err == nil {
			p.info.LastValidAt = p.info.CheckedAt
		}
	}
	return err
}
func (d *deviceRegistry) check(ctx context.Context, ref string) error {
	p, err := d.acquire(ref, true)
	if err != nil {
		return err
	}
	return d.release(p, p.probe.Reconnect(ctx), false)
}
func (d *deviceRegistry) watch(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			for _, p := range d.snapshot() {
				if !p.Busy {
					_ = d.check(ctx, p.Ref)
				}
			}
		}
	}
}
func (s *station) sampleDevice(ctx context.Context, ref string) (c.Reading, error) {
	raw, err := s.readPeripheral(ctx, ref, true)
	var sample c.Reading
	if err == nil {
		err = json.Unmarshal(raw, &sample)
	}
	return sample, err
}

func (s *station) readPeripheral(ctx context.Context, ref string, labOnly bool) (json.RawMessage, error) {
	if labOnly {
		s.peripherals.mu.Lock()
		p := s.peripherals.entries[ref]
		s.peripherals.mu.Unlock()
		if p == nil || p.version != 1 {
			return nil, c.ErrDenied
		}
	}
	p, err := s.peripherals.acquireRead(ctx, ref)
	if err != nil {
		return nil, err
	}
	args, _ := json.Marshal(c.DeviceQuery{Device: p.provider})
	res, err := s.localPropose(ctx, localRead{Provider: p.provider, Capability: "device.read", Version: p.version, Arguments: args})
	checked, valid := time.Now(), false
	if err == nil {
		if res.Result == nil {
			err = c.ErrInvalid
		} else if p.version == 1 {
			var sample c.Reading
			if json.Unmarshal(res.Result.Data, &sample) != nil || sample.Device != p.provider || sample.Source != p.info.Source || sample.Unit != p.info.Unit || "lab07."+sample.SampleID != p.info.Sample {
				err = c.ErrInvalid
			}
			valid = sample.Quality == "valid" && sample.Value != nil
		} else {
			var obs c.Observation
			spec, ok := bridge.SensorFor(p.provider)
			if !ok || decodeLocal(res.Result.Data, &obs) != nil || !spec.Valid(obs) {
				err = c.ErrInvalid
			} else {
				checked, valid = obs.ObservedAt, obs.Value != nil
			}
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err = s.peripherals.releaseAt(p, err, valid, checked); err != nil {
		return nil, err
	}
	return res.Result.Data, nil
}
func (s *station) read(ctx context.Context, q localRead) (c.Proposal, error) {
	if q.Capability == "device.read" {
		s.peripherals.mu.Lock()
		var ref string
		var version uint32
		for id, p := range s.peripherals.entries {
			if p.provider == q.Provider {
				ref = id
				version = p.version
				break
			}
		}
		s.peripherals.mu.Unlock()
		if ref != "" {
			var args c.DeviceQuery
			if q.Version != version || decodeLocal(q.Arguments, &args) != nil || args.Device != q.Provider {
				return c.Proposal{}, c.ErrInvalid
			}
			body, err := s.readPeripheral(ctx, ref, false)
			if err != nil {
				return c.Proposal{}, err
			}
			return c.Proposal{Result: &c.Result{Data: body}}, nil
		}
		return c.Proposal{}, c.ErrDenied
	}
	return s.localPropose(ctx, q)
}
