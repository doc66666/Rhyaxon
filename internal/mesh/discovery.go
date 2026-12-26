package mesh

import (
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	defaultDiscoveryInterval = 5 * time.Second
	minDiscoveryInterval     = 10 * time.Millisecond
	maxDiscoveryPacket       = 8 << 10
)

type discoveryRuntime struct {
	conn  *net.UDPConn
	send  *net.UDPConn
	local *LoopbackGroup
	stop  chan struct{}
	wg    sync.WaitGroup
}

func parseDiscoveryGroup(raw string) (*net.UDPAddr, error) {
	if raw == "" {
		return nil, nil
	}
	group, err := net.ResolveUDPAddr("udp4", raw)
	if err != nil || group.IP == nil || group.Port < 1 || group.Port > 65535 {
		return nil, fmt.Errorf("%w: invalid discovery multicast address", c.ErrInvalid)
	}
	ip4 := group.IP.To4()
	if ip4 == nil || !ip4.IsMulticast() {
		return nil, fmt.Errorf("%w: discovery address must be IPv4 multicast", c.ErrInvalid)
	}
	group.IP = ip4
	return group, nil
}

func validateDiscoveryConfig(cfg *Config) error {
	if cfg.DiscoveryInterval == 0 {
		cfg.DiscoveryInterval = defaultDiscoveryInterval
	}
	if cfg.DiscoveryInterval < minDiscoveryInterval {
		return fmt.Errorf("%w: discovery interval is too small", c.ErrInvalid)
	}
	if cfg.AddressTTL == 0 {
		cfg.AddressTTL = defaultAddressTTL
	}
	if cfg.AddressTTL < cfg.DiscoveryInterval || cfg.AddressTTL > maxAddressRecordTTL {
		return fmt.Errorf("%w: invalid address record ttl", c.ErrInvalid)
	}
	if cfg.DiscoveryAddr != "" {
		if _, err := parseDiscoveryGroup(cfg.DiscoveryAddr); err != nil {
			return err
		}
	}
	if len(cfg.AdvertiseAddresses) > 0 {
		addrs, err := normalizeAddresses(cfg.AdvertiseAddresses)
		if err != nil {
			return err
		}
		if len(tcpCandidates(addrs)) != len(addrs) {
			return fmt.Errorf("%w: advertise requires TCP addresses", c.ErrInvalid)
		}
		if len(addrs) == 0 {
			return fmt.Errorf("%w: advertise addresses cannot be empty", c.ErrInvalid)
		}
		cfg.AdvertiseAddresses = addrs
	}
	return nil
}

func resolveDiscoveryInterface(spec string) (*net.Interface, error) {
	if spec == "" {
		return nil, nil
	}
	if iface, err := net.InterfaceByName(spec); err == nil {
		return iface, nil
	}
	ip := net.ParseIP(spec)
	if ip == nil {
		return nil, fmt.Errorf("%w: discovery interface not found", c.ErrInvalid)
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for i := range interfaces {
		iface := &interfaces[i]
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var local net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				local = v.IP
			case *net.IPAddr:
				local = v.IP
			}
			if local != nil && local.Equal(ip) {
				return iface, nil
			}
		}
	}
	return nil, fmt.Errorf("%w: discovery interface address not found", c.ErrInvalid)
}

func (n *Node) startDiscovery() error {
	if n.cfg.DiscoveryAddr == "" {
		return nil
	}
	group, err := parseDiscoveryGroup(n.cfg.DiscoveryAddr)
	if err != nil {
		return err
	}
	iface, err := resolveDiscoveryInterface(n.cfg.DiscoveryInterface)
	if err != nil {
		return err
	}
	conn, err := net.ListenMulticastUDP("udp4", iface, group)
	if err != nil {
		return fmt.Errorf("mesh discovery listen: %w", err)
	}
	// net.ListenMulticastUDP explicitly disables multicast loopback; on a
	// single-host or loopback link (and for two processes on one workstation)
	// the listener must opt back in to receive locally originated beacons.
	if err := configureMulticastSender(conn, nil); err != nil {
		_ = conn.Close()
		return fmt.Errorf("mesh discovery listen multicast options: %w", err)
	}
	var local *net.UDPAddr
	if iface != nil {
		ip := interfaceIPv4(iface)
		if ip == nil {
			_ = conn.Close()
			return fmt.Errorf("%w: discovery interface has no IPv4 address", c.ErrInvalid)
		}
		local = &net.UDPAddr{IP: ip}
	}
	send, err := net.DialUDP("udp4", local, group)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("mesh discovery sender: %w", err)
	}
	var localIP net.IP
	if local != nil {
		localIP = local.IP
	}
	if err := configureMulticastSender(send, localIP); err != nil {
		_ = conn.Close()
		_ = send.Close()
		return fmt.Errorf("mesh discovery multicast options: %w", err)
	}
	_ = conn.SetReadBuffer(64 << 10)
	n.runDiscovery(&discoveryRuntime{conn: conn, send: send})
	return nil
}

func (n *Node) runDiscovery(d *discoveryRuntime) {
	d.stop = make(chan struct{})
	d.wg.Add(2)
	n.discMu.Lock()
	n.disc = d
	n.discMu.Unlock()
	go n.discoveryReadLoop(d)
	go n.discoverySendLoop(d)
}

func interfaceIPv4(iface *net.Interface) net.IP {
	addrs, err := iface.Addrs()
	if err != nil {
		return nil
	}
	for _, addr := range addrs {
		var ip net.IP
		switch v := addr.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip4 := ip.To4(); ip4 != nil {
			return ip4
		}
	}
	return nil
}

func (n *Node) stopDiscovery() {
	n.discMu.Lock()
	d := n.disc
	n.disc = nil
	n.discMu.Unlock()
	if d == nil {
		return
	}
	close(d.stop)
	if d.local != nil {
		d.local.members.Delete(d.conn)
	} else {
		_ = d.send.Close()
	}
	_ = d.conn.Close()
	d.wg.Wait()
}

func (n *Node) discoveryReadLoop(d *discoveryRuntime) {
	defer d.wg.Done()
	buf := make([]byte, maxDiscoveryPacket+1)
	for {
		nr, _, err := d.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-d.stop:
				return
			default:
				return
			}
		}
		if nr <= 0 || nr > maxDiscoveryPacket {
			continue
		}
		var rec AddressRecord
		if err := decodeStrict(buf[:nr], &rec); err != nil {
			continue
		}
		if rec.Node == n.identity.Node {
			continue
		}
		// Discovery only refreshes already pinned peers. Unpaired identities
		// are ignored; revocation is enforced inside ApplyAddressRecord/trust.
		_, _ = n.ApplyAddressRecord(rec)
	}
}

func (n *Node) discoverySendLoop(d *discoveryRuntime) {
	defer d.wg.Done()
	send := func() {
		rec, err := n.AddressRecord(n.cfg.AddressTTL)
		if err != nil {
			return
		}
		data, err := json.Marshal(rec)
		if err != nil || len(data) > maxDiscoveryPacket {
			return
		}
		_ = d.send.SetWriteDeadline(time.Now().Add(time.Second))
		if d.local != nil {
			d.local.broadcast(d.send, data)
			return
		}
		_, _ = d.send.Write(data)
	}
	send()
	ticker := time.NewTicker(n.cfg.DiscoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-ticker.C:
			send()
		}
	}
}
