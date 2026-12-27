"""Minimal PCP MAP fixture for a single lab UDP socket. Never use host networking."""
from contextlib import ExitStack
import ipaddress
import json
import os
from pathlib import Path
import runpy
import socket
import struct
import subprocess as sp
import sys
import time

lab = runpy.run_path(str(Path(__file__).with_name("net-audit.py")))
run, nft, inside = (lab[k] for k in ("run", "nft", "in_net"))
WAN, OUT, LAN, CLIENT = "198.18.0.1", "198.18.0.2", "10.94.1.1", "10.94.1.10"
MAP = struct.Struct("!12sB3xHH16s")
REQUEST = struct.Struct("!BBHI16s")
RESPONSE = struct.Struct("!BBBBII12x")


def packed(ip):
    return ipaddress.IPv6Address("::ffff:" + ip).packed


def endpoint(pid, addr, timeout=1):
    # A socket stays in its network namespace when its creator switches back.
    with open("/proc/self/ns/net", "rb") as prev, open(f"/proc/{pid}/ns/net", "rb") as target:
        os.setns(target.fileno(), os.CLONE_NEWNET)
        try:
            s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            s.bind(addr)
            s.settimeout(timeout)
            return s
        finally:
            os.setns(prev.fileno(), os.CLONE_NEWNET)


def simulate(log, stack):
    os.unshare(os.CLONE_NEWNET)
    if len(run("ip", "-o", "link").splitlines()) != 1 or run("ip", "route"):
        raise RuntimeError("empty lab only")
    me = os.getpid()

    def namespace():
        p = stack.enter_context(sp.Popen(["unshare", "-n", "sleep", "90"]))
        stack.callback(p.terminate)
        lab["join_net"](p)
        return p.pid

    router, end = namespace(), namespace()
    lab["fabric"](me, "outside", WAN)
    lab["attach"](me, "outside", 1, router, OUT)
    lab["fabric"](router, "inside", LAN)
    lab["attach"](router, "inside", 11, end, CLIENT, LAN)
    inside(router, "sysctl", "-q", "-w", "net.ipv4.ip_forward=1")
    nft(router, """table ip fixture {
        chain lease { type nat hook prerouting priority dstnat; policy accept; }
        chain forward { type filter hook forward priority filter; policy drop;
            ct status dnat counter accept
        }
    }""")
    nft(router, """table ip upstream {
        chain ingress_policy { type filter hook prerouting priority raw; policy accept; }
    }""")
    gw = stack.enter_context(endpoint(router, (LAN, 5351)))
    ctl = stack.enter_context(endpoint(end, (CLIENT, 43300)))
    app = stack.enter_context(endpoint(end, (CLIENT, 43301), .080))
    started = time.monotonic()

    def record(**data):
        print(json.dumps(dict(elapsed_ms=round((time.monotonic()-started)*1000), **data)), file=log, flush=True)

    def exchange(lifetime):
        request = (REQUEST.pack(2, 1, 0, lifetime, packed(CLIENT))
                   + MAP.pack(nonce, 17, 43301, 43123, bytes(16)))
        ctl.sendto(request, (LAN, 5351))
        frame, source = gw.recvfrom(128)
        # The gateway accepts only this fixture's fixed tuple and nonce.
        if source != ctl.getsockname() or len(frame) != 60 or frame != request:
            raise ValueError("unexpected request")
        ver, op, reserved, ttl, ip = REQUEST.unpack(frame[:24])
        fields = MAP.unpack(frame[24:])
        if (ver, op, reserved, ip, fields) != (2, 1, 0, packed(CLIENT), (nonce, 17, 43301, 43123, bytes(16))):
            raise ValueError("unexpected MAP")
        result = 2 if mode == "denied" else 0
        if not result:
            if ttl:
                nft(router, f"add rule ip fixture lease ip daddr {OUT} udp dport 43123 counter dnat to {CLIENT}:43301")
            else:
                nft(router, "flush chain ip fixture lease")
        reply = (RESPONSE.pack(2, 129, 0, result, 0 if result else ttl, int(time.monotonic()-started))
                 + MAP.pack(nonce, 17, 43301, 43123, packed(OUT)))
        gw.sendto(reply, source)
        got, origin = ctl.recvfrom(128)
        if origin != gw.getsockname() or got != reply or MAP.unpack(got[24:])[0] != nonce:
            raise ValueError("bad reply")
        record(mode=mode, trial=r, request=frame.hex(), response=got.hex(), result=result,
               rule=inside(router, "nft", "list", "chain", "ip", "fixture", "lease"))
        return RESPONSE.unpack(got[:24])[3]

    def probe(stage, port, expected):
        # A fresh origin port for every packet prevents conntrack from reusing
        # the tuple of an earlier (removed) mapping.
        payload = f"{r}/{stage}".encode()
        with endpoint(me, (WAN, port)) as probe_socket:
            probe_socket.sendto(payload, (OUT, 43123))
            try:
                data, sender = app.recvfrom(128)
                seen = data == payload and sender == (WAN, port)
            except TimeoutError:
                seen = False
        record(mode=mode, trial=r, stage=stage, port=port, delivered=seen, expected=expected)
        if seen != expected:
            raise ValueError("mapped reachability mismatch")

    for r in range(12):
        mode = ("granted", "denied", "upstream")[r % 3]
        nonce = os.urandom(12)
        port = 44000 + 3*r
        if mode == "upstream":
            nft(router, f"add rule ip upstream ingress_policy ip daddr {OUT} udp dport 43123 counter drop")
        probe("before", port, False)
        code = exchange(60)
        probe("during", port+1, mode == "granted")
        if code == 0:
            exchange(0)
        probe("after", port+2, False)
        record(mode=mode, trial=r, upstream=inside(router, "nft", "list", "chain", "ip", "upstream", "ingress_policy"))
        nft(router, "flush chain ip upstream ingress_policy")


if __name__ == "__main__":
    with Path(sys.argv[1]).open("x") as log, ExitStack() as stack:
        simulate(log, stack)
