package rhyax

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/pool"
)

func TestContextHistoryMetadata(t *testing.T) {
	store, err := pool.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{pool: store, state: State{Sessions: []*Session{{ID: "resident"}}}}
	run := func(scope string, parents ...string) string {
		t.Helper()
		turn, err := store.Begin(scope, "hidden-worker", "hidden-goal", []string{"hidden-tag"}, parents)
		if err != nil {
			t.Fatal(err)
		}
		if err = turn.Finish("end", "hidden-result"); err != nil {
			t.Fatal(err)
		}
		return turn.Head()
	}
	first := run("resident")
	left, right := run("resident", first), run("resident", first)
	merge := run("resident", left, right)
	other := run("other")
	history := e.ContextHistory()
	if len(history) != 8 || history[0].ID != merge || history[1].Stage != "start" ||
		!slices.Equal(history[1].Parents, []string{left, right}) || history[0].At <= 0 {
		t.Fatalf("incorrect local history: %+v", history)
	}
	data, err := json.Marshal(history)
	if err != nil || strings.Contains(string(data), "hidden-") || strings.Contains(string(data), other) {
		t.Fatal("private turn data included in the version list", err)
	}
}
