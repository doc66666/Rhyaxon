package bridge

import (
	"context"
	"encoding/json"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"strings"
	"testing"
	"time"
)

func TestStoredReplyReconnect(t *testing.T) {
	root := t.TempDir()
	epoch := "paired"
	open := func(pin string) *Host {
		h := &Host{Node: "lab/B", Owner: "lab", OwnEpoch: func(p c.Principal) string { return epoch }}
		if err := h.OpenReceipts(root, pin); err != nil {
			t.Fatal(err)
		}
		return h
	}
	b := open("B")
	p := c.Principal{Subject: "lab", Node: "lab/A", Audience: "own-device", TaskID: "S"}
	r := c.Request{From: p.Node, To: b.Node, TaskID: p.TaskID, StepID: "s", AttemptID: "a", OperationID: PlanPrefix + "op", GrantRef: "grant"}
	text := strings.Repeat("异网", 20010)
	info := WorkResult{Revision: 7, Retained: true}
	raw, _ := json.Marshal(info)
	turn := &turn{author: p, step: r.StepID, operationAttempt: r.AttemptID, receipt: c.Receipt{Operation: r.Operation(), TaskID: r.TaskID, Status: c.Committed, Result: &c.Result{Data: raw, Summary: text}}}
	if !b.retain(turn, r.GrantRef, epoch) {
		t.Fatal("store")
	}
	query := func(h *Host, p c.Principal, ok bool) {
		t.Helper()
		out, err := h.lookupTurn(context.Background(), p, r.Operation())
		if ok != (err == nil) {
			t.Fatalf("unexpected receipt %v", err)
		}
		if ok {
			var got WorkResult
			if json.Unmarshal(out.Result.Data, &got) != nil || got.Digest != hash([]byte(text)) || got.Bytes != len(text) || out.Result.Summary != "" {
				t.Fatal("bad header")
			}
		}
	}
	b = open("B")
	query(open("new-device"), p, false)
	epoch = "different"
	query(b, p, false)
	epoch = "paired"
	bad := p
	bad.Node = "lab/C"
	query(b, bad, false)
	query(b, p, true)
	req := r
	req.OperationID = PlanPrefix + "ctrl"
	req.Capability = ResultCapability
	req.Arguments, _ = json.Marshal(TurnRef{Operation: r.OperationID})
	for _, field := range []string{"attempt", "grant", "step"} {
		bad := req
		switch field {
		case "attempt":
			bad.AttemptID = "x"
		case "grant":
			bad.GrantRef = "x"
		case "step":
			bad.StepID = "x"
		}
		if _, err := b.controlTurn(p, bad); err == nil {
			t.Fatal(field)
		}
	}
	var data []byte
	for len(data) < len(text) {
		req.Arguments, _ = json.Marshal(TurnRef{Operation: r.OperationID, Offset: len(data)})
		part, err := b.controlTurn(p, req)
		if err != nil {
			t.Fatal(err)
		}
		var chunk []byte
		if json.Unmarshal(part.Result.Data, &chunk) != nil || len(chunk) == 0 {
			t.Fatal("invalid chunk")
		}
		data = append(data, chunk...)
	}
	if string(data) != text {
		t.Fatal("contents differ")
	}
	req.Capability = CollectedCapability
	if _, err := b.controlTurn(p, req); err != nil {
		t.Fatal(err)
	}
	query(open("B"), p, false)
}
func TestAdmissionIsNotExecutionLifetime(t *testing.T) {
	for _, durable := range []bool{true, false} {
		h := &Host{Node: "lab/self", Owner: "lab"}
		h.Profile = func() c.Resources {
			return c.Resources{Node: h.Node, Subject: h.Owner, Fingerprint: "x", Online: true, Slots: 1}
		}
		started := make(chan context.Context, 1)
		h.OpenText = func() TextWorker {
			return TextWorker{Close: func() {}, Start: func(ctx context.Context, _ string, _ TextWork, _ func(string, *Share, error)) error {
				started <- ctx
				return nil
			}}
		}
		g, e := h.LocalPlan(t.Context(), "job")
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := json.Marshal(TextWork{Durable: durable, Instruction: "run", Revision: 1})
		r := c.Request{OperationID: PlanPrefix + "test", From: h.Node, To: h.Node, StepID: "s", TaskID: "job", Capability: PlanCapability, PlanVersion: 1, CapabilityVersion: 1, AttemptID: "a", GrantRef: g.ID, Arguments: raw, ExpiresAt: time.Now().Add(150 * time.Millisecond)}
		if _, err := h.RunLocal(t.Context(), h.OwnerFor(r.TaskID), r); err != nil {
			t.Fatal(err)
		}
		run := <-started
		time.Sleep(time.Until(r.ExpiresAt) + 100*time.Millisecond)
		if (run.Err() == nil) != durable {
			t.Fatal(durable, run.Err())
		}
		h.CloseLocalPlan(r.TaskID)
		if run.Err() == nil {
			t.Fatal("revocation did not stop the worker")
		}
	}
}

func TestInterruptedAdmissionScope(t *testing.T) {
	dir := t.TempDir()
	epoch := "pair"
	open := func() *Host {
		h := &Host{Node: "lab/B", Owner: "lab", OwnEpoch: func(c.Principal) string { return epoch }}
		if err := h.OpenReceipts(dir, "B"); err != nil {
			t.Fatal(err)
		}
		return h
	}
	p := c.Principal{Subject: "lab", Node: "lab/A", Audience: "own-device", TaskID: "S"}
	op := c.Operation{To: "lab/B", OperationID: PlanPrefix + "before"}
	h := open()
	barrier, err := h.recordAdmission(p, epoch, op.OperationID, 3)
	if err != nil || barrier == nil {
		t.Fatal(err)
	}
	if _, ok := h.interrupted(p, epoch, op); ok {
		t.Fatal("live turn retried")
	}
	other := open()
	if _, ok := other.interrupted(p, "other", op); ok {
		t.Fatal("changed pairing")
	}
	stranger := p
	stranger.TaskID = "other"
	if _, ok := other.interrupted(stranger, epoch, op); ok {
		t.Fatal("wrong task")
	}
	r, err := other.lookupTurn(context.Background(), p, op)
	var info WorkResult
	if err != nil || r.Status != c.Cancelled || r.Code != InterruptedBeforeTools || r.Result == nil || json.Unmarshal(r.Result.Data, &info) != nil || info.Revision != 3 {
		t.Fatalf("restart %v %v", err, r)
	}
	if _, err := other.recordAdmission(p, epoch, op.OperationID, 3); err == nil {
		t.Fatal("overwrote old admission")
	}
	for range 2 {
		if err = barrier(); err != nil {
			t.Fatal(err)
		}
	}
	if rec, ok := other.interrupted(p, epoch, op); !ok || rec.Status != c.Uncertain || rec.Code != InterruptedDuringTools {
		t.Fatal("uncertain side effect replayed")
	}
	if _, err := other.recordAdmission(p, epoch, op.OperationID, 3); err == nil {
		t.Fatal("rearmed executed operation")
	}
}

func TestLocalInterruptedAdmission(t *testing.T) {
	dir := t.TempDir()
	open := func() *Host {
		h := &Host{Node: "lab/desk", Owner: "lab"}
		if err := h.OpenReceipts(dir, "fingerprint"); err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := open()
	p := h.OwnerFor("S-work")
	op := c.Operation{To: h.Node, OperationID: PlanPrefix + "local"}
	barrier, err := h.recordAdmission(p, h.receiptEpoch(p), op.OperationID, 8)
	if err != nil || barrier == nil {
		t.Fatal(err)
	}
	next := open()
	rec, err := next.lookupTurn(t.Context(), p, op)
	if err != nil || rec.Code != InterruptedBeforeTools || rec.Status != c.Cancelled {
		t.Fatal(err, rec)
	}
	if err = barrier(); err != nil {
		t.Fatal(err)
	}
	rec, err = next.lookupTurn(t.Context(), p, op)
	if err != nil || rec.Code != InterruptedDuringTools || rec.Status != c.Uncertain {
		t.Fatal("a possible side effect became retryable", rec, err)
	}
	if _, err = next.lookupTurn(t.Context(), h.OwnerFor("S-other"), op); err == nil {
		t.Fatal("crossed task boundary")
	}
}
