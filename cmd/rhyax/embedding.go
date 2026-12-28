package main

import (
	"context"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	emb "github.com/doc66666/Rhyaxon/internal/embedding"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

type vectorPeer struct {
	epoch   string
	checked time.Time
	latency time.Duration
	info    emb.Description
}
type embeddingStatus struct {
	Sharing bool `json:"sharing"`
	emb.Counts
	Supported  bool   `json:"supported"`
	Installing bool   `json:"installing,omitempty"`
	Selected   string `json:"selected,omitempty"`
	Free       int    `json:"free,omitempty"`
	Batch      int    `json:"batch,omitempty"`
	Enabled    bool   `json:"enabled"`
	GPU        bool   `json:"gpu"`
	Device     string `json:"device,omitempty"`
	Providers  int    `json:"providers"`
	Info       string `json:"info,omitempty"`
	Queries    uint64 `json:"queries"`
	Fallbacks  uint64 `json:"fallbacks"`
	Repairs    uint64 `json:"repairs"`
}

type vectorService struct {
	started                     atomic.Bool
	s                           *station
	ctx                         context.Context
	stop                        context.CancelFunc
	wg                          sync.WaitGroup
	mu                          sync.RWMutex
	local                       *emb.Server
	activeDevice                string
	peers                       map[string]vectorPeer
	index                       *emb.Index
	experience                  *emb.Index
	methods                     *emb.Index
	rankingMethods              atomic.Bool
	rankingExperience           atomic.Bool
	note                        string
	control                     sync.Mutex
	setup                       context.Context
	cancelSetup, cancelGPU      context.CancelFunc
	indexWarning                bool
	wakeGPU, wakeIndex          chan struct{}
	queries, fallbacks, repairs atomic.Uint64
}

func (s *station) initVectors(dir string) {
	ctx, cancel := context.WithCancel(context.Background())
	s.vectors = &vectorService{s: s, ctx: ctx, stop: cancel, index: emb.NewIndex(filepath.Join(dir, "vectors-v1")), peers: map[string]vectorPeer{}, wakeGPU: make(chan struct{}, 1), wakeIndex: make(chan struct{}, 1)}
	s.vectors.experience = emb.NewIndex("")
	s.vectors.methods = emb.NewIndex("")
	s.host.EmbeddingRPC = s.vectors.serve
}
func (v *vectorService) start() {
	v.started.Store(true)
	v.configure()
	v.wg.Go(v.manageGPU)
	v.wg.Go(v.maintain)
}
func (v *vectorService) close() {
	if v == nil {
		return
	}
	v.started.Store(false)
	v.stop()
	v.wg.Wait()
	v.s.engine.SetVectorQuery(nil)
}
func (v *vectorService) settings() (bool, map[string]string) {
	d := &v.s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	allowed := map[string]string{}
	for id, epoch := range d.state.Embedding {
		allowed[id] = epoch
	}
	return d.state.GPU, allowed
}
func (v *vectorService) permission(id string) string {
	epoch := v.s.ownerEpochs()[id]
	if epoch == "" || v.ctx.Err() != nil {
		return ""
	}
	d := &v.s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state.Embedding[id] != epoch {
		return ""
	}
	return epoch
}
func (v *vectorService) configure() {
	select {
	case v.wakeGPU <- struct{}{}:
	default:
	}
	select {
	case v.wakeIndex <- struct{}{}:
	default:
	}
}
func (v *vectorService) action(ctx context.Context, a request) (any, error) {
	if a.Op != "embedding.allow" && a.Op != "embedding.revoke" && a.Peer != "" {
		return nil, c.ErrDenied
	}
	if a.Op == "embedding.status" {
		return v.status(), nil
	}
	if a.Op == "embedding.devices" {
		return emb.Devices(ctx)
	}
	v.control.Lock()
	defer v.control.Unlock()
	if v.ctx.Err() != nil {
		return nil, c.ErrDisabled
	}
	if a.Op == "embedding.setup" || a.Op == "embedding.cancel" {
		on, _ := v.settings()
		v.mu.Lock()
		defer v.mu.Unlock()
		if a.Op == "embedding.cancel" {
			if v.cancelSetup != nil {
				v.cancelSetup()
			}
			return true, nil
		}
		if on || v.setup != nil || !emb.Supported() {
			return nil, c.ErrConflict
		}
		v.setup, v.cancelSetup = context.WithCancel(v.ctx)
		v.note = "正在准备本机编码环境"
		v.configure()
		return true, nil
	}
	if a.Op == "embedding.start" {
		v.mu.RLock()
		installing := v.setup != nil
		v.mu.RUnlock()
		if installing || !emb.Supported() {
			return nil, c.ErrDisabled
		}
		if a.ID != "" && a.ID != "auto" {
			ds, err := emb.Devices(ctx)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(ds, func(d emb.Device) bool { return d.UUID == a.ID }) {
				return nil, c.ErrInvalid
			}
		}
	}
	d := &v.s.desk
	epoch := v.s.ownerEpochs()[a.Peer]
	if a.Op == "embedding.allow" && epoch == "" {
		return nil, c.ErrDenied
	}
	if !slices.Contains([]string{"embedding.allow", "embedding.revoke", "embedding.start", "embedding.stop", "embedding.share", "embedding.private"}, a.Op) {
		return nil, c.ErrInvalid
	}
	d.mu.Lock()
	switching := a.Op == "embedding.start" && d.state.GPU
	if switching && (a.ID == "" || a.ID == d.state.GPUDevice) {
		d.mu.Unlock()
		return nil, c.ErrConflict
	}
	err := d.update(func(st *deskState) {
		switch a.Op {
		case "embedding.share", "embedding.private":
			st.GPUPrivate = a.Op == "embedding.private"
		case "embedding.allow":
			if st.Embedding == nil {
				st.Embedding = map[string]string{}
			}
			st.Embedding[a.Peer] = epoch
		case "embedding.revoke":
			delete(st.Embedding, a.Peer)
		case "embedding.start", "embedding.stop":
			st.GPU = a.Op == "embedding.start"
			if st.GPU && a.ID != "" {
				st.GPUDevice = a.ID
			}
		}
	})
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	if a.Op == "embedding.stop" || switching {
		v.note = ""
		if v.cancelGPU != nil {
			v.cancelGPU()
		}
	}
	delete(v.peers, a.Peer)
	v.mu.Unlock()
	v.configure()
	return true, nil
}
func (v *vectorService) status() embeddingStatus {
	gpu, peers := v.settings()
	s := embeddingStatus{Counts: v.index.Counts(), Enabled: gpu || len(peers) > 0, GPU: gpu, Queries: v.queries.Load(), Fallbacks: v.fallbacks.Load(), Repairs: v.repairs.Load()}
	s.Supported = emb.Supported()
	v.s.desk.mu.Lock()
	s.Selected = v.s.desk.state.GPUDevice
	s.Sharing = !v.s.desk.state.GPUPrivate
	v.s.desk.mu.Unlock()
	v.mu.RLock()
	defer v.mu.RUnlock()
	s.Installing = v.setup != nil
	s.Info = v.note
	if s.Info == "" && v.indexWarning {
		s.Info = "向量索引更新失败，稍后重试"
	}
	if gpu && v.local != nil && v.activeDevice == s.Selected {
		if info := v.local.Info(); info.Ready() {
			s.Device = info.GPU
			s.Free, s.Batch = info.FreeMiB, info.Batch
			s.Providers++
		}
	}
	for id, p := range v.peers {
		if peers[id] == p.epoch && p.info.Ready() && time.Since(p.checked) < 10*time.Second {
			s.Providers++
		}
	}
	return s
}
func (v *vectorService) gpu() *emb.Server {
	d := &v.s.desk
	d.mu.Lock()
	on := d.state.GPU
	d.mu.Unlock()
	if !on || v.ctx.Err() != nil {
		return nil
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.local
}

// Serialized with the GPU lifecycle, independent of request and UI timeouts.
func (v *vectorService) prepareGPU(ctx context.Context) {
	err := emb.Setup(ctx, func(note string) { v.mu.Lock(); v.note = note; v.mu.Unlock() })
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case ctx.Err() != nil:
		v.note = "已取消准备"
	case err != nil:
		v.note = err.Error()
	default:
		v.note = "环境已准备，可以启用本机 GPU"
	}
	v.cancelSetup()
	v.setup, v.cancelSetup = nil, nil
}

// The encoder is a supervised child of the node. A missing device, low
// VRAM, unverified placement or process failure never launches a CPU build.
func (v *vectorService) manageGPU() {
	var server *emb.Server
	var current string
	defer func() {
		if server != nil {
			server.Close()
		}
	}()
	var retry time.Time
	delay := 2 * time.Second
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-v.ctx.Done():
			return
		case <-v.wakeGPU:
		case <-tick.C:
		}
		on, _ := v.settings()
		v.s.desk.mu.Lock()
		requested := v.s.desk.state.GPUDevice
		v.s.desk.mu.Unlock()
		if server != nil && (!on || requested != current || !server.Info().Ready()) {
			v.mu.Lock()
			if v.cancelGPU != nil {
				v.cancelGPU()
				v.cancelGPU = nil
			}
			v.local = nil
			if v.setup == nil {
				v.note = ""
			}
			v.mu.Unlock()
			server.Close()
			server = nil
			retry = time.Time{}
		}
		if !on {
			retry = time.Time{}
			delay = 2 * time.Second
			v.mu.RLock()
			setup := v.setup
			v.mu.RUnlock()
			if setup != nil {
				v.prepareGPU(setup)
			}
			continue
		}
		if server != nil || time.Now().Before(retry) {
			continue
		}
		v.control.Lock()
		if on, _ := v.settings(); !on {
			v.control.Unlock()
			continue
		}
		v.s.desk.mu.Lock()
		selected := v.s.desk.state.GPUDevice
		v.s.desk.mu.Unlock()
		run, cancel := context.WithCancel(v.ctx)
		v.mu.Lock()
		v.cancelGPU = cancel
		v.note = "正在核验本机 GPU"
		v.mu.Unlock()
		v.control.Unlock()
		cfg := emb.DefaultGPU()
		if selected != "" && selected != "auto" {
			cfg.Device = selected
		}
		gpu, err := emb.OpenCUDA(run, cfg)
		if err != nil {
			v.mu.Lock()
			v.cancelGPU = nil
			if run.Err() == nil {
				retry = time.Now().Add(delay)
				delay = min(delay*2, 20*time.Second)
				v.note = err.Error()
			} else {
				v.note = ""
			}
			cancel()
			v.mu.Unlock()
			continue
		}
		if on, _ := v.settings(); !on || run.Err() != nil {
			cancel()
			gpu.Close()
			continue
		}
		delay = 2 * time.Second
		current = selected
		server = emb.NewServer(gpu)
		v.mu.Lock()
		v.local = server
		v.activeDevice = selected
		v.note = ""
		v.mu.Unlock()
		select {
		case v.wakeIndex <- struct{}{}:
		default:
		}
	}
}

// Blocking inbound encoding does not revoke pairing or disable local search.
func (v *vectorService) serving(id string) string {
	d := &v.s.desk
	d.mu.Lock()
	private := d.state.GPUPrivate
	d.mu.Unlock()
	if private {
		return ""
	}
	return v.permission(id)
}
func (v *vectorService) serve(ctx context.Context, p c.Principal, r c.Request) (any, error) {
	if !v.started.Load() {
		return nil, c.ErrDisabled
	}
	epoch := v.serving(p.Node)
	if epoch == "" {
		return nil, c.ErrDenied
	}
	server := v.gpu()
	if server == nil || !server.Info().Ready() {
		return nil, c.ErrDisabled
	}
	if r.Capability == emb.Describe {
		return server.Info(), nil
	}
	if r.Capability != emb.Batch && r.Capability != emb.Encode {
		return nil, c.ErrUnsupported
	}
	var q emb.Request
	if decodeLocal(r.Arguments, &q) != nil || !q.Valid() || q.Query != (r.Capability == emb.Encode) {
		return nil, c.ErrInvalid
	}
	reply, err := server.Submit(ctx, p.Node, q)
	if errors.Is(err, emb.ErrBusy) {
		return nil, c.ErrConflict
	}
	if err != nil {
		return nil, c.ErrOffline
	}
	if epoch != v.serving(p.Node) || v.gpu() != server {
		return nil, c.ErrDenied
	}
	return reply, nil
}
func (v *vectorService) remote(ctx context.Context, id, op string, in, out any) error {
	return v.s.host.Call(ctx, v.s.link, id, bridge.Share{Task: emb.Task}, op, in, out)
}

// Refresh only explicitly approved peers. A bounded rotating sample and
// short leases keep this independent of the number of subnet members.
func (v *vectorService) discover(allow map[string]string) {
	epochs := v.s.ownerEpochs()
	var ids []string
	v.mu.Lock()
	for id, p := range v.peers {
		if allow[id] != p.epoch || epochs[id] != p.epoch {
			delete(v.peers, id)
		}
	}
	for id, e := range allow {
		interval := 2500 * time.Millisecond
		if !v.peers[id].info.Ready() {
			interval = 30 * time.Second
		}
		if e != "" && e == epochs[id] && time.Since(v.peers[id].checked) > interval {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b string) int { return v.peers[a].checked.Compare(v.peers[b].checked) })
	v.mu.Unlock()
	var probes sync.WaitGroup
	for _, id := range ids[:min(len(ids), 2)] {
		probes.Go(func() {
			ctx, cancel := context.WithTimeout(v.ctx, 850*time.Millisecond)
			defer cancel()
			start := time.Now()
			var d emb.Description
			err := v.remote(ctx, id, emb.Describe, nil, &d)
			if err != nil || !d.Ready() || v.permission(id) != allow[id] {
				d = emb.Description{}
			}
			v.mu.Lock()
			v.peers[id] = vectorPeer{allow[id], time.Now(), time.Since(start), d}
			v.mu.Unlock()
		})
	}
	probes.Wait()
}
func (v *vectorService) maintain() {
	var previous rhyax.MemoryGeneration
	purge := true
	enabled := false
	activate := func(ready bool) {
		if ready == enabled {
			return
		}
		enabled = ready
		if ready {
			v.s.engine.SetVectorQuery(v.prepare)
		} else {
			v.s.engine.SetVectorQuery(nil)
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-v.ctx.Done():
			return
		case <-tick.C:
		case <-v.wakeIndex:
		}
		on, allow := v.settings()
		if !on && len(allow) == 0 {
			activate(false)
			previous = rhyax.MemoryGeneration{}
			if purge {
				// Explicit opt-out removes only the derived cache. A network
				// outage never takes this path, even with zero live GPUs.
				err := v.index.Reconcile(v.ctx, func() emb.Inventory { return emb.Inventory{} }, nil)
				purge = err != nil
				v.mu.Lock()
				v.indexWarning = purge
				v.mu.Unlock()
			}
			continue
		}
		purge = true
		// A healthy provider need not probe clients in the reverse direction.
		var local emb.Description
		if gpu := v.gpu(); gpu != nil {
			local = gpu.Info()
		}
		if len(allow) > 0 && (!local.Ready() || local.Queue > 0 || local.BusyPercent >= 85) {
			v.discover(allow)
		}
		available := v.status().Providers > 0
		// Do not walk and redact the entire Git history every idle tick.
		generation := v.s.engine.MemoryGeneration()
		pending := v.index.Counts().Pending
		if previous == generation && (!available || pending == 0) {
			activate(available && pending == 0 && v.index.Counts().Indexed > 0)
			continue
		}
		var encode emb.Encoder
		if available {
			encode = v.encode
		}
		ctx, cancel := context.WithTimeout(v.ctx, 5*time.Second)
		err := v.index.Reconcile(ctx, v.inventory, encode)
		cancel()
		if err == nil {
			previous = generation
		}
		counts := v.index.Counts()
		activate(available && err == nil && counts.Pending == 0 && counts.Indexed > 0)
		v.mu.Lock()
		v.indexWarning = err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, emb.ErrUnavailable) && !errors.Is(err, context.DeadlineExceeded)
		v.mu.Unlock()
	}
}
func (v *vectorService) inventory() emb.Inventory {
	scope, items := v.s.engine.IndexableMemory()
	return emb.Inventory{Scope: scope, Items: items}
}
func (v *vectorService) prepare(ctx context.Context, text string) (c.MemoryRetriever, error) {
	if counts := v.index.Counts(); counts.Indexed == 0 || counts.Pending > 0 {
		v.fallbacks.Add(1)
		return nil, emb.ErrUnavailable
	}
	q := emb.Request{Space: emb.Space, Texts: []string{emb.QueryText(text)}, Query: true}
	r, err := v.encode(ctx, q)
	if err != nil {
		v.fallbacks.Add(1)
		return nil, err
	}
	v.queries.Add(1)
	return v.index.Prepared(r.Vectors[0]), nil
}

type vectorRoute struct {
	id, epoch string
	cost      int
}

func (v *vectorService) routes() []vectorRoute {
	var choices []vectorRoute
	if g := v.gpu(); g != nil {
		if d := g.Info(); d.Ready() {
			choices = append(choices, vectorRoute{cost: d.Queue*25 + d.BusyPercent/2})
		}
	}
	v.mu.RLock()
	for id, p := range v.peers {
		if time.Since(p.checked) < 10*time.Second && p.info.Ready() {
			choices = append(choices, vectorRoute{id, p.epoch, 5 + p.info.Queue*25 + p.info.BusyPercent/2 + int(p.latency.Milliseconds())})
		}
	}
	v.mu.RUnlock()
	rand.Shuffle(len(choices), func(i, j int) { choices[i], choices[j] = choices[j], choices[i] })
	choices = choices[:min(len(choices), 2)]
	if len(choices) == 2 && choices[0].cost > choices[1].cost {
		choices[0], choices[1] = choices[1], choices[0]
	}
	return choices
}
func (v *vectorService) encode(ctx context.Context, q emb.Request) (emb.Response, error) {
	if !q.Valid() {
		return emb.Response{}, emb.ErrInvalid
	}
	op := emb.Batch
	if q.Query {
		op = emb.Encode
	}
	for _, route := range v.routes() {
		if ctx.Err() != nil || v.ctx.Err() != nil {
			break
		}
		var reply emb.Response
		var err error
		if route.id == "" {
			g := v.gpu()
			if g == nil {
				continue
			}
			reply, err = g.Submit(ctx, v.s.host.Node, q)
			if g != v.gpu() {
				continue
			}
		} else {
			if v.permission(route.id) != route.epoch {
				continue
			}
			err = v.remote(ctx, route.id, op, q, &reply)
			if v.permission(route.id) != route.epoch {
				continue
			}
			if err != nil || reply.Verify(q) != nil {
				if !errors.Is(err, c.ErrConflict) && ctx.Err() == nil {
					v.mu.Lock()
					delete(v.peers, route.id)
					v.mu.Unlock()
				}
				continue
			}
		}
		if err == nil && ctx.Err() == nil && v.ctx.Err() == nil && reply.Verify(q) == nil {
			if !q.Query {
				v.repairs.Add(uint64(len(q.Texts)))
			}
			return reply, nil
		}
	}
	return emb.Response{}, emb.ErrUnavailable
}
