package contracts

import (
	"context"
	"errors"
	"time"
)

// SensorDriver is a local, read-only binding to one approved measurement
// point. Paths, credentials and hardware IDs never cross this boundary.
// A successful call returns a fresh observation, including missing values.
// A failed or cancelled call returns the zero Observation and an error.
type SensorDriver interface {
	Read(context.Context) (Observation, error)
}

// SensorHealth is optional. Without it the owner may use a fresh Read for
// a health check, discarding the value. A check never satisfies a task.
type SensorHealth interface {
	Check(context.Context) error
}

var ErrBusy = errors.New("device busy")

// Observation is the physical device.read v2 result. Device is a public
// node-local alias. ObservedAt is the host receipt time, not the device clock.
// The independent lab07 v1 Reading keeps its teaching-specific fields.
type Observation struct {
	Device     string     `json:"device"`
	Source     string     `json:"source"`
	Unit       string     `json:"unit"`
	Value      *float64   `json:"value"`
	Quality    string     `json:"quality"`
	ObservedAt time.Time  `json:"observedAt"`
	SampledAt  *time.Time `json:"sampledAt,omitempty"`
}
