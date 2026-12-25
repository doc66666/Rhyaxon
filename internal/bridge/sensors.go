package bridge

import (
	"math"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	GPUCore        = "gpu-core"
	GPUTemperature = "sensor.temperature.gpu"
)

// SensorSpec is public metadata owned by the host. A driver or a remote
// peer cannot invent another measurement point by changing its output.
type SensorSpec struct {
	Device, Kind, Source, Unit, Capability string
	DeviceClock                            bool
}

func SensorFor(alias string) (SensorSpec, bool) {
	switch alias {
	case GPUCore:
		return SensorSpec{Device: GPUCore, Kind: "sensor.temperature", Source: "nvidia-smi", Unit: "°C", Capability: GPUTemperature}, true
	}
	return SensorSpec{}, false
}

func (s SensorSpec) Valid(o c.Observation) bool {
	_, off := o.ObservedAt.Zone()
	if o.Device != s.Device || o.Source != s.Source || o.Unit != s.Unit || o.ObservedAt.IsZero() || off != 0 ||
		o.ObservedAt.After(time.Now().Add(5*time.Second)) || o.SampledAt != nil && (!s.DeviceClock || o.SampledAt.IsZero()) {
		return false
	}
	if o.Value == nil {
		return o.Quality == "missing"
	}
	return o.Quality == "valid" && !math.IsNaN(*o.Value) && !math.IsInf(*o.Value, 0)
}

func DeviceCapability(d c.Peripheral) string {
	if spec, ok := SensorFor(d.Sample); ok {
		if d.Kind == spec.Kind && d.Source == spec.Source && d.Unit == spec.Unit {
			return spec.Capability
		}
	} else if (d.Sample == "" || d.Sample == "lab07.S3" || d.Sample == "lab07.S5") &&
		d.Kind == "sensor.temperature" && d.Source == "simulated" && d.Unit == "°C" {
		return d.Kind
	}
	return ""
}
