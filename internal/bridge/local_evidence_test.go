package bridge

import (
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"testing"
)

func TestLocalEvidenceIsBoundToReceipt(t *testing.T) {
	user := c.Principal{Subject: "team", Node: "team/desk", TaskID: "final", Audience: "owner"}
	grant := &live{Share: Share{LocalReceipts: true}, bound: user.TaskID, turns: map[string]*turn{
		"work": {author: user, step: "subtotal", evidence: true, revision: 1, receipt: c.Receipt{Status: c.Committed, Result: &c.Result{Summary: "approved"}}},
	}}
	ref := LocalEvidence{Revision: 1, Digest: hash([]byte("approved"))}
	for _, tc := range []struct {
		name   string
		change func(*c.Principal, *TextWork)
	}{
		{"wrong task", func(p *c.Principal, _ *TextWork) { p.TaskID = "other" }},
		{"other host", func(p *c.Principal, _ *TextWork) { p.Node = "team/pad" }},
		{"different edition", func(_ *c.Principal, w *TextWork) {
			w.Local["subtotal"] = LocalEvidence{Revision: 2, Digest: ref.Digest}
		}},
		{"changed body", func(_ *c.Principal, w *TextWork) {
			w.Local["subtotal"] = LocalEvidence{Revision: 1, Digest: hash([]byte("wrong"))}
		}},
		{"mixed sources", func(_ *c.Principal, w *TextWork) { w.Inputs = map[string]string{"subtotal": "approved"} }},
		{"remote duplicate", func(_ *c.Principal, w *TextWork) { w.Reads = map[string]EvidenceRead{"subtotal": {}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, w := user, TextWork{Revision: 2, Local: map[string]LocalEvidence{"subtotal": ref}}
			tc.change(&p, &w)
			if grant.resolveLocal(p, "fee", &w) {
				t.Fatal("invalid reference accepted")
			}
		})
	}
	w := TextWork{Revision: 2, Local: map[string]LocalEvidence{"subtotal": ref}}
	if !grant.resolveLocal(user, "fee", &w) || w.Inputs["subtotal"] != "approved" || w.Local != nil {
		t.Fatal("did not resolve local receipt")
	}
}
