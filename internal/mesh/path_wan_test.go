package mesh

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

// Opt in on two hosts with the same lighthouse. Pipe only the invitation
// and acceptance between the two processes over a private control channel.
// No public endpoint is hardcoded in either invitation.
func TestDirectRendezvousWAN(t *testing.T) {
	role := os.Getenv("RHYAXON_DIRECT_ROLE")
	if role == "" {
		t.Skip("requires two paired test hosts")
	}
	file := os.Getenv("RHYAXON_DIRECT_LIGHT")
	if file == "" || role != "caller" && role != "responder" {
		t.Fatal("specify caller/responder and an enrollment file")
	}
	n := lightNode(t, "A/"+role, file)
	lightAwait(t, func() bool { return n.WANStatus().Observed })
	in := json.NewDecoder(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	if role == "caller" {
		inv, err := n.CreateInvitation(time.Minute, "owner")
		if err != nil || out.Encode(inv) != nil {
			t.Fatal("create invitation")
		}
		var acc Acceptance
		if in.Decode(&acc) != nil {
			t.Fatal("missing reply")
		}
		if _, err = n.CompleteInvitation(&acc); err != nil {
			t.Fatal(err)
		}
	} else {
		var inv Invitation
		if in.Decode(&inv) != nil {
			t.Fatal("missing invitation")
		}
		acc, err := n.AcceptInvitation(&inv, AcceptOptions{InviterAudience: "owner"})
		if err != nil || out.Encode(acc) != nil {
			t.Fatal("accept invitation")
		}
	}
	p := n.TrustedPeers()[0]
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	if role == "caller" && !n.probe(ctx, p) {
		t.Fatal("initial relay unavailable")
	}
	for !n.HasDirectPath(p.Node) && ctx.Err() == nil {
		time.Sleep(50 * time.Millisecond)
	}
	initial := n.WANStatus()
	confirmed := 0
	if n.HasDirectPath(p.Node) {
		for range 3 {
			if n.probe(ctx, p) && n.HasDirectPath(p.Node) {
				confirmed++
			}
		}
	}
	last := n.WANStatus()
	family, _, _ := last.DirectEvidence(p)
	fmt.Printf("RESULT role=%s relay=%d checksSent=%d checksSeen=%d changedPort=%d reverseVerified=%d direct=%s verified=%d addedRelay=%d\n", role, initial.RelayStreams, last.IPv4CheckSent, last.IPv4CheckSeen, last.PeerReflexive, last.ReflexiveWins, family, confirmed, last.RelayStreams-initial.RelayStreams)
	// Keep the path open while the other end checks the reverse direction.
	time.Sleep(1500 * time.Millisecond)
	if confirmed != 3 || initial.RelayStreams == 0 || last.RelayStreams != initial.RelayStreams || family != "IPv4" {
		t.Fatal("could not independently confirm the direct path")
	}
}
