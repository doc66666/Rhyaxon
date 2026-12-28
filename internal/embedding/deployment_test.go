package embedding

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDeviceSelection(t *testing.T) {
	const rows = "0, GPU-a, NVIDIA RTX 1, 24576, 21000, 99\n1, GPU-b, NVIDIA RTX 2, 8192, 1940, 1\n2, GPU-c, invisible, 8192, N/A, 0\n"
	ds, err := parseDevices(rows, "", false)
	if err != nil || len(ds) != 2 {
		t.Fatal(err, ds)
	}
	d, b, err := choose(ds, GPUConfig{})
	if err != nil || d.UUID != "GPU-b" || b != 4 {
		t.Fatal(d, b, err)
	}
	d, b, err = choose(ds, GPUConfig{Device: "GPU-a", BatchLimit: 1})
	if err != nil || d.UUID != "GPU-a" || b != 1 {
		t.Fatal(d, b, err)
	}
	if _, _, err = choose(ds, GPUConfig{Device: "GPU-c"}); err == nil {
		t.Fatal("silently changed pinned card")
	}
	for visible, want := range map[string]string{"0": "GPU-a", "GPU-b": "GPU-b", "-1": "", "": ""} {
		got, err := parseDevices(rows, visible, true)
		if want == "" {
			if err == nil {
				t.Fatal("ignored hidden device")
			}
			continue
		}
		if err != nil || len(got) != 1 || got[0].UUID != want {
			t.Fatal(visible, got, err)
		}
	}
	for free, want := range map[int]int{0: 0, 1535: 0, 1536: 1, 1791: 1, 1792: 4, 2047: 4, 2048: 8, 32768: 8} {
		if got := capacity(free); got != want {
			t.Fatal(free, want, got)
		}
	}
	if _, _, err = choose([]Device{{UUID: "GPU-A", Free: 1400}}, GPUConfig{}); err == nil {
		t.Fatal("insufficient headroom")
	}
	if !strings.HasSuffix(defaultAt("root", "linux").Server, "llama-server") || !strings.HasSuffix(defaultAt("root", "windows").Server, "llama-server.exe") {
		t.Fatal("wrong OS path")
	}
}

func TestVRAMWatchUUIDAndLoss(t *testing.T) {
	g := &CUDA{uuid: "GPU-a", batch: 4}
	g.placement.Write([]byte("offloaded 29/29 layers to GPU\nCUDA0 model buffer size = 604\nCUDA0 KV buffer size = 448\nCUDA0 compute buffer size = 256\ngraph: nodes = 989, splits = 1, input objects = 5\n"))
	a := Device{UUID: "GPU-a", Name: "RTX", Free: 900}
	other := Device{UUID: "GPU-b", Name: "other", Free: 6000}
	if !g.observe([]Device{other, a}) || g.Info().GPU != "RTX" {
		t.Fatal("lost pinned UUID on reordering")
	}
	a.Free = 255
	if g.observe([]Device{a, other}) || g.Info().Ready() || g.observe([]Device{other}) {
		t.Fatal("continued with stale GPU")
	}
}

func TestPackageIntegrity(t *testing.T) {
	t.Setenv("RHYAX_EMBED_PACKAGES", "")
	dir := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("data")) }))
	defer server.Close()
	digest := sha256.Sum256([]byte("data"))
	a := asset{server.URL, hex.EncodeToString(digest[:]), 4}
	p := func(string) {}
	for _, bad := range []asset{{a.url, "bad", 4}, {a.url, a.digest, 1}, {a.url, a.digest, 5}} {
		if _, err := download(t.Context(), bad, dir, p); err == nil {
			t.Fatal("accepted bad file")
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal("left partial files")
	}
	file, err := download(t.Context(), a, dir, p)
	if err != nil || verify(t.Context(), file, a.digest) != nil {
		t.Fatal("good file", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(verify(ctx, file, a.digest), context.Canceled) {
		t.Fatal("cancel ignored")
	}
	f, err := os.Create(filepath.Join(dir, "traversal.zip"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	if _, err = zw.Create("../escape"); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	dest := filepath.Join(dir, "stage")
	if err = os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	if unpack(t.Context(), f.Name(), dest, true) == nil {
		t.Fatal("accepted path outside package")
	}
}

// Optional pre-release check with the four original, pinned release archives.
// No device or network is required. Both package layouts run on either OS.
func TestReleasePackages(t *testing.T) {
	src := os.Getenv("RHYAX_TEST_EMBED_PACKAGES")
	if src == "" {
		t.Skip("set RHYAX_TEST_EMBED_PACKAGES to the directory containing the pinned archives")
	}
	for platform, p := range packages {
		for _, a := range []asset{p.server, p.libs} {
			t.Run(path.Base(a.url), func(t *testing.T) {
				name := filepath.Join(src, path.Base(a.url))
				st, err := os.Stat(name)
				if err != nil || st.Size() != a.size || verify(t.Context(), name, a.digest) != nil {
					t.Fatalf("bad archive %s: %v", name, err)
				}
				dir := t.TempDir()
				if err = unpack(t.Context(), name, dir, platform == "windows"); err != nil {
					t.Fatal(err)
				}
				if a == p.server {
					if err = checkBackend(t.Context(), dir, platform); err != nil {
						t.Fatal(err)
					}
					if platform == "linux" {
						for _, soname := range []string{"libggml.so.1", "libllama.so.1", "libmtmd.so.1", "libllama-common.so.1"} {
							if _, err = os.Stat(filepath.Join(dir, soname)); err != nil {
								t.Fatal(err)
							}
						}
					}
				} else {
					for _, n := range p.dependencies {
						if _, err = os.Stat(filepath.Join(dir, n)); err != nil {
							t.Fatal(err)
						}
					}
				}
			})
		}
	}
}

func TestCUDAProfileParity(t *testing.T) {
	if os.Getenv("RHYAX_TEST_CUDA") != "1" {
		t.Skip("requires a CUDA encoder")
	}
	cfg := DefaultGPU()
	ds, err := Devices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	card, cap, err := choose(ds, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Device = card.UUID
	var baseline []Vector
	texts := []string{"高铁车票改签", "生鲜库存盘点", "实验报告复核依据", "故障排查", "温度采样", strings.Repeat("a", MaxBytes), "跨节点交接", "补齐索引"}
	for _, batch := range []int{8, 4, 1} {
		if batch > cap {
			continue
		}
		cfg.BatchLimit = batch
		g, err := OpenCUDA(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		info := g.Info()
		vectors, err := g.Infer(t.Context(), texts)
		g.Close()
		if err != nil || len(vectors) != len(texts) || info.Batch != batch {
			t.Fatal("bad profile", batch, info, err)
		}
		if baseline == nil {
			baseline = vectors
		}
		worst := 1.0
		for i, v := range vectors {
			worst = min(worst, baseline[i].Similarity(v))
		}
		t.Logf("batch=%d free=%d MiB minimum similarity=%.6f", batch, info.FreeMiB, worst)
		if !(worst >= .995) {
			t.Fatal("incompatible profile", batch)
		}
	}
}

func TestCUDAFreshInstall(t *testing.T) {
	src := os.Getenv("RHYAX_TEST_EMBED_PACKAGES")
	if src == "" || os.Getenv("RHYAX_TEST_CUDA") != "1" {
		t.Skip("requires offline packages and GPU")
	}
	root := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", root)
		// Prove that the downloaded redistributable works without a toolkit.
		t.Setenv("PATH", filepath.Join(os.Getenv("SystemRoot"), "System32"))
	} else {
		t.Setenv("XDG_CACHE_HOME", root)
		t.Setenv("LD_LIBRARY_PATH", "")
	}
	t.Setenv("RHYAX_EMBED_PACKAGES", src)
	t.Setenv("RHYAX_EMBED_SERVER", "")
	t.Setenv("RHYAX_EMBED_MODEL", "")
	cfg := DefaultGPU()
	if !strings.HasPrefix(cfg.Server, root+string(os.PathSeparator)) || !strings.HasPrefix(cfg.Model, root+string(os.PathSeparator)) {
		t.Fatal("not isolated")
	}
	if err := Setup(t.Context(), func(s string) {
		if !strings.HasSuffix(s, "%") {
			t.Log(s)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RHYAX_EMBED_PACKAGES", filepath.Join(root, "absent"))
	if err := Setup(t.Context(), func(string) {}); err != nil {
		t.Fatal("reuse", err)
	}
	g, err := OpenCUDA(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	t.Log("ready with private CUDA runtime", g.Info().GPU, g.Info().Batch)
}
