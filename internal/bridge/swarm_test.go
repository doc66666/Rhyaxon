package bridge

import (
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"testing"
)

func TestSwarmNoForeignReaderOrSource(t *testing.T) {
	h := &Host{Node: "lab/from", Owner: "lab", ProjectPin: func(string) string { return "paired" }}
	q := SwarmOffer{Task: "root", Step: "1", Kind: "worker"}
	l := &live{Share: Share{ID: "grant", Kind: "swarm", Peer: "lab/origin"}, offers: map[string]swarmAcceptance{"1": {token: "accepted", digest: fingerprint(q)}}}
	req := c.Request{TaskID: q.Task, StepID: q.Step}
	work := TextWork{Swarm: &SwarmTurn{Kind: "worker", Ticket: "accepted"}}
	if !h.validSwarmTurn(l, req, work) {
		t.Fatal("valid ticket refused")
	}
	work.Reads = map[string]EvidenceRead{"a": {Node: "other/peer"}}
	if h.validSwarmTurn(l, req, work) {
		t.Fatal("foreign input")
	}
	work.Reads = nil
	work.Swarm.Peers = []SwarmPeer{{Node: "other/peer"}}
	if h.validSwarmTurn(l, req, work) {
		t.Fatal("foreign candidate")
	}
	work.Swarm.Peers = nil
	work.Swarm.Ticket = "other"
	if h.validSwarmTurn(l, req, work) {
		t.Fatal("forged ticket")
	}
	h.ProjectPin = func(string) string { t.Fatal("attempted foreign delegation"); return "" }
	if _, err := h.delegateEvidence(l, EvidenceDelegation{Reader: ProjectReader{Peer: "other/peer", Pin: "paired"}}); err != c.ErrDenied {
		t.Fatal(err)
	}
}
