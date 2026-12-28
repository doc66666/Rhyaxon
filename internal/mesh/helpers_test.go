package mesh

import (
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func newTestNode(t *testing.T, dir, node, subject string, exec c.Executor, tune func(*Config)) *Node {
	t.Helper()
	cfg := Config{
		Dir:           dir,
		Node:          node,
		Subject:       subject,
		OwnerAudience: "owner",
		ListenAddr:    "127.0.0.1:0",
		Executor:      exec,
		Attempts:      2,
		RetryDelay:    time.Millisecond,
		RPCTimeout:    2 * time.Second,
		ProbeTimeout:  500 * time.Millisecond,
	}
	if tune != nil {
		tune(&cfg)
	}
	n, err := NewNode(cfg)
	if err != nil {
		t.Fatalf("NewNode(%s): %v", node, err)
	}
	if err := n.Start(); err != nil {
		t.Fatalf("Start(%s): %v", node, err)
	}
	t.Cleanup(func() { _ = n.Close() })
	return n
}

func pairTestNodes(t *testing.T, inviter, joiner *Node) {
	t.Helper()
	inv, err := inviter.CreateInvitation(5*time.Minute, "owner")
	if err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}
	acc, err := joiner.AcceptInvitation(inv, AcceptOptions{InviterAudience: "owner"})
	if err != nil {
		t.Fatalf("AcceptInvitation: %v", err)
	}
	if _, err := inviter.CompleteInvitation(acc); err != nil {
		t.Fatalf("CompleteInvitation: %v", err)
	}
}

func peersRequest(p c.Principal, expires time.Time) c.Request {
	return c.Request{
		ProtocolVersion:   uint32(c.Version),
		MessageID:         "m-peers",
		TaskID:            p.TaskID,
		StepID:            "peek",
		PlanVersion:       1,
		AttemptID:         "a1",
		OperationID:       "op-peers",
		From:              p.Node,
		To:                p.Node,
		Provider:          "mesh",
		Capability:        CapabilityPeers,
		CapabilityVersion: peersVersion,
		Arguments:         []byte(`{}`),
		ExpiresAt:         expires,
	}
}
