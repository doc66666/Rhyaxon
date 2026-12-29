package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"

	"os"
	"path/filepath"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// A notice contains no display names, work content, old private key or new
// network address. A new membership always generates a fresh device key.
// Signatures bind both endpoints, direction, subject and requested action.
type Withdrawal struct {
	From, To  []byte
	Remove    bool
	Signature []byte
}

func (m Withdrawal) slot() []byte {
	return sumEntry(append(append([]byte("rhyaxon/member/v1/"), m.From...), m.To...))
}
func (m Withdrawal) message() []byte {
	b, _ := json.Marshal([]any{"rhyaxon/withdraw/v1", m.From, m.To, m.Remove})
	return b
}
func (m Withdrawal) valid() bool {
	return len(m.From) == ed25519.PublicKeySize && len(m.To) == ed25519.PublicKeySize && !bytes.Equal(m.From, m.To) && ed25519.Verify(m.From, m.message(), m.Signature)
}
func (n *Node) Withdrawal(peer string, remove bool) (Withdrawal, error) {
	p, ok := n.trust.get(peer)
	if !ok || p.Subject != n.identity.Subject || p.Audience != "own-device" {
		return Withdrawal{}, c.ErrDenied
	}
	m := Withdrawal{From: clonePublic(n.identity.PublicKey), To: clonePublic(p.PublicKey), Remove: remove}
	m.Signature = ed25519.Sign(n.identity.PrivateKey, m.message())
	return m, nil
}
func (n *Node) VerifyWithdrawal(peer string, m Withdrawal) bool {
	p, ok := n.trust.get(peer)
	return ok && p.Subject == n.identity.Subject && p.Audience == "own-device" && bytes.Equal(m.From, p.PublicKey) && bytes.Equal(m.To, n.identity.PublicKey) && m.valid()
}

// Use the v1 opaque slot service as a mailbox. Only signatures are uploaded.
// A slot's transport TTL is renewable. No job or membership expires with it.
type delivery struct {
	Access lightAccess
	Notice Withdrawal
	Ack    []byte
}

func (m Withdrawal) ackSlot() []byte {
	return sumEntry(append([]byte("rhyaxon/ack/v1/"), m.Signature...))
}
func (m Withdrawal) key() string { return hex.EncodeToString(m.ackSlot()) }
func (n *Node) StageWithdrawal(dir, file string, m Withdrawal, ack bool) error {
	if !m.valid() {
		return c.ErrInvalid
	}
	a, err := readLight(file)
	if err != nil {
		return err
	}
	d := delivery{Access: a, Notice: m}
	id := m.key()
	if ack {
		if !bytes.Equal(m.To, n.identity.PublicKey) {
			return c.ErrDenied
		}
		d.Ack = ed25519.Sign(n.identity.PrivateKey, m.ackSlot())
		id += ".ack"
	} else if !bytes.Equal(m.From, n.identity.PublicKey) {
		return c.ErrDenied
	}
	return writeJSONAtomic(filepath.Join(dir, id+".json"), d, 0600)
}
func (m Withdrawal) ClearDelivery(dir string) error {
	err := os.Remove(filepath.Join(dir, m.key()+".json"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func (n *Node) ReadWithdrawal(ctx context.Context, file, peer string) (Withdrawal, bool) {
	p, ok := n.trust.get(peer)
	if !ok || p.Subject != n.identity.Subject || p.Audience != "own-device" {
		return Withdrawal{}, false
	}
	m := Withdrawal{From: p.PublicKey, To: n.identity.PublicKey}
	r, err := callEntry(ctx, file, entryRequest{Op: "view", Slot: m.slot()})
	if err != nil || len(r.Body) != ed25519.SignatureSize {
		return Withdrawal{}, false
	}
	m.Signature = r.Body
	if !m.valid() {
		m.Remove = true
	}
	return m, n.VerifyWithdrawal(peer, m)
}

// Sender files are retained until a signed receipt arrives. No access to the
// archived node's private key is needed to flush these after a restart.
func FlushWithdrawal(ctx context.Context, path string) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var d delivery
	if decodeStrict(raw, &d) != nil || !d.Notice.valid() || len(d.Access.PublicKey) != ed25519.PublicKeySize {
		return false, c.ErrInvalid
	}
	m := d.Notice
	rpc := func(q entryRequest) (entryReply, error) {
		r, _, e := entryRPC(ctx, d.Access, sumEntry(d.Access.PublicKey)[:16], q)
		return r, e
	}
	slot, body := m.slot(), m.Signature
	if len(d.Ack) != 0 {
		slot, body = m.ackSlot(), d.Ack
		if !ed25519.Verify(m.To, slot, body) {
			return false, c.ErrInvalid
		}
	} else {
		ack, e := rpc(entryRequest{Op: "view", Slot: m.ackSlot()})
		if e == nil && ed25519.Verify(m.To, m.ackSlot(), ack.Body) {
			_, _ = rpc(entryRequest{Op: "cancel", Slot: m.slot()})
			return true, os.Remove(path)
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
	}
	_, err = rpc(entryRequest{Op: "publish", Slot: slot, Body: body, Until: time.Now().Add(entryTTL)})
	if err != nil {
		return false, err
	}
	if len(d.Ack) != 0 {
		return true, os.Remove(path)
	}
	return false, nil
}
