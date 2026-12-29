//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

// Only after a matching search. The common device checks both pinned keys.
// No task text, execution permissions or user credentials travel this path.
func (l *meshLink) introduceOwn(ctx context.Context, via, target string) error {
	owner := l.station.host.Owner
	if l.retired(target) || l.station.leaving.Load() || !managedOwner(owner) || !validManagedNode(target, owner) || target == l.station.host.Node || l.ownerEpochs()[via] == "" || l.Pin(target) != "" {
		return c.ErrDenied
	}
	inv, err := l.CreateInvitation(5*time.Minute, "own-device")
	if err != nil {
		return err
	}
	data, err := json.Marshal(inv)
	if err != nil {
		return err
	}
	var acc mesh.Acceptance
	req := deskRequest{Action: "own.refer", Worker: target, Data: data}
	if err = l.control(ctx, via, "directory.desk", req, &acc); err != nil {
		return err
	}
	if acc.InvitationID != inv.ID || acc.Accepter.Node != target || acc.Accepter.Subject != owner || l.ownerEpochs()[via] == "" {
		return c.ErrDenied
	}
	_, err = l.CompletePair(&acc, func(aud, node, subject string) bool {
		return !l.retired(node) && aud == "own-device" && node == target && subject == owner
	})
	if err != nil {
		return err
	}
	return l.station.syncOwnDevices()
}

func (l *meshLink) serveIntroduction(ctx context.Context, actor string, q deskRequest) (any, error) {
	owner := l.station.host.Owner
	var inv mesh.Invitation
	if l.retired(q.Worker) || !managedOwner(owner) || l.ownerEpochs()[actor] == "" || json.Unmarshal(q.Data, &inv) != nil || inv.JoinerAudience != "own-device" || inv.Inviter.Subject != owner || !validManagedNode(inv.Inviter.Node, owner) || inv.Inviter.Node == l.station.host.Node {
		return nil, c.ErrDenied
	}
	if q.Action == "own.accept" {
		if inv.Inviter.Node != q.Worker || actor == q.Worker {
			return nil, c.ErrDenied
		}
		acc, err := l.Pair("accept", q.Data)
		if err != nil {
			return nil, err
		}
		return acc, l.station.syncOwnDevices()
	}
	if q.Action != "own.refer" || inv.Inviter.Node != actor || actor == q.Worker || l.ownerEpochs()[q.Worker] == "" {
		return nil, c.ErrDenied
	}
	src, dst := l.projectRoute(actor), l.projectRoute(q.Worker)
	if len(src.Key) == 0 || len(dst.Key) == 0 || !bytes.Equal(src.Key, inv.Inviter.PublicKey) {
		return nil, c.ErrDenied
	}
	var acc mesh.Acceptance
	req := deskRequest{Action: "own.accept", Worker: actor, Data: q.Data}
	if err := l.control(ctx, q.Worker, "directory.desk", req, &acc); err != nil {
		return nil, err
	}
	if acc.InvitationID != inv.ID || acc.Accepter.Node != q.Worker || acc.Accepter.Subject != owner || !bytes.Equal(dst.Key, acc.Accepter.PublicKey) || !bytes.Equal(dst.Key, l.projectRoute(q.Worker).Key) {
		return nil, c.ErrDenied
	}
	return acc, nil
}

// Resolve a single named two-hop hint. Only the authenticated common neighbour
// may introduce us. The topology is never used as a grant or a dial address.
func (l *meshLink) resolvePlanPeer(ctx context.Context, net localNetwork, key string) (string, error) {
	if !validMapKey(key) {
		return "", c.ErrInvalid
	}
	epochs := l.ownerEpochs()
	for _, via := range net.Peers {
		if epochs[via.Node] == "" || !via.Online {
			continue
		}
		linked := false
		for _, row := range net.Topology {
			if row.ID != mapKey(via.Node) || row.Hops != 1 {
				continue
			}
			for _, edge := range row.Links {
				if edge.To == key {
					linked = true
					break
				}
			}
		}
		if !linked {
			continue
		}
		var target string
		probe, cancel := context.WithTimeout(ctx, l.controlBudget(via.Node, "directory.resolve", 2500*time.Millisecond))
		err := l.control(probe, via.Node, "directory.resolve", key, &target)
		cancel()
		if err != nil || mapKey(target) != key || l.ownerEpochs()[via.Node] != epochs[via.Node] {
			continue
		}
		if l.Pin(target) == "" {
			if err = l.introduceOwn(ctx, via.Node, target); err != nil {
				continue
			}
		}
		if l.ownerEpochs()[target] != "" {
			return target, nil
		}
	}
	return "", c.ErrNotFound
}
