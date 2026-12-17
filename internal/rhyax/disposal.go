package rhyax

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// Persisted with the logical removal. A failed checkpoint therefore leaves
// every original untouched. On restart the identical operation is safe.
type disposal struct {
	Heads  map[string]string `json:"heads,omitempty"`
	Days   map[string]string `json:"days,omitempty"`
	Warned bool              `json:"warned,omitempty"`
}

func (e *Engine) archiveHash(day string) (string, error) {
	if _, err := time.Parse(dayLayout, day); err != nil {
		return "", err
	}
	file := e.archivePath(day)
	info, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("暂存路径并非常规文件，已中止清理")
	}
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (e *Engine) prepareCleanup(runs, days []string) (*disposal, error) {
	heads, err := e.pool.PlanRemoval(e.owner().ID, runs)
	if err != nil {
		return nil, err
	}
	p := &disposal{Heads: heads, Days: map[string]string{}}
	for _, day := range days {
		h, err := e.archiveHash(day)
		if err != nil {
			return nil, err
		}
		p.Days[day] = h
	}
	return p, nil
}

// Only called with e.mu held, after commit or on a later maintenance tick.
// Git GC runs outside the scheduler lock. Until the next checkpoint the
// durable plan is retained and may be replayed, even if GC just completed.
func (e *Engine) drainCleanup() {
	p := e.state.PendingCleanup
	if p == nil || e.reclaiming || e.stopped || time.Now().Before(e.reclaimAfter) {
		return
	}
	err := e.pool.Hide(e.owner().ID, p.Heads)
	if err == nil {
		for day, want := range p.Days {
			hash, problem := e.archiveHash(day)
			if problem != nil {
				err = problem
				break
			}
			if hash == "missing" {
				continue
			}
			if hash != want {
				err = errors.New("归档已变化，保留现有文件")
				break
			}
			if problem = os.Remove(e.archivePath(day)); problem != nil && !os.IsNotExist(problem) {
				err = problem
				break
			}
		}
	}
	if err == nil && len(p.Heads) == 0 {
		e.state.PendingCleanup = nil
		if e.commit() != nil {
			e.rollback()
			e.reclaimAfter = time.Now().Add(time.Minute)
		}
		return
	}
	e.reclaiming = true
	e.wg.Add(1)
	go func(problem error) {
		defer e.wg.Done()
		if problem == nil {
			problem = e.pool.Collect(p.Heads)
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		e.reclaiming = false
		if e.stopped || e.state.PendingCleanup == nil {
			return
		}
		e.reclaimAfter = time.Now().Add(time.Minute)
		if problem == nil {
			e.state.PendingCleanup = nil
		} else if !e.state.PendingCleanup.Warned {
			e.state.PendingCleanup.Warned = true
			e.notice("历史已从可用列表移除，磁盘回收未完成，将自动重试。"+problem.Error(), nil)
		} else {
			return
		}
		if err := e.commit(); err != nil {
			e.rollback()
		} else if problem == nil {
			e.reclaimAfter = time.Time{}
		}
	}(err)
}
