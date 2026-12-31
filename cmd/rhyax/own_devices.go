package main

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Membership is established by the signed own-device pairing, never by a
// label, IP address or a self-reported subnet. Keep one epoch for all uses.
func (s *station) syncOwnDevices() error {
	if !managedOwner(s.host.Owner) {
		return nil
	}
	epochs := s.ownerEpochs()
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	st := &d.state
	if maps.Equal(st.Allow, epochs) && maps.Equal(st.Chat, epochs) && maps.Equal(st.Embedding, epochs) && maps.Equal(st.Routes.Share, epochs) {
		return nil
	}
	return d.update(func(st *deskState) {
		for id, old := range st.Allow {
			if old != epochs[id] {
				delete(st.DeviceNames, id)
				delete(d.hints, id)
				delete(d.methods, id)
				s.closeWindowLocked(id)
				for k, r := range st.Methods.Records {
					delete(r.Grants, id)
					st.Methods.Records[k] = r
				}
				delete(st.Ack, id)
				delete(d.copyAck, id)
				delete(st.Inbox, id)
				delete(d.retry, id)
				for k, r := range st.Remote {
					if r.Coordinator == id || st.Copies[k].via() == id {
						delete(st.Remote, k)
						delete(st.Copies, k)
					}
				}
			}
		}
		st.Allow = maps.Clone(epochs)
		if st.Allow == nil {
			st.Allow = map[string]string{}
		}
		st.Chat = maps.Clone(epochs)
		st.Embedding = maps.Clone(epochs)
		st.Routes.Share = maps.Clone(epochs)
		st.Routes.advance()
	})
}

// Only the authenticated neighbour's own topology label survives a restart.
// A label never restores a route, a profile or a work grant. Batch changes
// across the roster and leave live names usable even if the local save fails.
func (s *station) deviceNames(peers []localPeer) {
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	var changed map[string]string
	for i := range peers {
		p := &peers[i]
		if p.ownerEpoch == "" || p.ownerEpoch != d.state.Allow[p.Node] {
			continue
		}
		saved := d.state.DeviceNames[p.Node]
		if p.DisplayName == "" {
			p.DisplayName = saved
		} else if p.DisplayName != saved && validCardText(p.DisplayName, "", "") {
			if changed == nil {
				changed = map[string]string{}
			}
			changed[p.Node] = p.DisplayName
		}
	}
	if changed != nil {
		_ = d.update(func(st *deskState) {
			if st.DeviceNames == nil {
				st.DeviceNames = map[string]string{}
			}
			maps.Copy(st.DeviceNames, changed)
		})
	}
}

func (s *station) deviceNetwork() localNetwork {
	net := s.link.localPeers()
	s.deviceNames(net.Peers)
	now := time.Now()
	for i := range net.Peers {
		p := &net.Peers[i]
		if p.DisplayName != "" {
			continue
		}
		// Grants are ordered by expiry. An older profile can still be live
		// after a rename, so prefer the newest eligible revision.
		var version uint64
		for _, g := range p.Shares {
			if g.Peer != s.host.Node || g.BoundTask != "" || !g.Expires.After(now) || g.Profile == nil || g.Profile.ProfileVersion < version {
				continue
			}
			if name := strings.TrimSpace(g.Profile.DisplayName); name != "" && validCardText(name, "", "") {
				p.DisplayName, version = name, g.Profile.ProfileVersion
			}
		}
	}
	return net
}

// Startup uses the inventory already scanned on this device. Keep later edits.
func (s *station) defaultCard() error {
	if !managedOwner(s.host.Owner) || s.card.version() > 1 {
		return nil
	}
	r := s.reviewCard()
	name, _ := os.Hostname()
	name = strings.TrimSpace(name)
	if r.Draft.Version != 0 {
		if app, err := os.Executable(); err == nil && r.addBundledTools(name, filepath.Dir(app)) {
			// A failed inventory refresh must not block launch with the old card.
			_ = s.saveCard(r.Draft, r.Scan)
		}
		return nil
	}
	if name != "" && len([]rune(name)) <= 48 && validCardText(name, "", "") {
		r.Draft.Name = name
	}
	return s.saveCard(r.Draft, r.Scan)
}
