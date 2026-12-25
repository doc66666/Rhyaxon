package bridge

import (
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// WithdrawDevice removes just this device from one grant. Stop in-flight
// reads, discard their receipts and revoke any delegated read tickets.
func (h *Host) WithdrawDevice(grant, ref string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	v := h.live[grant]
	if v == nil || v.Profile == nil || ref == "" {
		return c.ErrDenied
	}
	p := *v.Profile
	pos := slices.IndexFunc(p.Devices, func(d c.Peripheral) bool { return d.Ref == ref })
	if pos < 0 {
		return c.ErrDenied
	}
	p.Devices = slices.Delete(slices.Clone(p.Devices), pos, pos+1)
	v.Profile = &p
	for _, t := range v.turns {
		if t.device == ref || t.usedDevices[ref] {
			t.cancel()
			// Keep the operation identity so replay cannot rebind to another
			// sensor. A late callback sees a terminal receipt and is discarded.
			t.receipt.Status = c.Cancelled
			t.receipt.Code = "resource_denied"
			t.receipt.Result = nil
		}
	}
	for id, g := range h.live {
		if g.parent == grant && g.device == ref {
			delete(h.live, id)
		}
	}
	return nil
}
func ValidMaterial(id string) bool {
	labels, err := Labels([]string{id})
	return err == nil && len(labels) == 1 && labels[0] == id
}
func validSample(s string) bool {
	_, physical := SensorFor(s)
	return physical || s == "lab07.S3" || s == "lab07.S5"
}
func DeviceRef(devices []c.Peripheral, n c.Needs, now time.Time) string {
	for _, d := range devices {
		if !readable(d, now) {
			continue
		}
		if len(n.Devices) == 1 && d.Ref == n.Devices[0] && n.Sample == "" || len(n.Devices) == 0 && validSample(n.Sample) && d.Sample == n.Sample {
			return d.Ref
		}
	}
	return ""
}
func readable(d c.Peripheral, now time.Time) bool {
	return !d.ViewOnly && d.Online && !d.Busy && !dStale(d, now)
}

func HasDevice(devices []c.Peripheral, capability string) bool {
	now := time.Now()
	return slices.ContainsFunc(devices, func(d c.Peripheral) bool {
		return readable(d, now) && validRef(d.Ref) && DeviceCapability(d) == capability
	})
}
func validRef(ref string) bool {
	if len(ref) < 1 || len(ref) > 64 {
		return false
	}
	for _, r := range ref {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
func dStale(d c.Peripheral, now time.Time) bool {
	age := now.Sub(time.UnixMilli(d.CheckedAt))
	return d.CheckedAt <= 0 || age > 45*time.Second || age < -5*time.Second
}

// Only the intersection with the approved, immutable device identity may
// leave this node. Reconnecting a different registration never revives a grant.
func refreshedDevices(granted, current []c.Peripheral) []c.Peripheral {
	var out []c.Peripheral
	for _, g := range granted {
		for _, d := range current {
			if g.Ref == d.Ref && g.Sample == d.Sample && g.Kind == d.Kind && g.Source == d.Source && g.Unit == d.Unit {
				d.ViewOnly = d.ViewOnly || g.ViewOnly
				out = append(out, d)
				break
			}
		}
	}
	return out
}

// DeviceView validates the remote projection before it reaches the planner.
// Match the full registered tuple, including simulated versus physical origin.
func DeviceView(src []c.Peripheral, viewOnly bool) []c.Peripheral {
	if len(src) > 16 {
		return nil
	}
	var out []c.Peripheral
	for _, d := range src {
		if !validRef(d.Ref) || DeviceCapability(d) == "" || slices.ContainsFunc(out, func(x c.Peripheral) bool { return x.Ref == d.Ref }) {
			return nil
		}
		if dStale(d, time.Now()) {
			d.Online = false
		}
		d.ViewOnly = d.ViewOnly || viewOnly
		out = append(out, d)
	}
	return out
}
