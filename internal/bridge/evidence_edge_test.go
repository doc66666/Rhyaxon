package bridge

import (
	"bytes"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"testing"
	"time"
)

func TestEvidenceDelegationScopedReader(t *testing.T) {
	parent := &live{Share: Share{ID: "p", Peer: "u/leader", Kind: "plan", Expires: time.Now().Add(time.Minute)}, bound: "task", turns: map[string]*turn{"1": {step: "s", revision: 3, evidence: true, receipt: c.Receipt{Status: c.Committed, Result: &c.Result{Summary: "sample"}}}}}
	key := []byte("test reader")
	pins := map[string]string{"u/leader": "owner"}
	h := &Host{Owner: "u", Node: "u/source", live: map[string]*live{"p": parent}, ProjectPin: func(peer string) string { return pins[peer] }, ProjectEdge: func(issuer, peer, pin string, k []byte) bool {
		return issuer == "u/leader" && peer == "u/consumer" && pin == "trusted" && bytes.Equal(k, key)
	}}
	req := EvidenceDelegation{Reader: ProjectReader{Task: "task", Attempt: "turn", Peer: "u/consumer", Pin: "trusted", Key: bytes.Clone(key)}, Step: "s", Revision: 3, Digest: hash([]byte("sample"))}
	for _, change := range []func(*EvidenceDelegation){
		func(d *EvidenceDelegation) { d.Reader.Key = nil },
		func(d *EvidenceDelegation) { d.Reader.Task = "other" },
		func(d *EvidenceDelegation) { d.Reader.Peer = "v/foreign" },
		func(d *EvidenceDelegation) { d.Revision++ },
		func(d *EvidenceDelegation) { d.Digest = "bad" },
	} {
		wrong := req
		change(&wrong)
		if _, err := h.delegateEvidence(parent, wrong); err == nil {
			t.Fatal("invalid grant accepted")
		}
	}
	pins["u/consumer"] = "conflict"
	if _, err := h.delegateEvidence(parent, req); err == nil {
		t.Fatal("overrode pin")
	}
	delete(pins, "u/consumer")
	token, err := h.delegateEvidence(parent, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Reader.Key[0] = 'X'
	if h.ResolveProjectReader(key, token) != "u/consumer" || h.ResolveProjectReader(key, "wrong") != "" || h.ResolveProjectReader(req.Reader.Key, token) != "" {
		t.Fatal("reader scope")
	}
	delete(pins, "u/leader")
	if h.ResolveProjectReader(key, token) != "" {
		t.Fatal("issuer revocation")
	}
}
