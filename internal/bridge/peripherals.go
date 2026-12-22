package bridge

import (
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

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
			if g.Ref == d.Ref && g.Kind == d.Kind && g.Source == d.Source && g.Unit == d.Unit {
				d.ViewOnly = d.ViewOnly || g.ViewOnly
				out = append(out, d)
				break
			}
		}
	}
	return out
}

// DeviceView validates the remote projection before it reaches the planner.
// V1 has a single, explicitly typed adapter. Reject unknown shapes.
func DeviceView(src []c.Peripheral, viewOnly bool) []c.Peripheral {
	if len(src) > 16 {
		return nil
	}
	var out []c.Peripheral
	for _, d := range src {
		if !validRef(d.Ref) || d.Kind != "sensor.temperature" || d.Unit != "°C" || d.Source != "simulated" || slices.ContainsFunc(out, func(x c.Peripheral) bool { return x.Ref == d.Ref }) {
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
