package embedding

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Accept only this pinned model and a single CUDA graph. CUDA_Host denotes
// pinned staging buffers. CPU model, KV or compute buffers disqualify a run.
type placement struct {
	mu                                        sync.Mutex
	line                                      string
	model, kv, compute, layers, graph, failed bool
}

func (p *placement) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	lines := strings.Split(p.line+string(b), "\n")
	p.line = lines[len(lines)-1]
	if len(p.line) > 4096 {
		p.line = ""
	}
	for _, l := range lines[:len(lines)-1] {
		if strings.Contains(l, "model buffer size") {
			if strings.Contains(l, "CUDA0 model buffer size") {
				p.model = true
			} else {
				p.failed = true
			}
		}
		if strings.Contains(l, "KV buffer size") {
			if strings.Contains(l, "CUDA0 KV buffer size") {
				p.kv = true
			} else {
				p.failed = true
			}
		}
		if strings.Contains(l, "compute buffer size") {
			if strings.Contains(l, "CUDA0 compute buffer size") {
				p.compute = true
			} else if !strings.Contains(l, "CUDA_Host") {
				p.failed = true
			}
		}
		if strings.Contains(l, "offloaded 29/29 layers to GPU") {
			p.layers = true
		}
		if strings.Contains(l, "graph: nodes =") {
			if strings.Contains(l, "splits = 1,") {
				p.graph = true
			} else {
				p.failed = true
			}
		}
	}
	return len(b), nil
}
func (p *placement) valid() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.failed && p.model && p.kv && p.compute && p.layers && p.graph
}

type CUDA struct {
	placement placement
	http      *http.Client
	url, key  string
	cancel    context.CancelFunc
	done      chan struct{}
	mu        sync.Mutex
	info      Description
	checked   time.Time
	uuid      string
	batch     int
}

func OpenCUDA(parent context.Context, cfg GPUConfig) (*CUDA, error) {
	if !filepath.IsAbs(cfg.Server) || !filepath.IsAbs(cfg.Model) {
		return nil, ErrInvalid
	}
	ds, err := Devices(parent)
	if err != nil {
		return nil, err
	}
	device, batch, err := choose(ds, cfg)
	if err != nil {
		return nil, err
	}
	if err = checkFiles(parent, cfg); err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := l.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	l.Close()
	ctx, cancel := context.WithCancel(parent)
	g := &CUDA{uuid: device.UUID, batch: batch, url: "http://" + addr, key: rand.Text(), cancel: cancel, done: make(chan struct{}), http: &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 9 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	window := strconv.Itoa(batch * 512)
	cmd := exec.CommandContext(ctx, cfg.Server, "--host", "127.0.0.1", "--port", port, "-m", cfg.Model, "--alias", "embed", "-lv", "4", "--no-warmup", "-t", "2", "-tb", "2", "--device", "CUDA0", "-ngl", "all", "--fit", "off", "-sm", "none", "--no-host", "-ot", "token_embd.weight=CUDA0", "-fa", "on", "--embeddings", "--pooling", "last", "-np", "1", "-c", window, "-b", window, "-ub", window, "--offline", "--no-webui", "--no-slots")
	hide(cmd)
	cmd.Dir = filepath.Dir(cfg.Server)
	for _, k := range []string{"SystemRoot", "TEMP", "TMP", "HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "WINDIR"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	search := os.Getenv("PATH")
	libDir := ""
	if os.Getenv("RHYAX_EMBED_SERVER") == "" {
		if st, err := os.Stat(cmd.Dir + "-libs"); err == nil && st.IsDir() {
			libDir = cmd.Dir + "-libs"
		}
	}
	if sep := os.PathListSeparator; sep == ':' {
		paths := cmd.Dir
		if libDir != "" {
			paths += string(sep) + libDir
		}
		if extra := os.Getenv("LD_LIBRARY_PATH"); extra != "" {
			paths += string(sep) + extra
		}
		cmd.Env = append(cmd.Env, "LD_LIBRARY_PATH="+paths)
	} else if libDir != "" {
		search = libDir + string(sep) + search
	}
	cmd.Env = append(cmd.Env, "PATH="+search)
	// Restrict the child to the physical UUID. Its one visible device is CUDA0.
	cmd.Env = append(cmd.Env, "LLAMA_API_KEY="+g.key, "CUDA_VISIBLE_DEVICES="+device.UUID)
	cmd.Stdout = &g.placement
	cmd.Stderr = &g.placement
	if err = cmd.Start(); err != nil {
		cancel()
		return nil, errors.New("无法启动 CUDA 编码器")
	}
	release, err := supervise(cmd)
	if err != nil {
		cancel()
		_ = cmd.Wait()
		return nil, errors.New("无法托管 GPU 编码进程")
	}
	go func() { cmd.Wait(); release(); cancel(); close(g.done) }()
	timeout := time.NewTimer(40 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			g.Close()
			if parent.Err() != nil {
				return nil, parent.Err()
			}
			return nil, errors.New("CUDA 进程退出，请检查显卡驱动、CUDA 12 依赖和显存余量")
		case <-timeout.C:
			g.Close()
			return nil, errors.New("CUDA 服务启动超时")
		case <-time.After(120 * time.Millisecond):
		}
		if g.health(ctx) {
			if !g.placement.valid() {
				g.Close()
				return nil, errors.New("无法确认全部模型层和计算图在 CUDA 上")
			}
			if !g.refresh(ctx) {
				g.Close()
				return nil, ErrUnavailable
			}
			// Do not advertise a device before the selected model has actually
			// produced a normalized vector. No user input is used for this check.
			if _, err := g.Infer(ctx, []string{"Rhyaxon GPU check"}); err != nil {
				g.Close()
				return nil, errors.New("GPU 编码自检未通过，请检查驱动与显存")
			}
			go g.watch(ctx)
			return g, nil
		}
	}
}
func (g *CUDA) health(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", g.url+"/health", nil)
	r.Header.Set("Authorization", "Bearer "+g.key)
	resp, err := g.http.Do(r)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
func (g *CUDA) refresh(ctx context.Context) bool {
	devices, err := Devices(ctx)
	if err != nil {
		return false
	}
	return g.observe(devices)
}

func (g *CUDA) observe(devices []Device) bool {
	var d Description
	for _, dev := range devices {
		if dev.UUID == g.uuid {
			d = Description{GPU: dev.Name, Space: Space, FreeMiB: dev.Free, BusyPercent: dev.Busy, Batch: g.batch}
			break
		}
	}
	if !d.Ready() || !g.placement.valid() {
		g.mu.Lock()
		g.info = Description{}
		g.mu.Unlock()
		return false
	}
	g.mu.Lock()
	g.info = d
	g.checked = time.Now()
	g.mu.Unlock()
	return true
}
func (g *CUDA) watch(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !g.refresh(ctx) || !g.health(ctx) {
				g.cancel()
				return
			}
		}
	}
}
func (g *CUDA) Info() Description {
	select {
	case <-g.done:
		return Description{}
	default:
	}
	if !g.placement.valid() {
		return Description{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if time.Since(g.checked) > 10*time.Second {
		return Description{}
	}
	return g.info
}
func (g *CUDA) Close() { g.cancel(); <-g.done; g.http.CloseIdleConnections() }
func (g *CUDA) Infer(ctx context.Context, texts []string) ([]Vector, error) {
	if !(Request{Space: Space, Texts: texts}).Valid() {
		return nil, ErrInvalid
	}
	// The P2P envelope is always up to eight items. A low-memory card
	// splits a large batch locally without changing order or truncating text.
	var out []Vector
	for len(texts) > 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !g.Info().Ready() || g.batch <= 0 {
			return nil, ErrUnavailable
		}
		n := min(g.batch, len(texts))
		vs, err := g.infer(ctx, texts[:n])
		if err != nil {
			return nil, err
		}
		out = append(out, vs...)
		texts = texts[n:]
	}
	return out, nil
}

func (g *CUDA) infer(ctx context.Context, texts []string) ([]Vector, error) {
	body, _ := json.Marshal(map[string]any{"model": "embed", "input": texts, "encoding_format": "float"})
	req, _ := http.NewRequestWithContext(ctx, "POST", g.url+"/v1/embeddings", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.key)
	res, err := g.http.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("CUDA embedding HTTP %d", res.StatusCode)
	}
	var reply struct {
		Data []struct {
			Index     int
			Embedding []float32
		}
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply) != nil || len(reply.Data) != len(texts) || !g.Info().Ready() {
		return nil, ErrInvalid
	}
	out := make([]Vector, len(texts))
	for _, item := range reply.Data {
		if item.Index < 0 || item.Index >= len(out) || out[item.Index] != nil || len(item.Embedding) != Dimensions {
			return nil, ErrInvalid
		}
		v := make(Vector, 4*Dimensions)
		for i, x := range item.Embedding {
			binary.LittleEndian.PutUint32(v[i*4:], math.Float32bits(x))
		}
		if !v.Valid() {
			return nil, ErrInvalid
		}
		out[item.Index] = v
	}
	return out, nil
}
