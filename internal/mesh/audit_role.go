//go:build linux && mesh && netaudit

package mesh

// The lab can change the route of the actual QUIC dialer without exposing
// test addresses, path state or any control hooks in a production build.
func (s *Session) AuditDialer() bool {
	u, ok := s.conn.(*udpStream)
	return ok && !u.path.inbound
}
