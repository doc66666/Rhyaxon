package gpu

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

// Supply an explicitly selected local UUID. The sample log omits that UUID
// and the path. Ordinary test runs never require a GPU.
func TestLocalGPU(t *testing.T) {
	path := os.Getenv("RHYAX_GPU_SMI")
	id := os.Getenv("RHYAX_GPU_UUID")
	if path == "" && id == "" {
		t.Skip("local GPU not selected")
	}
	probe, err := New(path, id)
	if err != nil {
		t.Fatal(err)
	}
	sample, err := probe.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if sample.Quality != "valid" || sample.Value == nil {
		t.Fatal("no valid hardware temperature")
	}
	data, err := json.Marshal(sample)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(data))

	if absent := os.Getenv("RHYAX_GPU_ABSENT_UUID"); absent != "" {
		missing, err := New(path, absent)
		if err != nil {
			t.Fatal(err)
		}
		empty, err := missing.Read(t.Context())
		if !errors.Is(err, contracts.ErrOffline) || !reflect.DeepEqual(empty, Observation{}) {
			t.Fatal("expected offline with no observation", err)
		}
		t.Log("unbound GPU UUID: offline, no observation")
	}
}
