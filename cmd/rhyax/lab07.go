package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	l "github.com/doc66666/Rhyaxon/internal/learning"
)

// Pending changes and unapproved exports remain on this host. A pending change is
// server-owned, bound to one report and expires on restart or supersession.
type reviewLedger struct {
	mu       sync.Mutex
	path     string
	exp      *l.Experiment
	store    *l.Store
	table    *l.Table
	sampling bool
	draft    *labDraft
	pending  *reviewChoice
	now      func() time.Time
	access   map[string]labAccess
	turn     uint64
}
type reviewChoice struct {
	actor     string
	ID        string       `json:"id"`
	Base      string       `json:"base"`
	Candidate l.Correction `json:"candidate"`
}
type labView struct {
	Version    string        `json:"version,omitempty"`
	SourceName string        `json:"sourceName,omitempty"`
	Focus      string        `json:"focus,omitempty"`
	Ready      bool          `json:"ready"`
	Sources    []c.Citation  `json:"sources,omitempty"`
	Task       string        `json:"task"`
	Digest     string        `json:"digest"`
	Current    l.Report      `json:"current"`
	Previous   *l.Report     `json:"previous,omitempty"`
	Comparison l.Evaluation  `json:"comparison"`
	Pending    *reviewChoice `json:"pending,omitempty"`
	Rejections int           `json:"rejections"`
}

func reportSum(data []byte) string { d := sha256.Sum256(data); return hex.EncodeToString(d[:]) }
func (b *reviewLedger) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}
func (b *reviewLedger) open(path string) error {
	b.path = path
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var disk struct {
		Data   json.RawMessage
		Digest string
	}
	var exp l.Experiment
	if json.Unmarshal(raw, &disk) != nil || reportSum(disk.Data) != disk.Digest || json.Unmarshal(disk.Data, &exp) != nil || len(exp.Reports) == 0 || exp.TaskID == "" {
		return errors.New("实验 07 记录校验失败")
	}
	b.exp = &exp
	return nil
}
func (b *reviewLedger) save(exp *l.Experiment) error {
	if b.path != "" {
		raw, err := json.Marshal(exp)
		if err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(b.path), ".lab07-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(struct {
			Data   json.RawMessage
			Digest string
		}{raw, reportSum(raw)})
		if err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
		if err = os.Rename(f.Name(), b.path); err != nil {
			return err
		}
	}
	b.exp = exp
	return nil
}
func (b *reviewLedger) view(owner bool) (labView, error) {
	if b.exp == nil {
		return labView{}, nil
	}
	e := b.exp
	r := e.Current()
	raw, err := json.Marshal(r)
	if err != nil {
		return labView{}, err
	}
	g1, _ := l.LabRule("G1")
	cmp, err := l.Evaluate(g1, r.Readings)
	if err != nil {
		return labView{}, err
	}
	v := labView{Task: e.TaskID, Current: r, Comparison: cmp, Digest: reportSum(raw), Rejections: len(e.Rejected)}
	if n := len(e.Reports); n > 1 {
		prev := e.Reports[n-2]
		v.Previous = &prev
	}
	if owner && b.pending != nil && b.clock().Before(b.pending.Candidate.Confirmation.ConfirmedUntil) {
		v.Pending = b.pending
	}
	return v, nil
}
func (s *station) labAction(ctx context.Context, a request) (any, error) {
	b := &s.lesson
	b.mu.Lock()
	defer b.mu.Unlock()
	return s.labLocked(ctx, a, "", labAccess{}, "")
}

// Only local probe sampling may temporarily release the ledger lock.
func (s *station) labLocked(ctx context.Context, a request, actor string, access labAccess, version string) (any, error) {
	b := &s.lesson
	if b.table == nil {
		if a.Op == "lab07.status" {
			return labView{}, nil
		}
		return nil, errors.New("缺少已核对的实验 07 现行 G2、对照讲义或读数。请先导入教学资料包。")
	}
	owner := s.host.OwnerFor("directory")
	citations, err := b.store.Search(ctx, owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Compare: []string{"G1"}, Text: "触发条件"})
	if err != nil || len(citations) < 2 || citations[0].Source != "G2/2.1" || citations[1].Source != "G1/2.1" {
		return nil, c.ErrDisabled
	}
	if a.Op == "lab07.start" && b.exp == nil {
		x, err := l.NewLab07(rand.Text(), b.table, b.clock())
		if err != nil {
			return nil, err
		}
		if err = b.save(x); err != nil {
			return nil, err
		}
	}
	snapshot := func() (labView, error) {
		v, err := b.view(a.Op != "lab07.report")
		v.Ready = true
		v.Focus = l.Sample07().SampleID
		v.Sources = citations[:2]
		if actor != "" && err == nil {
			s.card.mu.RLock()
			v.SourceName = s.card.approved.Name
			s.card.mu.RUnlock()
			v.Version = b.version(access, v)
			if v.Pending != nil {
				// The owner's confirmation handle never leaves this device.
				p := *v.Pending
				p.ID = ""
				v.Pending = &p
			}
		}
		return v, err
	}
	v, err := snapshot()
	if err != nil {
		return nil, err
	}
	if actor != "" {
		if v.Task == "" || v.Task != access.task {
			return nil, c.ErrDenied
		}
		if a.Op == "lab07.status" {
			if version == v.Version {
				return struct {
					Unchanged bool `json:"unchanged"`
				}{true}, nil
			}
			return v, nil
		}
		if version != v.Version || b.sampling || ctx.Err() != nil {
			return nil, c.ErrConflict
		}
		if a.Op == "lab07.manual" && v.Pending != nil {
			return nil, c.ErrConflict
		}
		if v.Pending != nil {
			a.ID = b.pending.ID
			v.Pending = b.pending
		}
	}
	if a.Op == "lab07.report" && b.exp == nil {
		return nil, c.ErrDisabled
	}
	if a.Op == "lab07.status" || a.Op == "lab07.start" || a.Op == "lab07.report" {
		return v, nil
	}
	if b.exp == nil {
		return nil, c.ErrDenied
	}
	switch a.Op {
	case "lab07.preview", "lab07.share":
		return s.labExport(ctx, a, v)
	case "lab07.sample", "lab07.manual":
		if b.sampling || a.Task != "" || v.Current.Revision != 1 {
			return nil, c.ErrConflict
		}
		var q struct {
			Ref   string
			Value *float64
			Base  string
		}
		if decodeLocal(a.Payload, &q) != nil || q.Base != v.Digest {
			return nil, c.ErrConflict
		}
		b.draft = nil // Never resume a preview after a review starts, even if sampling fails.
		var sample c.Reading
		if a.Op == "lab07.sample" {
			if q.Value != nil {
				return nil, c.ErrInvalid
			}
			b.sampling = true
			seen, src := b.pending, b.store
			// Let other readers and revocations proceed while the driver is busy.
			b.mu.Unlock()
			sample, err = s.sampleDevice(ctx, q.Ref)
			b.mu.Lock()
			b.sampling = false
			if err != nil {
				return nil, err
			}
			latest, err := b.view(true)
			if err != nil || latest.Digest != v.Digest || b.pending != seen || src != b.store {
				return nil, c.ErrConflict
			}
		} else {
			if q.Ref != "" || q.Value == nil {
				return nil, c.ErrInvalid
			}
			sample = l.Sample07()
			sample.Value = q.Value
			sample.Device = "manual"
			sample.Source = "manual-entry"
		}
		if sample.Value == nil || sample.Quality != "valid" || sample.SampleID != "S3" || sample.Unit != "°C" || sample.ElapsedSeconds != 20 || sample.Revision <= 1 {
			return nil, c.ErrInvalid
		}
		cand := l.Correction{Reading: sample, Confirmation: l.Confirmation{TaskID: v.Task, GuideRevision: v.Current.Rule.GuideRevision, SampleID: sample.SampleID, ConfirmedUntil: b.clock().Add(5 * time.Minute)}}
		b.turn++
		b.pending = &reviewChoice{actor: actor, ID: rand.Text(), Base: v.Digest, Candidate: cand}
	case "lab07.confirm", "lab07.reject":
		if b.sampling || v.Pending == nil || a.ID != v.Pending.ID || v.Pending.Base != v.Digest || len(a.Payload) > 0 {
			return nil, c.ErrDenied
		}
		raw, err := json.Marshal(b.exp)
		if err != nil {
			return nil, err
		}
		var next l.Experiment
		if json.Unmarshal(raw, &next) != nil {
			return nil, c.ErrInvalid
		}
		if a.Op == "lab07.confirm" {
			if _, err = next.Correct(v.Pending.Candidate, b.clock()); err != nil {
				return nil, err
			}
		} else {
			next.Reject(v.Pending.Candidate, b.clock(), "用户拒绝")
		}
		if err = b.save(&next); err != nil {
			return nil, err
		}
		b.pending = nil
		b.turn++
	default:
		return nil, c.ErrUnsupported
	}
	return snapshot()
}
