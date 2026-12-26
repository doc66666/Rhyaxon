package main

import (
	"maps"
	"os"
	"strings"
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
				delete(st.Ack, id)
				delete(st.Inbox, id)
				delete(d.retry, id)
				for k, r := range st.Remote {
					if r.Coordinator == id {
						delete(st.Remote, k)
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

// Startup uses the inventory already scanned on this device. Keep later edits.
func (s *station) defaultCard() error {
	if !managedOwner(s.host.Owner) || s.card.version() != 0 {
		return nil
	}
	r := s.reviewCard()
	name, _ := os.Hostname()
	name = strings.TrimSpace(name)
	if name != "" && len([]rune(name)) <= 48 && validCardText(name, "", "") {
		r.Draft.Name = name
	}
	return s.saveCard(r.Draft, r.Scan)
}
