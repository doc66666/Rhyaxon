//go:build windows

package mesh

import (
	"fmt"
	"net"
	"syscall"
)

func configureMulticastSender(conn *net.UDPConn, ip net.IP) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var sockErr error
	ctrlErr := raw.Control(func(fd uintptr) {
		h := syscall.Handle(fd)
		if ip != nil {
			ip4 := ip.To4()
			if ip4 == nil {
				sockErr = fmt.Errorf("not an IPv4 multicast interface")
				return
			}
			var addr [4]byte
			copy(addr[:], ip4)
			if err := syscall.SetsockoptInet4Addr(h, syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, addr); err != nil {
				sockErr = err
				return
			}
		}
		if err := syscall.SetsockoptInt(h, syscall.IPPROTO_IP, syscall.IP_MULTICAST_LOOP, 1); err != nil {
			sockErr = err
		}
	})
	if ctrlErr != nil {
		return ctrlErr
	}
	return sockErr
}
