// Package gpu reads a single, locally approved NVIDIA GPU core temperature.
package gpu

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

var (
	ErrBusy   = errors.New("GPU temperature read in progress")
	ErrDriver = errors.New("GPU temperature driver failed")
	gpuUUID   = regexp.MustCompile(`^GPU-[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)
)

// Observation is local input for host review. ObservedAt is the host's UTC
// time after the query completes. The GPU does not supply a sampling timestamp.
type Observation struct {
	Device     string    `json:"device"`
	Source     string    `json:"source"`
	Unit       string    `json:"unit"`
	Value      *float64  `json:"value"`
	Quality    string    `json:"quality"`
	ObservedAt time.Time `json:"observedAt"`
}

// Thermometer represents the machine's configured gpu-core measurement point.
// Keep one instance per binding. The host owns grants and registration refs.
type Thermometer struct {
	mu    sync.Mutex
	query func(context.Context) ([]byte, error)
}

// New binds only a full local GPU UUID. The host supplies the approved
// absolute nvidia-smi executable and keeps the path and UUID private.
func New(executable, uuid string) (*Thermometer, error) {
	if !filepath.IsAbs(executable) || !gpuUUID.MatchString(uuid) {
		return nil, contracts.ErrInvalid
	}
	query := func(ctx context.Context) ([]byte, error) {
		cmd := exec.CommandContext(ctx, executable, "--id="+uuid, "--query-gpu=temperature.gpu", "--format=csv,noheader,nounits")
		hideCommand(cmd)
		cmd.WaitDelay = 250 * time.Millisecond
		cmd.Dir = filepath.Dir(executable)
		cmd.Env = []string{"LC_ALL=C"}
		if root := os.Getenv("SystemRoot"); root != "" {
			cmd.Env = append(cmd.Env, "SystemRoot="+root)
			// On Windows NVML also uses ProgramFiles to find the installed driver.
			if programs := os.Getenv("ProgramFiles"); programs != "" {
				cmd.Env = append(cmd.Env, "ProgramFiles="+programs)
			}
		}
		out, err := cmd.Output()
		if err != nil {
			return nil, commandError(err)
		}
		return out, nil
	}
	return &Thermometer{query: query}, nil
}

func commandError(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return contracts.ErrOffline
	}
	if errors.Is(err, os.ErrPermission) {
		return contracts.ErrDenied
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return vendorError(exit.ExitCode())
	}
	return ErrDriver
}

// nvidia-smi documents these exit codes. Keep paths, UUIDs and stderr local.
func vendorError(code int) error {
	switch code {
	case 3, 13: // The device or installed NVML does not support the operation.
		return contracts.ErrUnsupported
	case 4:
		return contracts.ErrDenied
	case 6, 8, 9, 12, 15: // Missing target, power, driver, library, or device access.
		return contracts.ErrOffline
	default:
		return ErrDriver
	}
}

// Read makes a fresh query. An unavailable metric has nil Value. A failed or
// canceled call returns an empty observation, never a previous reading.
func (t *Thermometer) Read(ctx context.Context) (Observation, error) {
	if err := ctx.Err(); err != nil {
		return Observation{}, err
	}
	if t.query == nil {
		return Observation{}, contracts.ErrDisabled
	}
	if !t.mu.TryLock() {
		return Observation{}, ErrBusy
	}
	defer t.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := t.query(ctx)
	if cause := ctx.Err(); cause != nil {
		return Observation{}, cause
	}
	if err != nil {
		return Observation{}, err
	}
	raw := strings.TrimSpace(string(out))
	s := Observation{Device: "gpu-core", Source: "nvidia-smi", Unit: "°C", ObservedAt: time.Now().UTC(), Quality: "missing"}
	if raw == "N/A" || raw == "[Not Supported]" {
		return s, nil
	}
	n, err := strconv.ParseInt(raw, 10, 16)
	if err != nil {
		return Observation{}, contracts.ErrInvalid
	}
	value := float64(n)
	s.Quality = "valid"
	s.Value = &value
	return s, nil
}
