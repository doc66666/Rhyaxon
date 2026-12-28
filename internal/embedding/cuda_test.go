package embedding

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestStrictPlacement(t *testing.T) {
	s := "offloaded 29/29 layers to GPU\nCUDA0 model buffer size = 604\nCUDA0 KV buffer size = 448\nCUDA_Host compute buffer size = 64\nCUDA0 compute buffer size = 256\ngraph: nodes = 989, splits = 1, input objects = 5\n"
	for i, text := range []string{s, strings.Replace(s, "29/29", "28/29", 1), s + "CPU_Mapped model buffer size = 16\n", s + "CPU compute buffer size = 1\n", strings.Replace(s, "splits = 1", "splits = 2", 1)} {
		var p placement
		p.Write([]byte(text[:13]))
		p.Write([]byte(text[13:]))
		if p.valid() != (i == 0) {
			t.Fatal("wrong placement decision", i)
		}
	}
}
func TestCUDADevice(t *testing.T) {
	if os.Getenv("RHYAX_TEST_CUDA") != "1" {
		t.Skip("local CUDA fixture")
	}
	g, err := OpenCUDA(t.Context(), DefaultGPU())
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	t.Log(g.Info())
	for _, batch := range []int{1, 4, 8} {
		var in []string
		for i := 0; i < batch; i++ {
			in = append(in, strings.Repeat("设备失联与任务交接", i+1))
		}
		now := time.Now()
		out, err := g.Infer(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("n", len(out), "elapsed", time.Since(now), "dim", len(out[0])/4)
	}
}
