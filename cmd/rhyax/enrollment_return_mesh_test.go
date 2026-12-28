//go:build mesh

package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/mesh"
)

func TestInvitationPreservesDraft(t *testing.T) {
	owner := freshID("u-") + "/"
	a := enrolledStation(t, owner+freshID("d-"), offline{})
	b := enrolledStation(t, owner+freshID("d-"), offline{})
	draft, before := a.reviewCard(), b.reviewCard().Scan
	draft.Draft.Role = "developer"
	pairForProfile(t, a, b)
	if b.reviewCard().Scan == before {
		t.Fatal("joining device did not refresh its inventory")
	}
	if a.reviewCard().Scan != draft.Scan {
		t.Fatal("inviter lost ongoing review")
	}
	mustPlan(t, a.saveCard(draft.Draft, draft.Scan))
}

func TestOwnInvitationReturn(t *testing.T) {
	owner := freshID("u-") + "/"
	a := enrolledStation(t, owner+freshID("d-"), offline{})
	b := enrolledStation(t, owner+freshID("d-"), offline{})
	al, bl := a.link.(*meshLink), b.link.(*meshLink)
	for _, cancel := range []bool{true, false} {
		v, err := a.action(t.Context(), request{Op: "inviteOwn"})
		mustPlan(t, err)
		inv := v.(*mesh.Invitation)
		if inv.ExpiresAt.Sub(inv.IssuedAt) != 24*time.Hour || !al.OwnInvitationPending(inv.ID) {
			t.Fatal("lifetime")
		}
		raw, _ := json.Marshal(inv)
		acc, err := b.action(t.Context(), request{Op: "accept", Payload: raw})
		mustPlan(t, err)
		if cancel && !al.CancelOwnInvitation(inv.ID) {
			t.Fatal("cancel")
		}
		if bl.returnEnrollment(t.Context(), raw, acc) == cancel || al.OwnInvitationPending(inv.ID) == cancel {
			t.Fatal("receipt", cancel)
		}
		if cancel != (al.coopPin(b.host.Node) == "") {
			t.Fatal("membership", cancel)
		}
		if bl.returnEnrollment(t.Context(), raw, acc) == cancel {
			t.Fatal("retry must acknowledge only active invitations")
		}
	}
	for _, kind := range []string{"member", "own-device"} {
		inv, err := al.CreateInvitation(5*time.Minute, kind)
		mustPlan(t, err)
		if al.OwnInvitationPending(inv.ID) {
			t.Fatal("unexpected automatic receipt")
		}
	}
}

func TestLegacyTopologyUpgrade(t *testing.T) {
	owner := freshID("u-") + "/"
	a := enrolledStation(t, owner+freshID("d-"), offline{})
	b := enrolledStation(t, owner+freshID("d-"), offline{})
	pairForProfile(t, a, b)
	al, bl := a.link.(*meshLink), b.link.(*meshLink)
	id := b.host.Node
	old := time.Now().Add(time.Minute)
	al.view.oldVersion = map[string]time.Time{id: old}
	al.view.legacy = map[string]time.Time{id: old}
	v := al.localPeers()
	al.projectMap(&v)
	if len(v.Peers) != 1 || !v.Peers[0].Legacy {
		t.Fatal("legacy")
	}
	bv := bl.localPeers()
	row := bl.localRow(&bv, bl.ownerEpochs(), true)
	msg := bl.outbound(a.host.Node, bl.coopPin(a.host.Node), row)
	mustPlan(t, al.acceptDelta(id, al.coopPin(id), msg))
	v = al.localPeers()
	al.projectMap(&v)
	if v.Peers[0].Legacy {
		t.Fatal("upgrade ignored")
	}
}

func TestOfflineRosterLabels(t *testing.T) {
	owner := freshID("u-") + "/"
	a := enrolledStation(t, owner+freshID("d-"), offline{})
	l := a.link.(*meshLink)
	net := localNetwork{}
	epochs := map[string]string{}
	now := time.Now()
	l.view.names = map[string]mapIdentity{}
	for range mapOrigins + 16 {
		id := owner + freshID("d-")
		peer := localPeer{}
		peer.Node, peer.Route = id, "offline"
		net.Peers = append(net.Peers, peer)
		epochs[id] = id
		l.view.names[id] = mapIdentity{id, "workstation", now}
	}
	rows := l.mapRows(&net, epochs, "", now, true)
	if len(rows) != 1+len(net.Peers) {
		t.Fatal("offline roster truncated at legacy boundary", len(rows))
	}
	for _, row := range rows[1:] {
		if row.Name != "workstation" || len(row.Links) != 0 {
			t.Fatal("expected only an offline label", row)
		}
	}
}
