package bridge

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestApprovedInboxRecoversLostAck(t *testing.T) {
	root := t.TempDir()
	ctx := t.Context()
	b, err := OpenInbox(root, "b/pc")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Principal{Node: "a/pc", Subject: "a", TaskID: "T1", Audience: "member"}
	data := []byte("selected bytes")
	r := c.Request{From: p.Node, To: "b/pc", TaskID: p.TaskID, OperationID: "write1", MessageID: "M1", AttemptID: "a1", StepID: "receive", ProtocolVersion: 1, PlanVersion: 1, Provider: "receiver", Capability: "artifact.import", CapabilityVersion: 1, ExpiresAt: time.Now().Add(time.Minute), Artifact: &c.Artifact{Ref: "opaque", Bytes: int64(len(data)), SHA256: hash(data)}}
	if _, err = b.StageApproved(ctx, p, r, bytes.NewReader([]byte("wrong"))); !errors.Is(err, c.ErrInvalid) {
		t.Fatal(err)
	}
	grant, err := b.StageApproved(ctx, p, r, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	entry := NewExternal("b/pc", b)
	r.GrantRef = "forged"
	if _, err = entry.Accept(ctx, p, r); !errors.Is(err, c.ErrDenied) {
		t.Fatal(err)
	}
	r.GrantRef = grant
	if v, err := entry.Accept(ctx, p, r); err != nil || v.Status != c.Committed {
		t.Fatal(err, v)
	}
	b, err = OpenInbox(root, "b/pc")
	if err != nil {
		t.Fatal(err)
	}
	entry = NewExternal("b/pc", b)
	if v, err := entry.Lookup(ctx, p, r.Operation()); err != nil || v.Status != c.Committed {
		t.Fatal(err, v)
	}
	r.MessageID = "new"
	if v, err := entry.Accept(ctx, p, r); err != nil || v.Status != c.Committed {
		t.Fatal(err, v)
	}
	r.Artifact.Ref = "substitution"
	if _, err = entry.Accept(ctx, p, r); !errors.Is(err, c.ErrDenied) {
		t.Fatal(err)
	}
	p.TaskID = "T2"
	if _, err = entry.Lookup(ctx, p, r.Operation()); !errors.Is(err, c.ErrDenied) {
		t.Fatal(err)
	}
	p.TaskID = r.TaskID
	r.OperationID = "cancel"
	r.GrantRef, err = b.StageApproved(ctx, p, r, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if v, err := entry.Cancel(ctx, p, r.Operation()); err != nil || v.Status != c.Cancelled {
		t.Fatal(err, v)
	}
	if v, err := entry.Accept(ctx, p, r); err != nil || v.Status != c.Cancelled {
		t.Fatal(err, v)
	}
}
func TestScreenScopeAndRevoke(t *testing.T) {
	ctx := context.Background()
	h := Host{Node: "a/pc"}
	s, err := h.Share(ctx, "b/pc", "screen", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if h.Frame(s.ID, []byte("not jpeg")) == nil {
		t.Fatal("bad image")
	}
	var buf bytes.Buffer
	if err = jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	if err = h.Frame(s.ID, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	p := c.Principal{Subject: "b", Node: "b/pc", TaskID: s.Task, Audience: "member"}
	r := c.Request{ProtocolVersion: 1, Provider: "host", Capability: "screen.preview", CapabilityVersion: 1, GrantRef: s.ID, ExpiresAt: time.Now().Add(time.Minute), From: p.Node, To: h.Node, TaskID: s.Task, StepID: "s", AttemptID: "a", PlanVersion: 1, OperationID: "op", MessageID: "m"}
	if _, err = h.Accept(ctx, p, r); err != nil {
		t.Fatal(err)
	}
	r.Capability = "screen.input"
	if _, err = h.Accept(ctx, p, r); !errors.Is(err, c.ErrUnsupported) {
		t.Fatal(err)
	}
	r.Capability = "screen.preview"
	other := p
	other.Node = "b/other"
	r.From = other.Node
	if _, err = h.Accept(ctx, other, r); !errors.Is(err, c.ErrDenied) {
		t.Fatal(err)
	}
	r.From = p.Node
	h.Revoke(s.ID)
	if _, err = h.Accept(ctx, p, r); !errors.Is(err, c.ErrDenied) {
		t.Fatal(err)
	}
}
func TestResourcesRequireLiveScopeAndAllDependencies(t *testing.T) {
	now := time.Now()
	digest := hash([]byte("approved"))
	good := c.Resources{Node: "lab/a", Subject: "lab", Fingerprint: "pin", Online: true, CPU: 8, Slots: 1, OS: "windows", Arch: "amd64", Tags: []string{"开发"}, Tools: []string{"go", "git"}, Files: []c.Artifact{{SHA256: digest}}, Expires: now.Add(time.Minute)}
	busy, old, missing := good, good, good
	busy.Slots = 0
	old.Expires = now
	missing.Files = nil
	hits, err := Match([]c.Resources{busy, old, missing, good}, c.Needs{CPU: 4, OS: "windows", Tools: []string{"Go"}, Tags: []string{"开发"}, SHA256: []string{digest}}, now)
	if err != nil || len(hits) != 1 || hits[0].Node != good.Node {
		t.Fatal(hits, err)
	}
	if _, err = Labels([]string{"C:/private"}); !errors.Is(err, c.ErrInvalid) {
		t.Fatal("path label accepted")
	}
}
func TestBossGates(t *testing.T) {
	f := c.Flow{Snapshot: c.Snapshot{TaskID: "t", PlanVersion: 1}}
	plan := c.AssignmentPlan{TaskID: "t", Version: 2, Mode: c.Plan, Boss: "pc", Steps: []c.PlanStep{{ID: "s", Node: "pc", Capability: "read", Check: "verified"}}}
	peers := []c.VisiblePeer{{Node: "pc", Online: true, Capabilities: []c.Capability{{Name: "read", Online: true}}}}
	if err := ValidatePlan(plan, f, "pc", peers, time.Now()); err != nil {
		t.Fatal(err)
	}
	plan.Steps[0].Depends = []string{"s"}
	if ValidatePlan(plan, f, "pc", peers, time.Now()) == nil {
		t.Fatal("cycle")
	}
	hops := []Hop{{"a", "1", ""}, {"b", "2", ""}, {"a", "3", ""}, {"b", "4", ""}, {"a", "5", ""}}
	if !SwarmFrozen(hops) {
		t.Fatal("loop")
	}
	hops[3].Evidence = "verified"
	if SwarmFrozen(hops) {
		t.Fatal("useful rework")
	}
}
