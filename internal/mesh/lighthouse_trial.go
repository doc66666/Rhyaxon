package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"os"
	"path/filepath"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// TrialWindow is the shared default for enrollment, test processes and ICE
// diagnostics. Transport deadlines and liveness leases are independent.
const TrialWindow = 24 * time.Hour

// TrialEnrollment is installed out of band by the lighthouse operator.
// TLS proves possession of a listed key. All members are isolated from
// normal reservations, even when the same service handles both.
type TrialEnrollment struct {
	Keys       []ed25519.PublicKey
	Access     []byte
	Until      time.Time
	Controller ed25519.PublicKey `json:",omitempty"`
}

func (t *TrialEnrollment) valid(now time.Time) bool {
	if t == nil || !t.Until.After(now) || t.Until.Sub(now) > TrialWindow || len(t.Keys) < 2 || len(t.Keys) > 4 || len(t.Access) != 32 {
		return false
	}
	found := len(t.Controller) == 0 // Older trial files did not support early revocation.
	for i, k := range t.Keys {
		if bytes.Equal(k, t.Controller) {
			found = true
		}
		if len(k) != ed25519.PublicKeySize {
			return false
		}
		for _, prev := range t.Keys[:i] {
			if bytes.Equal(prev, k) {
				return false
			}
		}
	}
	return found
}

func (t *TrialEnrollment) admits(key ed25519.PublicKey, code []byte, now time.Time) bool {
	if !t.valid(now) || subtle.ConstantTimeCompare(t.Access, code) != 1 {
		return false
	}
	for _, k := range t.Keys {
		if bytes.Equal(k, key) {
			return true
		}
	}
	return false
}

// WriteTrialEnrollment writes only into a newly prepared lab. Its
// lighthouse.json never contains the operator's normal enrollment code.
func WriteTrialEnrollment(dir, source string, keys []ed25519.PublicKey, controller ed25519.PublicKey, until time.Time) error {
	a, err := readLight(source)
	if err != nil {
		return err
	}
	t := TrialEnrollment{Keys: keys, Controller: controller, Until: until, Access: make([]byte, 32)}
	if _, err = rand.Read(t.Access); err != nil {
		return err
	}
	if len(controller) != ed25519.PublicKeySize || !t.valid(time.Now()) {
		return c.ErrInvalid
	}
	a.Access = t.Access
	if err = writeJSONAtomic(filepath.Join(dir, "natlab.json"), t, 0600); err != nil {
		return err
	}
	return writeJSONAtomic(filepath.Join(dir, "lighthouse.json"), a, 0600)
}

// EndTrial only acts on the caller's trial reservation. The operator pins
// the controller key separately from the group enrollment credential.
func (n *Node) EndTrial(parent context.Context) error {
	w := n.publicNet()
	if w == nil || len(w.lights) != 1 {
		return c.ErrOffline
	}
	w.mu.Lock()
	link := w.lights[0].link
	w.mu.Unlock()
	if link == nil {
		return c.ErrOffline
	}
	ctx, cancel := context.WithTimeout(parent, lightHandshake)
	defer cancel()
	st, err := link.OpenStream(ctx)
	if err != nil {
		return err
	}
	defer st.Close()
	deadline, _ := ctx.Deadline()
	_ = st.SetDeadline(deadline)
	if _, err = st.Write([]byte{lightEndTrial}); err != nil {
		return err
	}
	if !readOK(st) {
		return c.ErrDenied
	}
	return nil
}

// Called with h.mu held. Never remove an operator's replacement roster.
func (h *lighthouse) endTrialLocked(from *reservation) ([]*reservation, error) {
	t := from.trial
	if t == nil || h.trial != t || len(t.Controller) != ed25519.PublicKeySize || !bytes.Equal(from.key, t.Controller) {
		return nil, c.ErrDenied
	}
	if h.trialFile != "" {
		data, err := os.ReadFile(h.trialFile)
		var current TrialEnrollment
		if err == nil {
			if decodeStrict(data, &current) != nil || !bytes.Equal(current.Access, t.Access) {
				return nil, c.ErrConflict
			}
			if err = os.Remove(h.trialFile); err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	h.trial = nil
	var closing []*reservation
	for k, r := range h.members {
		if r.trial == t {
			delete(h.members, k)
			closing = append(closing, r)
		}
	}
	return closing, nil
}
