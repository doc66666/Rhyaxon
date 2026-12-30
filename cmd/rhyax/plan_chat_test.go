package main

import (
	"encoding/json"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestActionReplayAfterRevisionAndRestart(t *testing.T) {
	st := c.PlanStep{ID: "publish", Node: "owner/deploy", Delivery: "action", Depends: []string{"build"}, Check: "publish the build"}
	v := &voyage{view: planProgress{ID: "S-actions", Steps: []c.PlanStep{st}, Required: map[string]uint64{"publish": 1}, Applied: map[string]uint64{}, State: map[string]string{}, Deliveries: map[string]bridge.Delivery{"build": {Kind: "files", Digest: "original"}}}}
	results := map[string]string{"build": "ready"}
	v.recovery.Actions = map[string]actionReceipt{"publish": {Inputs: v.actionInputsLocked(st, results), Result: "live", Delivery: bridge.Delivery{Kind: "action", Checks: []string{"verified"}}}}
	raw, err := json.Marshal(v.recovery)
	if err != nil {
		t.Fatal(err)
	}
	v.recovery = continuation{}
	if err = json.Unmarshal(raw, &v.recovery); err != nil {
		t.Fatal(err)
	}
	results["build"] = "reviewer rephrased feedback"
	if !v.reuseActionLocked(st, results) || results["publish"] != "live" || v.view.Applied["publish"] != 1 || len(v.view.Deliveries["publish"].Checks) != 1 {
		t.Fatal("lost original receipt")
	}
	v.view.Deliveries["build"] = bridge.Delivery{Kind: "files", Digest: "changed"}
	if v.reuseActionLocked(st, results) {
		t.Fatal("different artifacts")
	}
	v.view.Deliveries["build"] = bridge.Delivery{Kind: "files", Digest: "original"}
	v.view.Required["publish"]++
	if v.reuseActionLocked(st, results) {
		t.Fatal("new user request")
	}
}
