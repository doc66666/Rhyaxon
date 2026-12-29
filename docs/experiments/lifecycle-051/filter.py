from pathlib import Path
import json
lab = Path(__file__).resolve().parent
src = Path("internal/mesh/public.go").resolve()
target = lab / "public33.go"
s = src.read_text(encoding="utf8")
assert s.count("&quic.Transport{Conn: sock}") == 1
s = s.replace("&quic.Transport{Conn: sock}", "&quic.Transport{Conn: loss33(sock)}")
s += """
// Test binary only. The local loopback fabric otherwise permits ICE to
// upgrade every node. Apply ingress loss below the UDP transport for B/D.
type drop33 struct { net.PacketConn }
func loss33(c *net.UDPConn) net.PacketConn {
 if c.LocalAddr().(*net.UDPAddr).IP.String()=="127.0.0.2" { return drop33{c} }
 return c
}
func (c drop33) ReadFrom(p []byte) (int,net.Addr,error) {
 for {
   n, addr, err := c.PacketConn.ReadFrom(p)
   if err!=nil { return n,addr,err }
 }
}
"""
target.write_text(s,encoding="utf8")
(lab / "filter.json").write_text(json.dumps({"Replace":{str(src):str(target)}}),encoding="utf8")
