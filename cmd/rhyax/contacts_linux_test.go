//go:build mesh && client

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/mesh"
)

func TestLinuxContactSelection(t *testing.T) {
	p := []linuxPerson{{Node: "u-a/d-1111333344", Name: "远山"}, {Node: "u-b/d-2222333344", Name: "远山"}, {Node: "u-c/d-1234567890", Name: "唯一"}}
	for _, k := range []string{"", "远山", "333344", "7890", "d-999999"} {
		if _, err := personIndex(p, k); err == nil {
			t.Fatal("unsafe selection", k)
		}
	}
	for k, i := range map[string]int{"唯一": 2, "567890": 2, p[0].Node: 0, p[1].Node: 1} {
		if j, err := personIndex(p, k); err != nil || j != i {
			t.Fatal(k, j, err)
		}
	}
	view := mesh.ContactView{Cards: []mesh.ContactCard{{Name: "青禾", Signature: []byte{7}}}}
	cards := directoryCards(view)
	b, _ := json.Marshal(cards)
	if len(cards) != 1 || cards[0].Name != "青禾" || strings.Contains(string(b), "signature") || strings.Contains(string(b), "invite") {
		t.Fatal(string(b))
	}
}

func TestLinuxRouteComparison(t *testing.T) {
	sample := map[string]any{"at": float64(1000), "directMs": float64(0), "relayMs": float64(4), "preferRelay": true}
	if got := routeComparison(sample, 30999); !strings.Contains(got, "直连 0 ms") || !strings.Contains(got, "暂时优先中继") {
		t.Fatal(got)
	}
	for _, at := range []int64{999, 31000, 36000} {
		if routeComparison(sample, at) != "" {
			t.Fatal("obsolete comparison", at)
		}
	}
	delete(sample, "directMs")
	if routeComparison(sample, 2000) != "" || routeComparison(nil, 2000) != "" {
		t.Fatal("incomplete sample")
	}
}
