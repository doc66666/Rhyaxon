package gpu

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestReadingsAndReconnect(t *testing.T) {
	var raw string
	var queryErr error
	var calls int
	probe := &Thermometer{query: func(context.Context) ([]byte, error) {
		calls++
		return []byte(raw), queryErr
	}}
	for i, tc := range []struct {
		name, output     string
		failure, wantErr error
		quality          string
		value            float64
	}{
		{"online", "52\r\n", nil, nil, "valid", 52},
		{"removed", "", contracts.ErrOffline, contracts.ErrOffline, "", 0},
		{"absent-on-retry", "", contracts.ErrOffline, contracts.ErrOffline, "", 0},
		{"reconnected-zero", "0", nil, nil, "valid", 0},
		{"missing", "N/A", nil, nil, "missing", 0},
		{"unsupported metric", "[Not Supported]", nil, nil, "missing", 0},
		{"unexpected output", "52\n51", nil, contracts.ErrInvalid, "", 0},
		{"driver failure", "", ErrDriver, ErrDriver, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, queryErr = tc.output, tc.failure
			before := time.Now()
			got, err := probe.Read(t.Context())
			if !errors.Is(err, tc.wantErr) || calls != i+1 {
				t.Fatal(got, err, calls)
			}
			if err != nil {
				if !reflect.DeepEqual(got, Observation{}) {
					t.Fatal("error returned a sample", got)
				}
				return
			}
			if got.Device != "gpu-core" || got.Source != "nvidia-smi" || got.Unit != "°C" || got.Quality != tc.quality ||
				got.ObservedAt.Before(before) || got.ObservedAt.After(time.Now()) || got.ObservedAt.Location() != time.UTC {
				t.Fatal(got)
			}
			if tc.quality == "missing" {
				if got.Value != nil {
					t.Fatal("missing reading has a value")
				}
			} else if got.Value == nil || *got.Value != tc.value {
				t.Fatal(got)
			}
		})
	}
}

func TestBusyAndCanceledRead(t *testing.T) {
	entered := make(chan struct{})
	calls := 0
	probe := &Thermometer{query: func(ctx context.Context) ([]byte, error) {
		calls++
		if calls == 1 {
			close(entered)
			<-ctx.Done()
		}
		return []byte("42"), nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		got, err := probe.Read(ctx)
		if !reflect.DeepEqual(got, Observation{}) {
			t.Error("late sample after cancellation", got)
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("read did not start")
	}
	if got, err := probe.Read(t.Context()); !errors.Is(err, ErrBusy) || !reflect.DeepEqual(got, Observation{}) {
		t.Fatal(got, err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := probe.Read(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	got, err := probe.Read(t.Context())
	if calls != 2 || err != nil || got.Value == nil || *got.Value != 42 {
		t.Fatal(calls, got, err)
	}
}

func TestRejectUnboundDevice(t *testing.T) {
	for _, id := range []string{"", "0", "GPU-123", "--help"} {
		if _, err := New(t.TempDir(), id); !errors.Is(err, contracts.ErrInvalid) {
			t.Fatal(id, err)
		}
	}
	if _, err := New("nvidia-smi", "GPU-00000000-0000-0000-0000-000000000001"); !errors.Is(err, contracts.ErrInvalid) {
		t.Fatal(err)
	}
}
func TestVendorExitCodes(t *testing.T) {
	for _, tc := range []struct {
		code int
		want error
	}{
		{3, contracts.ErrUnsupported},
		{4, contracts.ErrDenied},
		{6, contracts.ErrOffline},
		{8, contracts.ErrOffline},
		{9, contracts.ErrOffline},
		{12, contracts.ErrOffline},
		{13, contracts.ErrUnsupported},
		{15, contracts.ErrOffline},
		{2, ErrDriver},
		{10, ErrDriver},
		{255, ErrDriver},
	} {
		if err := vendorError(tc.code); !errors.Is(err, tc.want) {
			t.Errorf("exit %d: got %v, want %v", tc.code, err, tc.want)
		}
	}
}

func TestMissingExecutableReturnsNoObservation(t *testing.T) {
	probe, err := New(filepath.Join(t.TempDir(), "nvidia-smi.exe"), "GPU-00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	got, err := probe.Read(t.Context())
	if !errors.Is(err, contracts.ErrOffline) || (got != Observation{}) {
		t.Fatalf("missing executable: got %+v, %v", got, err)
	}
}
