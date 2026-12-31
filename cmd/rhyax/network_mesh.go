//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

type meshLink struct {
	*mesh.Node
	leaf       leafTrial
	membership memberChanges
	view       subnetMap
	station    *station
	unmount    func()
	pool       *peerPool
	known      map[string]mesh.TrustedPeer // last local snapshot, protected by pool.mu
}

func (l *meshLink) Close() error {
	if l.station != nil {
		l.station.closeCoop()
		l.station.vectors.close()
	}
	l.pool.close()
	l.unmount()
	return l.Node.Close()
}

// The desktop without a lighthouse needs a reachable signed return address.
// Ask the OS which local address it would use for discovery, without sending
// a packet. Do not bind a wildcard, public IP, or the workbench HTTP port.
func lanListener(group string) string {
	const fallback = "127.0.0.1:0"
	if group == "" {
		group = "239.255.48.31:47832"
	}
	dst, err := net.ResolveUDPAddr("udp4", group)
	if err != nil || !dst.IP.IsMulticast() {
		return fallback
	}
	sock, err := net.DialUDP("udp4", nil, dst)
	if err != nil {
		return fallback
	}
	defer sock.Close()
	ip := sock.LocalAddr().(*net.UDPAddr).IP.To4()
	if ip == nil || !ip.IsPrivate() {
		return fallback
	}
	return net.JoinHostPort(ip.String(), "0")
}

func (s *station) connect(dir, addr string) error {
	if addr == "lan" {
		addr = lanListener(s.discoveryAddr)
		if addr == "127.0.0.1:0" {
			// Offline first launch should still allow a local workstation.
			s.discoveryAddr = ""
		}
	}
	if s.advertise != "" {
		return s.listenMesh(dir, addr, []string{s.advertise})
	}
	return s.listenMesh(dir, addr, nil)
}

func (s *station) listenMesh(dir, addr string, advertise []string) error {
	return s.listenWithTransport(dir, addr, advertise, nil)
}

// Install any transport decoration before the node or background services
// start. The station's link stays immutable for the lifetime of the mesh.
func (s *station) listenWithTransport(dir, addr string, advertise []string, decorate func(link) link) error {
	h := s.host
	if !strings.Contains(h.Node, "/") || h.Owner == "" || strings.HasSuffix(h.Node, "/") {
		return c.ErrInvalid
	}
	inbox, err := bridge.OpenInbox(filepath.Join(dir, "received"), h.Node)
	if err != nil {
		return err
	}
	h.Inbox = inbox
	pool := newPeerPool()
	l := &meshLink{station: s, pool: pool}
	h.DirectoryRPC = l.directoryRPC
	h.ProjectEdge = func(issuer, peer, pin string, key []byte) bool {
		who, ok := l.Identity(issuer)
		return ok && who.Subject == h.Owner && mesh.Fingerprint(key) == pin && l.AllowsProjectEdge(peer, key)
	}
	n, err := mesh.NewNode(mesh.Config{Dir: dir, Node: h.Node, Subject: h.Owner, ListenAddr: addr, OwnerAudience: "owner", Executor: chatExecutor{h, s},
		ProjectReader: h.ResolveProjectReader,
		AcceptContactReply: func(acc mesh.Acceptance) error {
			if !s.networkSetup || s.leaving.Load() || l.retired(acc.Accepter.Node) || !managedOwner(h.Owner) {
				return c.ErrDenied
			}
			_, err := l.CompletePair(&acc, func(aud, node, owner string) bool {
				return aud == "member" && owner != h.Owner && managedOwner(owner) && validManagedNode(node, owner)
			})
			return err
		},
		AcceptOwnReply: func(acc mesh.Acceptance) error {
			if s.leaving.Load() || l.retired(acc.Accepter.Node) || (s.networkSetup && s.card.version() == 0) || !managedOwner(h.Owner) || acc.Accepter.Subject != h.Owner || !validManagedNode(acc.Accepter.Node, h.Owner) {
				return c.ErrDenied
			}
			_, err := l.CompletePair(&acc, func(aud, node, owner string) bool {
				return aud == "own-device" && owner == h.Owner && validManagedNode(node, owner)
			})
			if err != nil {
				return err
			}
			if err = s.syncOwnDevices(); err != nil {
				return err
			}
			s.refreshOnPair()
			return nil
		},
		UDP6Addr:       s.udp6Addr,
		ICEDiagnostics: os.Getenv("RHYAXON_ICE_DIAGNOSTICS"),
		PacketAdapter:  s.packetAdapter,
		UDPAddr:        s.udpAddr, STUNServer: s.stunServer, UDPAdvertise: s.publicUDP,
		LighthouseFile: s.lighthouseFile, LighthouseBackups: s.lighthouseBackups,
		AdvertiseAddresses: advertise, DiscoveryAddr: s.discoveryAddr, DiscoveryInterface: s.discoveryInterface,
		FileRelayAvailable: func() bool { return s.engine != nil && s.engine.FreeSlots() > 0 },
		MuxHandler: func(sess *mesh.Session) {
			sess.ServeHost(pool.ctx, func(ctx context.Context, st *mesh.Stream) {
				serveArtifact(ctx, h, sess.PeerNode(), st)
			})
		}})
	if err != nil {
		pool.close()
		return err
	}
	l.Node = n
	s.fingerprint = n.LocalFingerprint()
	if err = s.openDesk(dir); err != nil {
		pool.close()
		_ = n.Close()
		return err
	}
	if err = l.restoreDepartures(); err != nil {
		pool.close()
		_ = n.Close()
		return err
	}
	if err = s.openCard(dir); err != nil {
		pool.close()
		_ = n.Close()
		return err
	}
	if managedOwner(h.Owner) {
		s.initVectors(dir)
	}
	s.chat.dir = filepath.Join(dir, "messages")
	s.link = l
	if decorate != nil {
		s.link = decorate(l)
	}
	if err = s.syncOwnDevices(); err != nil {
		s.link = nil
		s.vectors.close()
		pool.close()
		n.Close()
		return err
	}
	for _, p := range n.TrustedPeers() {
		epoch := s.chatEpoch(p.Node, pairingPin(p))
		if _, err = s.chat.open(p.Node, epoch); err != nil {
			s.link = nil
			pool.close()
			n.Close()
			return err
		}
	}
	s.restoreMirrors()
	if err = n.Start(); err != nil {
		s.link = nil
		s.vectors.close()
		pool.close()
		n.Close()
		return err
	}
	unmount, err := s.catalog.Mount(bridge.ReadGrant{Principal: h.OwnerFor("directory"), Provider: "mesh", Capability: mesh.CapabilityPeers, Version: 1}, n.Provider())
	if err != nil {
		s.link = nil
		s.vectors.close()
		pool.close()
		n.Close()
		return err
	}
	l.unmount = unmount
	if err = h.OpenReceipts(dir, s.fingerprint); err != nil {
		s.link.Close()
		s.link = nil
		return err
	}
	if err = s.restorePlans(filepath.Join(dir, "plans")); err != nil {
		s.link.Close()
		s.link = nil
		return err
	}
	if err = s.openCoop(dir); err != nil {
		s.link.Close()
		s.link = nil
		return err
	}
	if s.vectors != nil {
		s.vectors.start()
	}
	// Transport-only stations have no local inference engine.
	if s.engine != nil {
		s.engine.SetWorkMethods(s.recallMethods)
	}
	return nil
}
func (l *meshLink) projectRoute(id string) bridge.ProjectRoute {
	for _, p := range l.TrustedPeers() {
		if p.Node == id && p.Subject == l.station.host.Owner && (p.AddressExpiresAt.IsZero() || p.AddressExpiresAt.After(time.Now())) {
			return bridge.ProjectRoute{Key: p.PublicKey, Addresses: p.Addresses}
		}
	}
	return bridge.ProjectRoute{}
}

func (l *meshLink) Pin(id string) string {
	for _, p := range l.TrustedPeers() {
		if p.Node == id {
			return mesh.Fingerprint(p.PublicKey)
		}
	}
	return ""
}
func pairingPin(p mesh.TrustedPeer) string {
	return mesh.Fingerprint(p.PublicKey) + "@" + p.PairedAt.UTC().Format(time.RFC3339Nano)
}
func (l *meshLink) coopPin(id string) string {
	_, pin := l.chatIdentity(id)
	return pin
}
func (l *meshLink) chatIdentity(id string) (c.Principal, string) {
	for _, p := range l.TrustedPeers() {
		if p.Node == id {
			return c.Principal{Subject: p.Subject, Node: id, Audience: p.Audience}, pairingPin(p)
		}
	}
	return c.Principal{}, ""
}

func (l *meshLink) ownerEpochs() map[string]string {
	epochs := map[string]string{}
	for _, p := range l.TrustedPeers() {
		if p.Audience == "own-device" && p.Subject == l.station.host.Owner && validManagedNode(p.Node, p.Subject) {
			epochs[p.Node] = pairingPin(p)
		}
	}
	return epochs
}
func (l *meshLink) Identity(id string) (c.Principal, bool) {
	for _, p := range l.TrustedPeers() {
		if p.Node == id {
			return c.Principal{Subject: p.Subject, Node: p.Node, Audience: p.Audience}, true
		}
	}
	return c.Principal{}, false
}
func (l *meshLink) Pair(op string, b json.RawMessage) (any, error) {
	owner := l.station.host.Owner
	allowed := func(audience, node, subject string) bool {
		if l.station.leaving.Load() || l.retired(node) || !strings.HasPrefix(node, subject+"/") || strings.Contains(subject, "/") {
			return false
		}
		if audience == "own-device" {
			return managedOwner(owner) && owner == subject && validManagedNode(node, subject)
		}
		return audience == "member" && (!managedOwner(owner) || owner != subject)
	}
	switch op {
	case "inviteOwn":
		if !managedOwner(owner) {
			return nil, c.ErrInvalid
		}
		return l.OwnInvitation()
	case "invite":
		if l.station.networkSetup && managedOwner(owner) {
			return l.ContactInvitation()
		}
		return l.CreateInvitation(24*time.Hour, "member")
	case "accept":
		var inv mesh.Invitation
		if json.Unmarshal(b, &inv) != nil {
			return nil, c.ErrInvalid
		}
		if !allowed(inv.JoinerAudience, inv.Inviter.Node, inv.Inviter.Subject) {
			return nil, c.ErrDenied
		}
		return l.AcceptInvitation(&inv, mesh.AcceptOptions{InviterAudience: inv.JoinerAudience})
	case "complete":
		var acc mesh.Acceptance
		if json.Unmarshal(b, &acc) != nil {
			return nil, c.ErrInvalid
		}
		peer, err := l.CompletePair(&acc, allowed)
		return peer.Node, err
	}
	return nil, c.ErrInvalid
}
func (l *meshLink) Directory(ctx context.Context) ([]c.VisiblePeer, error) {
	started := time.Now()
	v, err := l.station.read(ctx, localRead{Provider: "mesh", Capability: mesh.CapabilityPeers, Version: 1})
	if err != nil {
		return nil, err
	}
	var peers []c.VisiblePeer
	err = json.Unmarshal(v.Result.Data, &peers)
	if err != nil {
		return nil, err
	}
	// A user-requested probe is newer than the cached directory hint, unless
	// another session already reported activity or pairing changed mid-flight.
	pinned := make(map[string]string)
	for _, p := range l.TrustedPeers() {
		if !p.PairedAt.After(started) {
			pinned[p.Node] = mesh.Fingerprint(p.PublicKey)
		}
	}
	l.pool.mu.Lock()
	defer l.pool.mu.Unlock()
	for _, p := range peers {
		pin := pinned[p.Node]
		r := l.pool.history[p.Node]
		if pin == "" || r != nil && r.seen.After(started) {
			continue
		}
		var outcome error
		if !p.Online {
			outcome = c.ErrOffline
		}
		l.pool.observeLocked(p.Node, pin, outcome, 0)
	}
	return peers, nil
}

func (l *meshLink) returnEnrollment(ctx context.Context, raw json.RawMessage, value any) bool {
	var inv mesh.Invitation
	acc, ok := value.(*mesh.Acceptance)
	return ok && acc != nil && json.Unmarshal(raw, &inv) == nil && l.ReturnAcceptance(ctx, inv, *acc) == nil
}

func (l *meshLink) queueContact(raw json.RawMessage, value any) bool {
	var inv mesh.Invitation
	a, ok := value.(*mesh.Acceptance)
	return ok && a != nil && json.Unmarshal(raw, &inv) == nil && l.HoldContactReply(inv, *a)
}

func (l *meshLink) contacts(ctx context.Context, a request) (any, error) {
	s := l.station
	op := strings.TrimPrefix(a.Op, "contacts.")
	if a.ID != s.host.Node || s.leaving.Load() {
		return nil, c.ErrDenied
	}
	switch op {
	case "labels":
		// Resolve only public cards matching an existing contact, never an
		// untrusted display-name claim or a hidden/private invitation.
		board, err := l.Contacts(ctx, s.lighthouseFile, "list", "")
		if err != nil {
			return nil, err
		}
		return contactLabels(l.TrustedPeers(), board.Cards), nil
	case "list", "code", "revoke", "show", "hide":
		return l.Contacts(ctx, s.lighthouseFile, op, strings.TrimSpace(a.Material))
	case "lookup":
		card, err := mesh.ReadContact(ctx, s.lighthouseFile, a.Material)
		if err != nil {
			return nil, err
		}
		p := card.Invite.Inviter
		if p.Subject == s.host.Owner || !validManagedNode(p.Node, p.Subject) || !managedOwner(p.Subject) || l.retired(p.Node) {
			return nil, c.ErrDenied
		}
		return card, nil
	case "add":
		var card mesh.ContactCard
		if decodeLocal(a.Payload, &card) != nil || !card.Valid(time.Now()) {
			return nil, c.ErrInvalid
		}
		p := card.Invite.Inviter
		if !managedOwner(p.Subject) || !validManagedNode(p.Node, p.Subject) || s.host.Owner == p.Subject || l.retired(p.Node) {
			return nil, c.ErrDenied
		}
		if old, ok := l.Identity(p.Node); ok && (old.Subject != p.Subject || old.Audience != "member") {
			return nil, c.ErrDenied
		}
		raw, _ := json.Marshal(card.Invite)
		return s.action(ctx, request{Op: "acceptContact", Payload: raw})
	}
	return nil, c.ErrInvalid
}

// Contacts already checks the signatures and validity intervals of cards.
func contactLabels(peers []mesh.TrustedPeer, cards []mesh.ContactCard) map[string]string {
	members := make(map[string]mesh.TrustedPeer)
	for _, p := range peers {
		if p.Audience == "member" {
			members[p.Node] = p
		}
	}
	names := make(map[string]string)
	for _, card := range cards {
		p := card.Invite.Inviter
		if old, ok := members[p.Node]; ok && old.Subject == p.Subject && len(old.PublicKey) > 0 && bytes.Equal(old.PublicKey, p.PublicKey) {
			names[p.Node] = card.Name
		}
	}
	return names
}
