package rhyax

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestDeskRunArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	quotes := make(chan *Exchange, 2)
	model := contextModelFunc(func(ctx context.Context, in Input) (string, error) { quotes <- in.Quote; return "ok", nil })
	e, err := New(path, model)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.mu.Lock()
	when := time.Now().AddDate(0, 0, -5)
	m := e.notice("旧值 41", nil)
	m.At = when.UnixMilli()
	e.recordRun(m, "T1", "盘点", "F1")
	id := m.RunID
	newer := e.notice("新值 86", nil)
	e.recordRun(newer, "T1", "盘点", "F2")
	(contextAxon{}).rotate(e, time.Now())
	err = e.commit()
	archived := e.owner().messageByID(m.ID) == nil
	e.mu.Unlock()
	if err != nil || !archived {
		t.Fatal(err, archived)
	}
	r, err := e.OpenTimerRun(id)
	if err != nil || r.Body != "旧值 41" || !r.Read {
		t.Fatal(err, r)
	}
	e.Close()
	e2, err := New(path, model)
	if err != nil {
		t.Fatal(err)
	}
	defer e2.Close()
	if rs := e2.TimerRuns(); len(rs) != 2 || !rs[0].Read || rs[1].Read || rs[0].ID == rs[1].ID {
		t.Fatal(rs)
	}
	in := DeviceInput{Run: id, Key: "archived-result", Text: "按这一份接着算"}
	first, err := e2.SubmitDevice("A", in)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := e2.SubmitDevice("A", in); err != nil || second != first {
		t.Fatal(second, err)
	}
	in.Text = "不同内容"
	if _, err = e2.SubmitDevice("A", in); err == nil {
		t.Fatal("reused receipt with changed contents")
	}
	select {
	case q := <-quotes:
		if q == nil || q.Answer != "旧值 41" {
			t.Fatal(q)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing quote")
	}
	if _, err = e2.OpenTimerRun("fake"); !errors.Is(err, errRunGone) {
		t.Fatal(err)
	}
}
