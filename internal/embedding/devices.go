package embedding

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Device identifiers are local configuration. Never include a hardware UUID
// in the description exposed by the mesh.
type Device struct {
	Index int    `json:"index"`
	UUID  string `json:"uuid"`
	Name  string `json:"name"`
	Total int    `json:"total"`
	Free  int    `json:"free"`
	Busy  int    `json:"busy"`
}

type GPUConfig struct {
	Server, Model string
	Device        string // full GPU UUID or empty for automatic selection
	BatchLimit    int    // optional local upper bound, independent of the wire limit
}

const (
	minHeadroom = 256
	modelName   = "Qwen3-Embedding-0.6B-Q8_0.gguf"
	backendDir  = "llama-b13364-cuda12"
)

func defaultAt(root, platform string) GPUConfig {
	exe := "llama-server"
	if platform == "windows" {
		exe += ".exe"
	}
	return GPUConfig{Server: filepath.Join(root, "toolchains", backendDir, exe), Model: filepath.Join(root, "models", modelName)}
}

func DefaultGPU() GPUConfig {
	root, err := os.UserCacheDir()
	if err != nil {
		return GPUConfig{}
	}
	c := defaultAt(filepath.Join(root, "Rhyaxon"), runtime.GOOS)
	if p := os.Getenv("RHYAX_EMBED_MODEL"); p != "" {
		c.Model = p
	}
	if p := os.Getenv("RHYAX_EMBED_SERVER"); p != "" {
		c.Server = p
	}
	c.Device = strings.TrimSpace(os.Getenv("RHYAX_EMBED_DEVICE"))
	if c.Device == "auto" {
		c.Device = ""
	}
	if b := os.Getenv("RHYAX_EMBED_BATCH"); b != "" {
		n, err := strconv.Atoi(b)
		if err != nil || n <= 0 {
			n = -1
		}
		c.BatchLimit = n
	}
	return c
}

func Supported() bool {
	return (runtime.GOOS == "linux" || runtime.GOOS == "windows") && runtime.GOARCH == "amd64"
}

func parseDevices(raw string, visible string, restricted bool) ([]Device, error) {
	rows, err := csv.NewReader(strings.NewReader(raw)).ReadAll()
	if err != nil {
		return nil, errors.New("无法解析 NVIDIA 设备列表")
	}
	allowed := strings.Split(visible, ",")
	for i := range allowed {
		allowed[i] = strings.TrimSpace(allowed[i])
	}
	var ds []Device
	for _, r := range rows {
		if len(r) != 6 {
			continue
		}
		for i := range r {
			r[i] = strings.TrimSpace(r[i])
		}
		if restricted && !slices.Contains(allowed, r[0]) && !slices.Contains(allowed, r[1]) {
			continue
		}
		index, e0 := strconv.Atoi(r[0])
		total, e1 := strconv.Atoi(r[3])
		free, e2 := strconv.Atoi(r[4])
		busy, e3 := strconv.Atoi(r[5])
		if e0 != nil || index < 0 || !strings.HasPrefix(r[1], "GPU-") || r[2] == "" || e1 != nil || e2 != nil || e3 != nil || free < 0 || free > total || busy < 0 || busy > 100 {
			continue
		}
		ds = append(ds, Device{index, r[1], r[2], total, free, busy})
	}
	if len(ds) == 0 {
		return nil, errors.New("没有可用的 NVIDIA 显卡，请检查驱动、设备可见性和显存读数")
	}
	return ds, nil
}

func Devices(ctx context.Context) ([]Device, error) {
	if !Supported() {
		return nil, errors.New("本机编码支持 Windows 和 Linux x86-64 的 NVIDIA GPU")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=index,uuid,name,memory.total,memory.free,utilization.gpu", "--format=csv,noheader,nounits")
	hide(cmd)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errors.New("无法运行 nvidia-smi，请检查 NVIDIA 驱动")
	}
	visible, restricted := os.LookupEnv("CUDA_VISIBLE_DEVICES")
	return parseDevices(string(out), visible, restricted)
}

// 512 tokens per input cover the 480-byte wire maximum plus special tokens.
// Shrink scratch buffers and KV together, never change the embedding space.
func capacity(free int) int {
	switch {
	case free >= 2048:
		return 8
	case free >= 1792:
		return 4
	case free >= 1536:
		return 1
	default:
		return 0
	}
}

func choose(ds []Device, c GPUConfig) (Device, int, error) {
	if c.BatchLimit != 0 && c.BatchLimit != 1 && c.BatchLimit != 4 && c.BatchLimit != 8 {
		return Device{}, 0, errors.New("RHYAX_EMBED_BATCH 仅支持 1、4 或 8")
	}
	found := false
	var best Device
	limit, score := 0, -1
	for _, d := range ds {
		if c.Device != "" && c.Device != d.UUID {
			continue
		}
		found = true
		batch := capacity(d.Free)
		if c.BatchLimit > 0 {
			batch = min(batch, c.BatchLimit)
		}
		if batch == 0 {
			continue
		}
		// Prefer idle compute over a larger, fully occupied GPU.
		rank := (100-d.Busy)*10 + batch*25 + min(d.Free/256, 64)
		if rank > score || rank == score && d.UUID < best.UUID {
			best, limit, score = d, batch, rank
		}
	}
	if !found {
		return Device{}, 0, errors.New("指定的 NVIDIA 显卡不可用，请重新选择或切回自动选择")
	}
	if limit == 0 {
		return Device{}, 0, fmt.Errorf("空闲显存不足，至少需要 %d MiB，稍后自动重试", 1536)
	}
	return best, limit, nil
}
