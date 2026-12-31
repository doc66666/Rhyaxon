package main

import (
	"context"
	"encoding/json"
	"runtime"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// OS comes from the peer's authenticated execution profile, never its name.
// A disconnected or chat-only device is still a valid recipient of messages.
func mobilePlatform(platform string) bool { return (c.Resources{OS: platform}).CommunicationOnly() }
func (s *station) communicationOnly() bool {
	return mobilePlatform(runtime.GOOS)
}
func (s *station) offersExecution(p localPeer, kind string) bool {
	if !(p.Connected || p.Online) || p.Subject != s.host.Owner {
		return false
	}
	for _, g := range p.Shares {
		if g.Kind == kind && !g.Project && g.Peer == s.host.Node && g.Profile != nil && !mobilePlatform(g.Profile.OS) && g.BoundTask == "" && g.Expires.After(time.Now()) && (g.Profile.Slots > 0 || g.Profile.Queueable) {
			return true
		}
	}
	return false
}
func (s *station) eligibleLeader(id string) bool {
	if id == s.host.Node {
		return !s.communicationOnly()
	}
	if s.link != nil {
		for _, p := range s.link.localPeers().Peers {
			if p.Node == id {
				for _, g := range p.Shares {
					if g.Profile != nil && g.Profile.CommunicationOnly() {
						return false
					}
				}
				if s.offersExecution(p, "plan") {
					return true
				}
				// A coordinator can plan without publishing a worker offer. Probe only
				// the selected and already paired device when directory data is cold.
				ctx, cancel := context.WithTimeout(context.Background(), s.directoryWait(id))
				defer cancel()
				raw, err := s.callDesk(ctx, id, deskRequest{Action: "plan.available"})
				buf, ok := raw.(json.RawMessage)
				var ready bool
				return err == nil && ok && json.Unmarshal(buf, &ready) == nil && ready
			}
		}
	}
	return false
}
