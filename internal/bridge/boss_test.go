package bridge

import (
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"strconv"
	"testing"
)

func TestSwarmCountsConfirmedEdges(t *testing.T) {
	for _, route := range []string{"ABABA", "ABCABCA", "ABCDABCDA"} {
		var history []Hop
		for i, n := range route {
			h := Hop{Node: string(n), Operation: strconv.Itoa(i)}
			history = append(history, h, h)
			if got := SwarmFrozen(history); got != (i == len(route)-1) {
				t.Fatalf("route %s at %d: frozen=%v", route, i, got)
			}
		}
		history[2].Evidence = "new proof"
		if SwarmFrozen(history) {
			t.Fatal("verified progress ignored")
		}
	}
	if CheckHandoff([]Hop{{"A", "1", ""}}, false) != c.ErrOffline {
		t.Fatal("offline boss")
	}
	var history []Hop
	for i := 0; i <= 32; i++ {
		id := strconv.Itoa(i)
		history = append(history, Hop{id, id, id})
		if CheckHandoff(history, true) != nil {
			t.Fatalf("progressing handoff denied after %d", i)
		}
	}
	if SwarmFrozen(history) {
		t.Fatal("progress should only reset the statistical window")
	}
	if !SwarmFrozen([]Hop{{"A", "1", "old"}, {"B", "2", "new"}, {"A", "3", "old"}, {"B", "4", "new"}, {"A", "5", "old"}, {"B", "6", "new"}}) {
		t.Fatal("replayed evidence")
	}
}
