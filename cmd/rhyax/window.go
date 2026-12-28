package main

import (
	"context"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"time"
)

// Requests are volatile and bound to both the authenticated requester and
// pairing epoch. A remote RPC can never choose a surface or create a grant.
type windowRequest struct {
	id, epoch, grant string
	until            time.Time
}

func (s *station) closeWindowLocked(peer string) {
	if r, ok := s.desk.windows[peer]; ok {
		delete(s.desk.windows, peer)
		if r.grant != "" {
			s.host.Revoke(r.grant)
		}
	}
}
func (s *station) windowAction(actor string, q deskRequest) (any, error) {
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	if actor == "" || actor == s.host.Node || !s.grantedLocked(actor) || q.ID == "" || len(q.ID) > 80 {
		return nil, c.ErrDenied
	}
	r, ok := d.windows[actor]
	if ok && (r.epoch != d.state.Allow[actor] || time.Now().After(r.until)) {
		s.closeWindowLocked(actor)
		ok = false
	}
	if q.Action == "window" {
		if ok && r.id == q.ID {
			return true, nil
		}
		s.closeWindowLocked(actor)
		if d.windows == nil {
			d.windows = map[string]windowRequest{}
		}
		d.windows[actor] = windowRequest{id: q.ID, epoch: d.state.Allow[actor], until: time.Now().Add(24 * time.Hour)}
		return true, nil
	}
	if !ok || r.id != q.ID {
		return "closed", nil
	}
	if q.Action == "windowStop" {
		s.closeWindowLocked(actor)
		return "closed", nil
	}
	if r.grant != "" {
		return "active", nil
	}
	return "waiting", nil
}

// Called only by the source's local client after selecting a window.
func (s *station) acceptWindow(ctx context.Context, peer, id string, allow bool) (any, error) {
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.windows[peer]
	if !ok || !s.grantedLocked(peer) || r.id != id || r.epoch != d.state.Allow[peer] || time.Now().After(r.until) {
		return nil, c.ErrDenied
	}
	if !allow {
		s.closeWindowLocked(peer)
		return true, nil
	}
	if r.grant != "" {
		return nil, c.ErrConflict
	}
	grant, err := s.host.Share(ctx, peer, "screen", "", false, nil)
	if err != nil {
		return nil, err
	}
	r.grant = grant.ID
	d.windows[peer] = r
	return grant, nil
}
