//go:build android && mesh

package main

import (
	"slices"
	"strings"
	"time"
)

// Map keys identify reports, never dispatch targets. Preserve mobileRef for
// paired device actions and use the same anonymous map key on both edge ends.
func handsetMap(s *station) (any, error) {
	net := s.deviceNetwork()
	link := s.link.(*meshLink)
	link.projectMap(&net)
	local := s.host.Node
	peers := make([]map[string]any, 0, len(net.Peers))
	for _, p := range net.Peers {
		id := mobileRef(p.Node)
		card := map[string]any{"node": id, "displayName": p.DisplayName}
		for _, g := range p.Shares {
			if g.Profile != nil && g.Expires.After(time.Now()) && g.Peer == local && g.BoundTask == "" {
				card = mobileProfile(*g.Profile)
				break
			}
		}
		epoch, _ := s.chatPeer(p.Node, true)
		peers = append(peers, map[string]any{"node": id, "mapId": p.MapID, "displayName": p.DisplayName,
			"subject": "子网 " + mobileRef(p.Subject)[:5], "own": p.Subject == s.host.Owner && p.MapID != "",
			"online": p.Online, "connected": p.Connected, "route": p.Route, "directFamily": p.DirectFamily,
			"sample": p.Sample, "profile": card, "direct": epoch != "", "lastHelper": p.LastHelper, "viaAt": p.ViaAt,
			"legacy": p.Legacy, "tier": p.Tier, "observedAt": p.ObservedAt})
	}
	slices.SortFunc(peers, func(a, b map[string]any) int { return strings.Compare(a["node"].(string), b["node"].(string)) })
	out := map[string]any{"local": mobileRef(local), "mapId": mapKey(local), "leader": mobileRef(s.deskIndex().Choice.Node),
		"profile": mobileProfile(s.localResources()), "peers": peers, "topology": net.Topology, "observedAt": time.Now().UnixMilli()}
	if w := link.WANStatus(); w != nil {
		out["wan"] = map[string]any{"registered": w.Reserved, "observed": w.Observed, "relayStreams": w.RelayStreams, "peerActive": w.PeerActive, "peerBytes": w.PeerBytes, "peerCircuits": w.PeerCircuits, "sent": w.Sent, "received": w.Received}
	}
	return out, nil
}
