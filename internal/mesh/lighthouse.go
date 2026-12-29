package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	yamux "github.com/libp2p/go-yamux/v5"
	"github.com/quic-go/quic-go"
)

// A reservation belongs to a live authenticated connection. Only explicitly
// published contact cards are discoverable while the reservation lives.
const (
	lightProto          = "rhyaxon-lighthouse/v1"
	lightRelay     byte = 1
	lightMeet      byte = 2
	lightRenew     byte = 3
	lightOK        byte = 4
	lightSync      byte = 5
	lightProject   byte = 6 // read-only circuit, never a rendezvous
	lightDenied    byte = 7
	lightEndTrial  byte = 8
	lightSelf      byte = 9
	lightPair      byte = 10
	lightDirectory byte = 11
	lightLease          = 45 * time.Second
	lightHandshake      = 5 * time.Second
	lightLimit          = 32
)

type lightAccess struct {
	Address   string `json:"address"`
	PublicKey []byte `json:"publicKey"`
	Access    []byte `json:"access"`
}

// InitLighthouse never overwrites a previously distributed enrollment file.
func InitLighthouse(dir, advertise string) error {
	if _, err := parseQUICAddress(advertise); err != nil {
		return err
	}
	id, err := loadOrCreateIdentity(dir, "lighthouse", "service")
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "lighthouse.json")
	if _, err = os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("refusing to overwrite lighthouse credentials")
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		return err
	}
	return writeJSONAtomic(file, lightAccess{advertise, id.PublicKey, secret}, 0600)
}

func readLight(file string) (lightAccess, error) {
	var a lightAccess
	data, err := os.ReadFile(file)
	if err != nil {
		return a, err
	}
	if decodeStrict(data, &a) != nil || len(a.PublicKey) != ed25519.PublicKeySize || len(a.Access) != 32 {
		return a, fmt.Errorf("%w: lighthouse credentials", c.ErrInvalid)
	}
	var parsed netip.AddrPort
	parsed, err = parseQUICAddress(a.Address)
	if err == nil {
		a.Address = parsed.String()
	}
	return a, err
}

func lightMux() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	cfg.MaxIncomingStreams = lightLimit
	cfg.AcceptBacklog = lightLimit
	cfg.MaxStreamWindowSize = 1 << 20
	cfg.KeepAliveInterval = 10 * time.Second
	return cfg
}
func readOK(s io.Reader) bool {
	var b [1]byte
	_, err := io.ReadFull(s, b[:])
	return err == nil && b[0] == lightOK
}

type reservation struct {
	card     *ContactCard
	key      ed25519.PublicKey
	trial    *TrialEnrollment
	link     *yamux.Session
	observed *quic.Conn
	expires  time.Time
	slots    chan struct{}
}
type lighthouse struct {
	entryDir  string
	entryMu   sync.Mutex
	mu        sync.Mutex
	members   map[string]*reservation
	access    lightAccess
	trial     *TrialEnrollment
	trialFile string
	id        *Identity
	wg        sync.WaitGroup
}

func ServeLighthouse(ctx context.Context, dir, listen string, udp bool) error {
	a, err := readLight(filepath.Join(dir, "lighthouse.json"))
	if err != nil {
		return err
	}
	id, err := loadOrCreateIdentity(dir, "lighthouse", "service")
	if err != nil {
		return err
	}
	if !bytes.Equal(id.PublicKey, a.PublicKey) {
		return c.ErrDenied
	}
	ln, err := net.Listen("tcp4", listen)
	if err != nil {
		return err
	}
	h := &lighthouse{entryDir: dir, members: make(map[string]*reservation), access: a, id: id}
	// Only a local administrator can install this optional short-lived
	// roster. Existing client registrations don't depend on the trial.
	if data, e := os.ReadFile(filepath.Join(dir, "natlab.json")); e == nil {
		var t TrialEnrollment
		if decodeStrict(data, &t) == nil && t.valid(time.Now()) {
			h.trial = &t
			h.trialFile = filepath.Join(dir, "natlab.json")
		}
	}
	return h.serve(ctx, ln, udp)
}

func (h *lighthouse) serve(parent context.Context, ln net.Listener, udp bool) error {
	ctx, cancel := context.WithCancel(parent)
	defer h.wg.Wait()
	defer cancel()
	defer ln.Close()
	if h.entryDir != "" {
		h.wg.Go(func() { h.expireEntries(ctx) })
	}
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	conf := &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{lightProto}, ClientAuth: tls.RequireAnyClientCert,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			cert, err := makeTLSCertificate(h.id, time.Now())
			return &cert, err
		}}
	if udp {
		if err := h.observe(ctx, ln.Addr().String(), conf.Clone()); err != nil {
			return err
		}
	}
	// The setup API shares the TCP port but never participates in UDP routing.
	conf.NextProtos = append(conf.NextProtos, entryProtocol)
	slots := make(chan struct{}, 128)
	for {
		raw, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case slots <- struct{}{}:
			h.wg.Go(func() {
				defer func() { <-slots }()
				defer raw.Close()
				stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
				defer stop()
				h.register(ctx, tls.Server(raw, conf))
			})
		default:
			_ = raw.Close()
		}
	}
}

// Observe the source of a QUIC handshake from the exact mesh socket. The
// device needs a matching, live TCP reservation. No payload is forwarded here.
func (h *lighthouse) observe(ctx context.Context, addr string, conf *tls.Config) error {
	conf.VerifyConnection = func(s tls.ConnectionState) error {
		pub, err := peerPublicKey(s, time.Now())
		if err != nil {
			return err
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.members[string(pub)] == nil {
			return c.ErrDenied
		}
		return nil
	}
	cfg := udpConfig()
	cfg.MaxIncomingStreams = -1
	listener, err := quic.ListenAddr(addr, conf, cfg)
	if err != nil {
		return err
	}
	h.wg.Go(func() {
		defer listener.Close()
		for {
			q, err := listener.Accept(ctx)
			if err != nil {
				return
			}
			pub, err := peerPublicKey(q.ConnectionState().TLS, time.Now())
			h.mu.Lock()
			r := h.members[string(pub)]
			var old *quic.Conn
			if err == nil && r != nil {
				old, r.observed = r.observed, q
			}
			h.mu.Unlock()
			if old != nil {
				_ = old.CloseWithError(0, "refreshed")
			}
			if r == nil || err != nil {
				_ = q.CloseWithError(1, "expired")
			}
		}
	})
	return nil
}

func (h *lighthouse) register(ctx context.Context, conn *tls.Conn) {
	_ = conn.SetDeadline(time.Now().Add(lightHandshake))
	if conn.HandshakeContext(ctx) != nil {
		return
	}
	state := conn.ConnectionState()
	key, err := peerPublicKey(state, time.Now())
	if err == nil && state.NegotiatedProtocol == entryProtocol && h.entryDir != "" {
		h.handleEntry(conn)
		return
	}
	if err != nil || state.NegotiatedProtocol != lightProto {
		return
	}
	var code [32]byte
	if _, err = io.ReadFull(conn, code[:]); err != nil {
		return
	}
	var trial *TrialEnrollment
	if !h.validAccess(code[:]) {
		h.mu.Lock()
		trial = h.trial
		h.mu.Unlock()
		if !trial.admits(key, code[:], time.Now()) {
			return
		}
	}
	if _, err = conn.Write([]byte{lightOK}); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	session, err := yamux.Server(conn, lightMux(), nil)
	if err != nil {
		return
	}
	defer session.Close()
	if trial != nil {
		timer := time.AfterFunc(time.Until(trial.Until), func() { _ = session.Close() })
		defer timer.Stop()
	}
	r := &reservation{key: key, trial: trial, link: session, expires: time.Now().Add(lightLease), slots: make(chan struct{}, lightLimit)}
	h.mu.Lock()
	if trial != nil && (h.trial != trial || !time.Now().Before(trial.Until)) {
		h.mu.Unlock()
		return
	}
	old := h.members[string(key)]
	h.members[string(key)] = r
	h.mu.Unlock()
	if old != nil {
		_ = old.link.Close()
	}
	defer func() {
		h.mu.Lock()
		if h.members[string(key)] == r {
			delete(h.members, string(key))
		}
		q := r.observed
		h.mu.Unlock()
		if q != nil {
			_ = q.CloseWithError(0, "expired")
		}
	}()
	h.wg.Go(func() {
		tick := time.NewTicker(lightLease / 3)
		defer tick.Stop()
		for {
			select {
			case <-session.CloseChan():
				return
			case now := <-tick.C:
				h.mu.Lock()
				expired := now.After(r.expires)
				h.mu.Unlock()
				if expired {
					_ = session.Close()
					return
				}
			}
		}
	})
	for {
		stream, err := session.AcceptStream()
		if err != nil {
			return
		}
		select {
		case r.slots <- struct{}{}:
			h.wg.Go(func() {
				defer func() { <-r.slots }()
				defer stream.Close()
				h.request(ctx, r, stream)
			})
		default:
			_ = stream.Reset()
		}
	}
}

func observed(r *reservation) netip.AddrPort {
	if r.observed != nil && r.observed.Context().Err() == nil {
		addr := r.observed.RemoteAddr().(*net.UDPAddr).AddrPort()
		return netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
	}
	return netip.AddrPort{}
}

func (h *lighthouse) request(parent context.Context, from *reservation, src *yamux.Stream) {
	ctx, cancel := context.WithTimeout(parent, lightHandshake)
	defer cancel()
	deadline, _ := ctx.Deadline()
	_ = src.SetDeadline(deadline)
	var op [1]byte
	if _, err := io.ReadFull(src, op[:]); err != nil {
		return
	}
	h.mu.Lock()
	if h.members[string(from.key)] != from || time.Now().After(from.expires) {
		h.mu.Unlock()
		return
	}
	if op[0] == lightDirectory {
		h.mu.Unlock()
		h.directory(from, src)
		return
	}
	if op[0] == lightSelf {
		// Only return the caller's own live, authenticated UDP observation.
		addr := observed(from)
		h.mu.Unlock()
		if addr.Addr().Is4() {
			b, _ := addr.MarshalBinary()
			_, _ = src.Write(append([]byte{lightOK}, b...))
		}
		return
	}
	if op[0] == lightRenew {
		from.expires = time.Now().Add(lightLease)
		h.mu.Unlock()
		_, _ = src.Write([]byte{lightOK})
		return
	}
	if op[0] == lightEndTrial {
		closing, err := h.endTrialLocked(from)
		h.mu.Unlock()
		if err != nil {
			return
		}
		_, _ = src.Write([]byte{lightOK})
		// Wait for the controller to consume its acknowledgement.
		_ = src.CloseWrite()
		_, _ = src.Read(op[:])
		for _, r := range closing {
			_ = r.link.Close()
		}
		return
	}
	h.mu.Unlock()
	if op[0] != lightMeet && op[0] != lightRelay && op[0] != lightProject && op[0] != lightPair {
		return
	}
	var key [32]byte
	if _, err := io.ReadFull(src, key[:]); err != nil {
		return
	}
	h.mu.Lock()
	to := h.members[string(key[:])]
	if to == nil || to == from || to.trial != from.trial || time.Now().After(to.expires) {
		h.mu.Unlock()
		return
	}
	a, b := observed(from), observed(to)
	h.mu.Unlock()
	if op[0] == lightPair && from.trial != nil {
		return
	}
	if op[0] == lightMeet && (!a.IsValid() || !b.IsValid()) {
		return
	}
	select {
	case to.slots <- struct{}{}:
		defer func() { <-to.slots }()
	default:
		return
	}
	dst, err := to.link.OpenStream(ctx)
	if err != nil {
		return
	}
	defer dst.Close()
	_ = dst.SetDeadline(deadline)
	msg := append([]byte{op[0]}, from.key...)
	reply := []byte{lightOK}
	if op[0] == lightMeet {
		msg, _ = a.AppendBinary(msg)
		reply, _ = b.AppendBinary(reply)
	}
	if _, err = dst.Write(msg); err != nil {
		return
	}
	var opReply [1]byte
	if _, err = io.ReadFull(dst, opReply[:]); err != nil {
		return
	}
	if opReply[0] != lightOK {
		if op[0] == lightProject && opReply[0] == lightDenied {
			// A reachable producer declined. Do not mistake this for an
			// outage and read from the coordinator's cached copy.
			_, _ = src.Write([]byte{lightDenied})
		}
		return
	}
	if _, err = src.Write(reply); err != nil {
		return
	}
	if op[0] == lightPair {
		// Only a small bounded handshake/receipt, with both deadlines intact.
		done := make(chan struct{})
		go func() { _, _ = io.Copy(dst, io.LimitReader(src, 32<<10)); _ = dst.CloseWrite(); close(done) }()
		_, _ = io.Copy(src, io.LimitReader(dst, 32<<10))
		_ = src.CloseWrite()
		_ = src.SetReadDeadline(time.Now())
		<-done
		return
	}
	if op[0] == lightMeet {
		if readOK(src) {
			_, _ = dst.Write([]byte{lightSync})
		}
		return
	}
	// A circuit carries opaque end-to-end TLS records. No application-level
	// retry here. Bound work per direction, and let either side abort both.
	_ = src.SetDeadline(time.Time{})
	_ = dst.SetDeadline(time.Time{})
	copyOne := func(out, in *yamux.Stream) {
		_, _ = io.Copy(out, io.LimitReader(in, 1<<30))
		_ = out.CloseWrite()
	}
	done := make(chan struct{}, 1)
	go func() { copyOne(dst, src); done <- struct{}{} }()
	copyOne(src, dst)
	_ = src.SetReadDeadline(time.Now().Add(time.Second))
	<-done
}
