package main

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Opt-in owner subnet signal. This socket accepts only a fixed-size usage
// milestone, never a command, chat transcript, filename or approval response.
type noticeLink struct {
	conn  *net.UDPConn
	peers map[netip.AddrPort]bool
	box   cipher.AEAD
	done  chan struct{}
	wg    sync.WaitGroup
}

func configureNotices(e *rhyax.Engine) (func(), error) {
	addr, peers, key := os.Getenv("RHYAX_NOTICE_ADDR"), os.Getenv("RHYAX_NOTICE_PEERS"), os.Getenv("RHYAX_NOTICE_KEY")
	os.Unsetenv("RHYAX_NOTICE_KEY")
	if addr == "" && peers == "" && key == "" {
		return func() {}, nil
	}
	l, err := listenNotices(addr, key)
	if err != nil {
		return nil, err
	}
	for _, p := range strings.Split(peers, ",") {
		ep, err := netip.ParseAddrPort(strings.TrimSpace(p))
		if err != nil || ep.Port() == 0 || !ep.Addr().Is4() || ep.Addr().IsUnspecified() || ep.Addr().IsMulticast() {
			l.conn.Close()
			return nil, errors.New("请指定通知节点的 IPv4 地址与端口")
		}
		l.peers[ep] = true
	}
	l.start(e.SubnetNotices(), e.ReceiveMilestone)
	return l.close, nil
}
func listenNotices(addr, key string) (*noticeLink, error) {
	k, err := hex.DecodeString(key)
	if err != nil || len(k) != 32 {
		return nil, errors.New("RHYAX_NOTICE_KEY 必须是 32 字节随机密钥的十六进制表示")
	}
	c, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	box, err := cipher.NewGCMWithRandomNonce(c)
	if err != nil {
		return nil, err
	}
	ep, err := netip.ParseAddrPort(addr)
	if err != nil || !ep.Addr().Is4() {
		return nil, errors.New("请检查 RHYAX_NOTICE_ADDR")
	}
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(ep))
	if err != nil {
		return nil, err
	}
	return &noticeLink{conn: conn, peers: map[netip.AddrPort]bool{}, box: box, done: make(chan struct{})}, nil
}
func (l *noticeLink) close() { close(l.done); l.conn.Close(); l.wg.Wait() }
func (l *noticeLink) start(out <-chan rhyax.SubnetNotice, receive func(string, int64)) {
	const kind = "rhyaxon/usage/v1"
	l.wg.Add(2)
	go func() {
		defer l.wg.Done()
		for {
			select {
			case <-l.done:
				return
			case n, ok := <-out:
				if !ok {
					return
				}
				if n.Tool != "notify_subnet" {
					continue
				}
				msg := binary.BigEndian.AppendUint64(nil, uint64(time.Now().UnixMilli()))
				msg = binary.BigEndian.AppendUint64(msg, uint64(n.Percent))
				data := l.box.Seal(nil, nil, msg, []byte(kind))
				for p := range l.peers {
					if _, err := l.conn.WriteToUDPAddrPort(data, p); err != nil {
						log.Print("子网用量提醒未送达")
					}
				}
			}
		}
	}()
	go func() {
		defer l.wg.Done()
		buf := make([]byte, 128)
		latest := map[netip.AddrPort]int64{}
		for {
			n, peer, err := l.conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				select {
				case <-l.done:
					return
				default:
					continue
				}
			}
			if !l.peers[peer] || n != 16+l.box.Overhead() {
				continue
			}
			msg, err := l.box.Open(nil, nil, buf[:n], []byte(kind))
			if err != nil {
				continue
			}
			at, pct := int64(binary.BigEndian.Uint64(msg)), int64(binary.BigEndian.Uint64(msg[8:]))
			now := time.Now().UnixMilli()
			if pct < 25 || pct%25 != 0 || at <= latest[peer] || at < now-60000 || at > now+60000 {
				continue
			}
			latest[peer] = at
			receive(peer.String(), pct)
		}
	}()
}
