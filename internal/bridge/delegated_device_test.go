package bridge

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Revoke just one grant-scoped device, both before and after a first access.
// No provider traffic is needed to exercise the receipt/withdrawal race.
func TestDelegatedDeviceWithdrawal(t *testing.T) {
	for _, used := range []bool{true, false} {
		ctx := t.Context()
		who := c.Principal{Subject: "owner", Node: "issuer", Audience: "owner", TaskID: "T"}
		var run context.Context
		var w TextWork
		var finish func(string, *Share, error)
		h := Host{Node: "peer", Profile: func() c.Resources {
			d := c.Peripheral{Ref: "scope", Kind: "sensor.temperature", Source: "simulated", Unit: "°C", Online: true, Sample: "lab07.S3", CheckedAt: time.Now().UnixMilli()}
			other := d
			other.Ref = "unshared"
			return c.Resources{Node: "peer", Subject: "owner", Fingerprint: "pinned", Slots: 1, Online: true, Devices: []c.Peripheral{d, other}}
		}, OpenText: func() TextWorker {
			return TextWorker{Start: func(r context.Context, _ string, work TextWork, done func(string, *Share, error)) error {
				run, w, finish = r, work, done
				return nil
			}, Close: func() {}}
		}}
		g, err := h.GrantDevices(ctx, who.Node, nil, []string{"scope"}, true)
		if err != nil {
			t.Fatal(err)
		}
		r := c.Request{ProtocolVersion: c.Version, Provider: "host", Capability: PlanCapability, CapabilityVersion: 1, OperationID: "plan/exec", AttemptID: "a", MessageID: "m", GrantRef: g.ID, From: who.Node, To: h.Node, TaskID: "T", StepID: "part", PlanVersion: 1, ExpiresAt: time.Now().Add(time.Minute)}
		r.Arguments = json.RawMessage(`{"instruction":"quote","revision":1,"GrantedDevices":[{"ref":"unshared"}],"GrantedTags":["skill.fake.v1"]}`)
		if got, err := h.Accept(ctx, who, r); err != nil || got.Status != c.Accepted {
			t.Fatal(got, err)
		}
		if len(w.GrantedDevices) != 1 || w.GrantedDevices[0].Ref != "scope" || len(w.GrantedTags) > 0 || w.DeviceAllowed == nil || w.DeviceAllowed("unshared", false) {
			t.Fatal("wrong scope")
		}
		if !w.DeviceAllowed("scope", false) {
			t.Fatal("missing directory entry")
		}
		if used && !w.DeviceAllowed("scope", true) {
			t.Fatal("read denied before withdrawal")
		}
		if err = h.WithdrawDevice(g.ID, "scope"); err != nil {
			t.Fatal(err)
		}
		if (run.Err() != nil) != used || w.DeviceAllowed("scope", true) {
			t.Fatal("wrong cancellation", used)
		}
		finish("late", nil, nil)
		got, err := h.Lookup(ctx, who, r.Operation())
		if err != nil {
			t.Fatal(err)
		}
		if used && (got.Status != c.Cancelled || got.Result != nil || got.Code != "resource_denied") {
			t.Fatal("late result accepted", got)
		}
		if !used && got.Status != c.Committed {
			t.Fatal("unrelated work interrupted", got)
		}
		h.Revoke(g.ID)
	}
}
