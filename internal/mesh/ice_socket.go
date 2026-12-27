package mesh

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/pion/stun/v4"
	"github.com/quic-go/quic-go"
)

// The QUIC transport is the sole reader of its UDP socket. A short-lived
// Pion agent sees only STUN packets during its own verification window.
// Closing an agent must not close QUIC, the relay or another peer's agent.
type stunPacket struct {
	from netip.AddrPort
	data []byte
}
type iceWire struct {
	w                  *publicNet
	t                  *quic.Transport
	local              netip.AddrPort
	input              chan stunPacket
	done               chan struct{}
	once               sync.Once
	remote             map[netip.Addr]bool // under w.mu; never populated from inbound packets
	username, password string
	learned            map[netip.AddrPort]bool
}

// A NAT pool may use a different public IP for each destination. The
// authenticated ICE check is then our first contact with that exact tuple.
// Give only this round's Pion agent a chance to validate it. Neither QUIC
// nor the trust store inherits this permission. Called under w.mu.
func (c *iceWire) admits(b []byte, src netip.AddrPort) bool {
	if c.remote[src.Addr()] || c.learned[src] {
		return true
	}
	if c.username == "" || c.password == "" || len(c.learned) >= 4 || len(b) > 1500 || src.Port() < 1024 ||
		!publicICE4(src.Addr()) || !c.local.Addr().Is4() || c.local.Addr().IsLoopback() {
		return false
	}
	var msg stun.Message
	if stun.Decode(b, &msg) != nil || msg.Type != stun.BindingRequest {
		return false
	}
	user, err := msg.Get(stun.AttrUsername)
	if err != nil || string(user) != c.username || stun.MessageIntegrity([]byte(c.password)).Check(&msg) != nil {
		return false
	}
	if c.learned == nil {
		c.learned = make(map[netip.AddrPort]bool)
	}
	c.learned[src] = true
	return true
}

func (w *publicNet) receiveSTUN(t *quic.Transport, b []byte, src netip.AddrPort) {
	if !stun.IsMessage(b) || len(b) < 20 || src.Port() < 1024 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var tx [12]byte
	copy(tx[:], b[8:20])
	if wait, ok := w.ice.pending[tx]; ok {
		if t == wait.t && src == wait.src {
			select {
			case wait.ch <- stunPacket{src, append([]byte(nil), b...)}:
			default:
			}
		}
		return
	}
	for wire := range w.ice.wires {
		if t == wire.t && wire.admits(b, src) {
			select {
			case wire.input <- stunPacket{src, append([]byte(nil), b...)}:
			default:
			}
		}
	}
}

func (w *publicNet) addWire(local netip.AddrPort, v6 *ipv6PathService) *iceWire {
	t := w.transport
	if local.Addr().Is6() {
		t = v6.transport
	}
	c := &iceWire{w: w, t: t, local: local, input: make(chan stunPacket, 32), done: make(chan struct{})}
	w.mu.Lock()
	if w.ice.wires == nil {
		w.ice.wires = map[*iceWire]bool{}
	}
	w.ice.wires[c] = true
	w.mu.Unlock()
	return c
}
func (c *iceWire) Close() error {
	c.once.Do(func() {
		c.w.mu.Lock()
		delete(c.w.ice.wires, c)
		close(c.done)
		c.w.mu.Unlock()
	})
	return nil
}
func (c *iceWire) LocalAddr() net.Addr { return net.UDPAddrFromAddrPort(c.local) }
func (c *iceWire) ReadFrom(buf []byte) (int, net.Addr, error) {
	select {
	case <-c.done:
		return 0, nil, net.ErrClosed
	case <-c.w.ctx.Done():
		return 0, nil, net.ErrClosed
	case p := <-c.input:
		return copy(buf, p.data), net.UDPAddrFromAddrPort(p.from), nil
	}
}
func (c *iceWire) WriteTo(buf []byte, addr net.Addr) (int, error) {
	dst, ok := addr.(*net.UDPAddr)
	if !ok || !stun.IsMessage(buf) || dst.Port < 1024 {
		return 0, net.ErrWriteToConnected
	}
	c.w.mu.Lock()
	ap := dst.AddrPort()
	ip := ap.Addr().Unmap()
	allow := c.w.ice.wires[c] && (c.remote[ip] || c.learned[netip.AddrPortFrom(ip, ap.Port())])
	c.w.mu.Unlock()
	if !allow {
		return 0, net.ErrClosed
	}
	return c.t.WriteTo(buf, dst)
}

// Pion uses Close to interrupt ReadFrom. The backing socket's deadlines
// belong exclusively to quic-go.
func (c *iceWire) SetDeadline(time.Time) error      { return nil }
func (c *iceWire) SetReadDeadline(time.Time) error  { return nil }
func (c *iceWire) SetWriteDeadline(time.Time) error { return nil }

type sharedICEMux []*iceWire

func (m sharedICEMux) GetListenAddresses() (out []net.Addr) {
	for _, c := range m {
		out = append(out, c.LocalAddr())
	}
	return
}
func (m sharedICEMux) GetConn(_ string, addr net.Addr) (net.PacketConn, error) {
	for _, c := range m {
		if c.LocalAddr().String() == addr.String() {
			return c, nil
		}
	}
	return nil, net.ErrClosed
}
func (m sharedICEMux) RemoveConnByUfrag(string) {}
func (m sharedICEMux) Close() error {
	for _, c := range m {
		c.Close()
	}
	return nil
}

type stunWait struct {
	t   *quic.Transport
	src netip.AddrPort
	ch  chan stunPacket
}

// A Binding response is accepted only from the expected transport address
// and for the outstanding transaction. No second ReadFrom on the QUIC socket.
func (w *publicNet) binding(ctx context.Context, dst netip.AddrPort, v6 *ipv6PathService) *stun.Message {
	req := stun.MustBuild(stun.TransactionID, stun.BindingRequest)

	t := w.transport
	if dst.Addr().Is6() {
		if v6 == nil {
			return nil
		}
		t = v6.transport
	}
	wait := stunWait{t, dst, make(chan stunPacket, 1)}
	w.mu.Lock()
	if w.ice.pending == nil {
		w.ice.pending = make(map[[12]byte]stunWait)
	}
	w.ice.pending[req.TransactionID] = wait
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(w.ice.pending, req.TransactionID); w.mu.Unlock() }()
	for _, pause := range []time.Duration{300 * time.Millisecond, 600 * time.Millisecond, 900 * time.Millisecond} {
		if ctx.Err() != nil {
			return nil
		}
		if _, err := t.WriteTo(req.Raw, net.UDPAddrFromAddrPort(dst)); err != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case p := <-wait.ch:
			var msg stun.Message
			if stun.Decode(p.data, &msg) == nil && msg.Type == stun.BindingSuccess && msg.TransactionID == req.TransactionID {
				return &msg
			}
		case <-time.After(pause):
		}
	}
	return nil
}
