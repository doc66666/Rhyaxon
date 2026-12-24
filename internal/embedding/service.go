// Package embedding implements the GPU-only encoder and the derived local
// vector cache. No model data or credentials cross the mesh.
package embedding

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	ModelSHA   = "06507c7b42688469c4e7298b0a1e16deff06caf291cf0a5b278c308249c3e439"
	Space      = "qwen3-embedding-0.6b/Q8_0/last/l2/1024/v1/" + ModelSHA
	Dimensions = 1024
	MaxBatch   = 8
	MaxBytes   = 480
	Task       = "embedding"
	Describe   = "embedding.describe"
	Encode     = "embedding.encode"
	Batch      = "embedding.batch"
)

var (
	ErrUnavailable = errors.New("GPU 编码服务暂不可用")
	ErrBusy        = errors.New("GPU 编码队列繁忙")
	ErrInvalid     = errors.New("向量格式或模型版本不匹配")
)

type Description struct {
	Space                       string
	GPU                         string
	FreeMiB, BusyPercent, Queue int
	Batches, Inputs             uint64
	Batch                       int `json:",omitempty"`
}

func (d Description) Ready() bool {
	return d.Space == Space && d.GPU != "" && d.FreeMiB >= minHeadroom && d.BusyPercent >= 0 && d.BusyPercent <= 100 && d.Queue >= 0 && d.Queue <= 24 && d.Batch >= 0 && d.Batch <= MaxBatch
}

type Request struct {
	Space string
	Texts []string
	Query bool
}

func (r Request) Valid() bool {
	if r.Space != Space || len(r.Texts) == 0 || len(r.Texts) > MaxBatch || r.Query && len(r.Texts) != 1 {
		return false
	}
	for _, s := range r.Texts {
		if !utf8.ValidString(s) || len(s) > MaxBytes || strings.TrimSpace(s) == "" {
			return false
		}
	}
	return true
}

// Vector uses little-endian normalized float32 with a fixed model fingerprint.
// []byte is base64 on the JSON wire, avoiding lossy decimal conversions.
type Vector []byte

func (v Vector) Similarity(w Vector) float64 {
	if len(v) != 4*Dimensions || len(w) != len(v) {
		return math.NaN()
	}
	var sum float64
	for i := 0; i < len(v); i += 4 {
		sum += float64(math.Float32frombits(binary.LittleEndian.Uint32(v[i:]))) * float64(math.Float32frombits(binary.LittleEndian.Uint32(w[i:])))
	}
	return sum
}
func (v Vector) Valid() bool { return math.Abs(v.Similarity(v)-1) < .001 }

type Response struct {
	Space   string
	Digest  string
	Vectors []Vector
}

func (r Request) digest() string {
	h := sha256.New()
	for _, s := range r.Texts {
		binary.Write(h, binary.LittleEndian, uint32(len(s)))
		h.Write([]byte(s))
	}
	return hex.EncodeToString(h.Sum(nil))
}
func (r Response) Verify(q Request) error {
	if !q.Valid() || r.Space != q.Space || r.Digest != q.digest() || len(r.Vectors) != len(q.Texts) {
		return ErrInvalid
	}
	for _, v := range r.Vectors {
		if !v.Valid() {
			return ErrInvalid
		}
	}
	return nil
}

type Backend interface {
	Info() Description
	Infer(context.Context, []string) ([]Vector, error)
	Close()
}
type job struct {
	ctx    context.Context
	req    Request
	answer chan reply
}
type reply struct {
	value Response
	err   error
}
type Server struct {
	gpu             Backend
	ctx             context.Context
	stop            context.CancelFunc
	done            chan struct{}
	urgent, bulk    chan job
	mu              sync.Mutex
	active          map[string]int
	batches, inputs atomic.Uint64
}

func NewServer(gpu Backend) *Server {
	ctx, stop := context.WithCancel(context.Background())
	s := &Server{gpu: gpu, ctx: ctx, stop: stop, done: make(chan struct{}), urgent: make(chan job, 16), bulk: make(chan job, 8), active: map[string]int{}}
	go s.run()
	return s
}
func (s *Server) Close() { s.stop(); <-s.done }
func (s *Server) Info() Description {
	if s.ctx.Err() != nil {
		return Description{}
	}
	d := s.gpu.Info()
	d.Queue = len(s.urgent) + len(s.bulk)
	d.Batches = s.batches.Load()
	d.Inputs = s.inputs.Load()
	return d
}
func (s *Server) Submit(ctx context.Context, peer string, r Request) (Response, error) {
	if !r.Valid() {
		return Response{}, ErrInvalid
	}
	if ctx.Err() != nil {
		return Response{}, ctx.Err()
	}
	if !s.Info().Ready() {
		return Response{}, ErrUnavailable
	}
	s.mu.Lock()
	if s.active[peer] >= 4 {
		s.mu.Unlock()
		return Response{}, ErrBusy
	}
	s.active[peer]++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active[peer]--
		if s.active[peer] == 0 {
			delete(s.active, peer)
		}
		s.mu.Unlock()
	}()
	j := job{ctx, r, make(chan reply, 1)}
	q := s.bulk
	if r.Query {
		q = s.urgent
	}
	select {
	case q <- j:
	default:
		return Response{}, ErrBusy
	}
	select {
	case <-ctx.Done():
		return Response{}, ctx.Err()
	case <-s.ctx.Done():
		return Response{}, ErrUnavailable
	case res := <-j.answer:
		return res.value, res.err
	}
}
func (s *Server) run() {
	defer close(s.done)
	defer s.gpu.Close()
	interactive := 0
	for s.ctx.Err() == nil {
		var first job
		// Bound starvation of a pending repair under sustained query traffic.
		priority := s.urgent
		if interactive >= 4 {
			priority = s.bulk
		}
		select {
		case first = <-priority:
		default:
			select {
			case <-s.ctx.Done():
				return
			case first = <-s.urgent:
			case first = <-s.bulk:
			}
		}
		if first.ctx.Err() != nil {
			continue
		}
		if first.req.Query {
			interactive++
		} else {
			interactive = 0
		}
		group := []job{first}
		// Only coalesce one-text interactive requests. Index batches are already
		// bounded and never hold a query waiting for the rest of the backlog.
		if first.req.Query {
			capacity := s.gpu.Info().Batch
			if capacity <= 0 {
				capacity = MaxBatch
			}
			timer := time.NewTimer(3 * time.Millisecond)
		gather:
			for len(group) < capacity {
				select {
				case j := <-s.urgent:
					if j.ctx.Err() == nil {
						group = append(group, j)
					}
				case <-timer.C:
					break gather
				case <-s.ctx.Done():
					timer.Stop()
					return
				}
			}
			timer.Stop()
		}
		var texts []string
		for _, j := range group {
			texts = append(texts, j.req.Texts...)
		}
		ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
		vectors, err := s.gpu.Infer(ctx, texts)
		cancel()
		if err == nil && len(vectors) != len(texts) {
			err = ErrInvalid
		}
		if err == nil {
			s.batches.Add(1)
			s.inputs.Add(uint64(len(texts)))
		}
		for _, j := range group {
			if err != nil {
				j.answer <- reply{err: err}
				continue
			}
			n := len(j.req.Texts)
			v := Response{Space, j.req.digest(), vectors[:n:n]}
			vectors = vectors[n:]
			j.answer <- reply{v, v.Verify(j.req)}
		}
	}
}
