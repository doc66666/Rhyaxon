"""Run with unshare -Urn. See docs/network-audit.md. No external routes."""

import argparse
import contextlib
import itertools
import json
import os
import random
import subprocess as sp
import tempfile
import time
from pathlib import Path


def run(*args, stdin=None):
    return sp.run(args, input=stdin, text=True, check=True, stdout=sp.PIPE).stdout


def in_net(pid, *args, stdin=None):
    return run("nsenter", "-t", str(pid), "-n", *args, stdin=stdin)


def nft(pid, rules):
    in_net(pid, "nft", "-f", "-", stdin=rules + "\n")


def wait_for(ok, seconds=20):
    end = time.monotonic() + seconds
    while not ok():
        if time.monotonic() > end:
            raise TimeoutError("experiment stage did not start")
        time.sleep(0.05)


def join_net(p):
    my_net = os.readlink("/proc/self/ns/net")
    wait_for(lambda: os.readlink(f"/proc/{p.pid}/ns/net") != my_net)
    if p.poll() is not None:
        raise RuntimeError("participant failed to start")


def fabric(pid, dev, ip):
    in_net(pid, "ip", "link", "add", dev, "type", "bridge")
    in_net(pid, "ip", "addr", "add", ip + "/24", "dev", dev)
    in_net(pid, "ip", "link", "set", dev, "up")


def attach(router, bridge, port, other, address, gateway=None):
    src, dst = "out" + str(port), "in" + str(port)
    # Create on the parent, then move both ends into their own namespaces.
    run("ip", "link", "add", src, "type", "veth", "peer", "name", dst)
    run("ip", "link", "set", dst, "netns", str(other))
    if router != os.getpid():
        run("ip", "link", "set", src, "netns", str(router))
    in_net(router, "ip", "link", "set", src, "master", bridge)
    in_net(router, "ip", "link", "set", src, "up")
    in_net(other, "ip", "link", "set", "lo", "up")
    in_net(other, "ip", "addr", "add", address + "/24", "dev", dst)
    in_net(other, "ip", "link", "set", dst, "up")
    if gateway:
        in_net(other, "ip", "route", "add", "default", "via", gateway)


def continuity_run(mode, sites, routers, children, send, event, settle):
    # Count both directions at the actual pair of lighthouse sockets.
    nft(os.getpid(), """table inet wire {
chain rx { type filter hook input priority 0; policy accept;
ip daddr 198.18.0.1 meta l4proto { tcp, udp } th dport { 43001,43002 } counter
}
chain tx { type filter hook output priority 0; policy accept;
ip saddr 198.18.0.1 meta l4proto { tcp, udp } th sport { 43001,43002 } counter
}
}""")

    def meter(phase):
        table = json.loads(run("nft", "-j", "list", "table", "inet", "wire"))
        counts = {}
        for obj in table["nftables"]:
            if "rule" in obj:
                rule = obj["rule"]
                counts[rule["chain"]] = rule["expr"][-1]["counter"]["bytes"]
        event("meter", phase, counts["rx"], counts["tx"])

    def finish(keys):
        wait_for(lambda: all(Path(k + ".result").exists() for k in keys), 115)

    time.sleep(16)
    meter("warm")
    # All sites send bytes. Each cross-site ring leg has a paired recipient.
    batch = []
    for a in range(1, sites*3, 3):
        batch.extend([send(a, a+1, 131072), send(a+1, a+2, 131072)])
        if a+3 <= sites*3:
            batch.append(send(a+2, a+5, 131072))
    finish(batch)
    time.sleep(2)
    meter("start")
    burst = (16 if mode in ("pressure", "hold") else 2) << 20
    finish([send(a, a+3, burst) for a in (1, 2, 3)])
    meter("pre")
    a, b = (1, 2) if mode in ("move", "cycle", "upstream") else (3, 6)
    Path("task.begin").touch()
    wait_for(lambda: Path("task.started").exists())
    event("executing", a, b)
    focal = send(a, b, 6 << 20, cut=True)
    wait_for(lambda: Path("checkpoint").exists())
    cp = json.loads(Path("checkpoint").read_text())
    event("checkpoint", focal, cp["path"], cp["offset"])
    if mode in ("move", "cycle", "upstream"):
        # Real second NIC and a second routed subnet, with an overlap.
        n = cp["dialer"]
        other = 3-n
        r, p = routers[1].pid, children[n].pid
        dst = f"10.94.1.{other+9}"
        src = f"10.94.1.{n+9}"
        in_net(r, "ip", "addr", "add", "10.95.1.1/24", "dev", "inside")
        attach(r, "inside", 100+n, p, "10.95.1.11")
        def to_new():
            in_net(p, "ip", "route", "replace", dst+"/32", "via", "10.95.1.1", "dev", f"in{100+n}", "src", "10.95.1.11")
            event("new-source", n)

        def to_original():
            in_net(p, "ip", "route", "del", dst+"/32")
            event("original-source", n)

        if mode in ("cycle", "upstream"):
            # First new route drops UDP entirely. Restore it, then switch
            # three times on the same live transfer, reusing both sockets.
            rule = f"ip saddr 10.95.1.11 ip daddr {dst} meta l4proto udp counter drop"
            if mode == "upstream":
                # Compare a local EACCES/EPERM with a silent drop after sendto.
                nft(r, "insert rule ip router forward " + rule)
                nft(p, "add rule inet fault output udp dport 43699 " + rule)
            else:
                nft(p, "add rule inet fault output " + rule)
            to_new()
            if mode == "upstream":
                probe = """import socket,sys
for port in (43699,43700):
    try:
        print(port, socket.socket(socket.AF_INET,socket.SOCK_DGRAM).sendto(b'test',(sys.argv[1],port)))
    except OSError as e:
        print(port, 'errno', e.errno)
"""
                event("sendto", in_net(p, "python3", "-c", probe, dst).strip())
            time.sleep(3.1)
            event("rejected", in_net(p, "nft", "list", "table", "inet", "fault").strip())
            to_original()
            if mode == "upstream":
                listing = in_net(r, "nft", "-a", "list", "chain", "ip", "router", "forward")
                row, = [line for line in listing.splitlines() if "ip saddr 10.95.1.11" in line]
                event("upstream-filter", row.strip())
                nft(r, "delete rule ip router forward handle " + row.split("handle ")[-1].strip())
            nft(p, "flush chain inet fault output")
            time.sleep(3)
            to_new()
            time.sleep(3.5)
            to_original()
            time.sleep(3.5)
        to_new()
        event("route", n, in_net(p, "ip", "route", "get", dst).strip())
        time.sleep(3.5)
        nft(p, f"""add chain inet fault input {{ type filter hook input priority 0; policy accept; }}
add rule inet fault input ip daddr {src} ip saddr {dst} meta l4proto udp counter drop
add rule inet fault output ip saddr {src} ip daddr {dst} meta l4proto udp counter drop""")
        event("old-path-blocked", n)
    elif mode in ("peer", "pressure", "hold"):
        in_net(routers[3].pid, "ip", "link", "set", "out19", "down")
        event("helper-down", 9)
    else:
        r = routers[2].pid
        in_net(r, "ip", "link", "set", "out16", "down")
        in_net(r, "ip", "link", "set", "in2", "down")
        in_net(r, "ip", "addr", "del", "198.18.0.3/24", "dev", "in2")
        in_net(r, "ip", "addr", "add", "198.18.0.88/24", "dev", "in2")
        in_net(r, "ip", "link", "set", "in2", "up")
        event("wan-changed", 6)
    Path("cut").touch()
    event("resume")
    branch = send(7, 8, 1 << 20)
    time.sleep(9)
    meter("fault")
    if mode in ("peer", "pressure", "hold"):
        in_net(routers[3].pid, "ip", "link", "set", "out19", "up")
        event("helper-up", 9)
    elif mode == "strict":
        in_net(routers[2].pid, "ip", "link", "set", "out16", "up")
        event("cable-up", 6)
    elif mode in ("move", "cycle", "upstream"):
        event("filter", in_net(p, "nft", "list", "table", "inet", "fault").strip())
    finish([focal, branch])
    wait_for(lambda: Path("task.done").exists(), 100)
    event("received", focal, Path("task.done").read_text())
    time.sleep(12)
    meter("restored")
    finish([send(a, a+3, burst) for a in (1, 2, 3)])
    time.sleep(6)
    meter("end")
    if settle:
        event("observe-only", settle)
        time.sleep(settle)
    for n, r in routers.items():
        event("router", n, in_net(r.pid, "nft", "list", "table", "ip", "router").strip())
    event("end")


def experiment(
    binary,
    output,
    seed,
    static,
    cut_seconds,
    retry_after,
    *,
    unique=False,
    mapping="mixed",
    trace=False,
    probe=False,
    drop_input=False,
    sites=3,
    roam=False,
    routes=None,
    bounded=False,
    continuity=None,
    settle=0,
):
    # Require an isolated netns, no host interfaces, and no default route.
    original = os.readlink("/proc/self/ns/net")
    os.unshare(os.CLONE_NEWNET)
    if (
        os.readlink("/proc/self/ns/net") == original
        or len(run("ip", "-o", "link", "show").splitlines()) != 1
        or run("ip", "route", "show")
    ):
        raise RuntimeError("use a fresh unshare -Urn namespace")
    rng = random.Random(seed)
    run("ip", "link", "set", "lo", "up")
    fabric(os.getpid(), "outside", "198.18.0.1")
    edges = [
        (1, 2),
        (2, 3),
        (4, 5),
        (5, 6),
        (7, 8),
        (8, 9),
        (1, 4),
        (2, 5),
        (3, 6),
        (4, 7),
        (5, 8),
        (6, 9),
        (1, 7),
        (2, 8),
        (3, 9),
    ]
    for i in range(3, sites):
        a = i * 3 + 1
        edges.extend(
            [(a, a + 1), (a + 1, a + 2), (a - 3, a), (a - 2, a + 1), (a - 1, a + 2)]
        )
    if continuity in ("pressure", "hold"):
        # Three otherwise independent downloads now share one common neighbor.
        edges.remove((1, 7))
        edges.remove((2, 8))
        edges.extend([(1, 9), (2, 9), (4, 9), (5, 9)])
    rng.shuffle(edges)
    output.mkdir(exist_ok=False, parents=True)
    log = (output / "events.log").open("w")

    def event(*items):
        print(time.time_ns() // 1000000, *items, file=log, flush=True)

    event(
        "seed",
        seed,
        "static",
        static,
        "cut_seconds",
        cut_seconds,
        "retry_after",
        retry_after,
        "paired",
        edges,
    )
    Path("lab.json").write_text(json.dumps(edges))
    if continuity:
        Path("continuity").touch()
        if continuity in ("move", "cycle", "upstream"):
            Path("move").touch()
        if continuity == "hold":
            Path("hold").touch()
        event("continuity", continuity)
    if routes:
        # This file stays inside the disposable fixture, never in the log bundle.
        Path("route.key").write_bytes(os.urandom(32))
        Path("routes").write_text(routes)
        event("routes", routes)
        if bounded:
            Path("bounded").touch()
            event("bounded", True)
    event("fabric", "unique", unique, "mapping", mapping, "drop_input", drop_input)
    routers = {}
    children = {}
    monitors = []

    def start(role):
        with (output / f"{role}.log").open("a") as out:
            p = sp.Popen(
                ([] if role in ("main", "spare") else ["unshare", "-n"])
                + [
                    binary,
                    "-test.run=^TestNetworkAuditNamespace$",
                    "-test.timeout=8m",
                    "-test.v",
                ],
                env=dict(os.environ, AUDIT_ROLE=str(role)),
                stdout=out,
                stderr=sp.STDOUT,
            )
        children[role] = p
        return p

    def node_ip(n):
        if unique:
            return f"10.94.{(n - 1) // 3 + 1}."
        # Two independent sites deliberately reuse their LAN prefix.
        return f"10.94.{1 if n <= 6 else 3}."

    index = itertools.count()

    def send(a, b, size=262144, cut=False):
        k = next(index)
        event("send", f"job.{k:03d}", a, b, size)
        temp = Path("job.tmp")
        temp.write_text(json.dumps({"From": a, "To": b, "Size": size, "Cut": cut}))
        temp.rename(f"job.{k:03d}")
        return f"job.{k:03d}"

    def change(n, rules):
        nft(children[n].pid, "flush chain inet fault output\n" + rules)
        event("change", n, rules or "normal")

    try:
        for role in ("main", "spare"):
            Path("net." + role).touch()
            start(role)
            wait_for(lambda role=role: (Path(role) / "lighthouse.json").exists())
        for i in range(1, sites + 1):
            p = sp.Popen(["unshare", "-n", "sleep", "500"])
            routers[i] = p
            join_net(p)
            attach(os.getpid(), "outside", i, p.pid, "198.18.0." + str(i + 1))
            prefix = node_ip(3 * i)
            fabric(p.pid, "inside", prefix + "1")
            in_net(p.pid, "sysctl", "-q", "-w", "net.ipv4.ip_forward=1")
            trans = "masquerade" if i < 3 else "masquerade fully-random"
            if mapping != "mixed":
                trans = (
                    "masquerade" if mapping == "plain" else "masquerade fully-random"
                )
            incoming, outgoing = "", ""
            if static:
                for n in range(3 * i - 2, 3 * i + 1):
                    ext = "198.18.0." + str(n + 40)
                    private = prefix + str(10 + (n - 1) % 3)
                    in_net(p.pid, "ip", "addr", "add", ext + "/32", "dev", f"in{i}")
                    incoming += (
                        f"ip daddr {ext} meta l4proto udp counter dnat to {private}\n"
                    )
                    outgoing += f'oifname "in{i}" ip saddr {private} meta l4proto udp counter snat to {ext}\n'
            nft(
                p.pid,
                f"""table ip router {{
             chain inbound {{
              type nat hook prerouting priority dstnat; policy accept;
              {incoming}
             }}
             chain forward {{
              type filter hook forward priority filter; policy drop;
              ct state established,related counter accept
              ct status dnat counter accept
              iifname "inside" oifname "inside" counter accept
              iifname "inside" oifname "in{i}" counter accept
              counter drop
             }}
             chain translate {{
              type nat hook postrouting priority srcnat; policy accept;
              {outgoing}
              oifname "in{i}" counter {trans}
             }}
            }}""",
            )
            if drop_input:
                nft(
                    p.pid,
                    f"""add chain ip router local {{ type filter hook input priority filter; policy accept; }}
add rule ip router local iifname "in{i}" meta l4proto udp ct state new counter drop""",
                )
            if trace:
                # Only log UDP metadata at the lab gateway, never packet bodies.
                with (output / f"gateway-{i}.txt").open("w") as out:
                    monitors.append(
                        sp.Popen(
                            [
                                "nsenter",
                                "-t",
                                str(p.pid),
                                "-n",
                                "tcpdump",
                                "-Z",
                                "root",
                                "-p",
                                "-l",
                                "-nn",
                                "-tt",
                                "-q",
                                "-i",
                                "any",
                                "ip and udp and net 198.18.0.0/24",
                            ],
                            stdout=out,
                        )
                    )
            for n in range(3 * i - 2, 3 * i + 1):
                client = start(n)
                join_net(client)
                attach(
                    p.pid,
                    "inside",
                    10 + n,
                    client.pid,
                    prefix + str(10 + (n - 1) % 3),
                    prefix + "1",
                )
                nft(
                    client.pid,
                    "table inet fault {\nchain output { type filter hook output priority 0; policy accept; }\n}",
                )
                in_net(client.pid, "ping", "-c", "1", "-W", "2", "198.18.0.1")
                Path("net." + str(n)).touch()
            in_net(children[3 * i].pid, "ping", "-c", "1", "-W", "2", prefix + "10")
            event("local reachability verified", i)
        wait_for(
            lambda: all(
                Path("ready." + str(n)).exists() for n in range(1, 3 * sites + 1)
            )
        )
        if (routes and routes != "open") or continuity in ("peer", "pressure", "hold"):
            # Different sites can still reach site 3 and both lighthouses.
            # For random mapping leave all UDP destinations reachable.
            if mapping != "random":
                for site, other in ((1, 3), (2, 2)):
                    nft(routers[site].pid, f"insert rule ip router forward ip daddr 198.18.0.{other} meta l4proto udp counter drop")
                event("pair-filter", 1, 2)
        Path("begin").touch()
        event("start")
        if continuity:
            continuity_run(continuity, sites, routers, children, send, event, settle)
            return
        if routes:
            # Alternate execution order. Both policies run against the same
            # network, source, destination, payloads and external faults.
            time.sleep(15)
            for phase in range(5):
                if phase == 1:
                    in_net(routers[3].pid, "ip", "link", "set", "out17", "down")
                    event("disconnected", 7)
                if phase == 2:
                    time.sleep(14)
                if phase == 3:
                    in_net(routers[3].pid, "ip", "link", "set", "out17", "up")
                    event("reconnected", 7)
                    time.sleep(17)
                if phase == 4:
                    if routes != "open" and mapping != "random":
                        # Remove only the two temporary pair-filter rules.
                        for site, other in ((1, 3), (2, 2)):
                            lines = in_net(routers[site].pid, "nft", "-a", "list", "chain", "ip", "router", "forward")
                            handle, = [s.split("handle ")[-1] for s in lines.splitlines() if f"ip daddr 198.18.0.{other} " in s]
                            nft(routers[site].pid, "delete rule ip router forward handle " + handle.strip())
                        event("pair-filter-lifted")
                    time.sleep(16)
                event("phase", phase)
                Path("nextphase").write_text(str((seed + phase) % (3 if bounded else 2)))
                Path("nextphase").rename(f"phase.{phase}")
                wait_for(lambda: Path(f"done.{phase}").exists(), seconds=60)
            for n, p in routers.items():
                event("router", n, in_net(p.pid, "nft", "list", "table", "ip", "router").strip())
            event("end")
            return
        time.sleep(12)
        for a, b in edges:
            send(a, b)
        time.sleep(10)
        if probe:
            event("end")
            return
        # Loss exists outside the program, independently of routing decisions.
        change(
            5,
            "add rule inet fault output meta l4proto udp numgen random mod 100 < 35 counter drop",
        )
        change(7, "add rule inet fault output meta l4proto udp counter drop")
        time.sleep(4)
        for a, b in [(5, 2), (2, 5), (7, 4), (7, 1), (3, 2)]:
            send(a, b, 1048576)
        time.sleep(13)
        event("main lighthouse stopped")
        Path("stop.main").touch()
        children["main"].wait(timeout=8)
        send(4, 7, 1048576)
        send(2, 3)
        time.sleep(12)
        send(1, 7)
        for n in (5, 7):
            event(
                "counter",
                n,
                in_net(
                    children[n].pid, "nft", "list", "table", "inet", "fault"
                ).strip(),
            )
            change(n, "")
        time.sleep(9)
        # Cut a virtual cable, not the application. An unrelated branch stays up.
        Path("task.begin").touch()
        wait_for(lambda: Path("task.started").exists())
        event("task in progress")
        send(3, 6, 4194304, cut=True)
        wait_for(lambda: Path("checkpoint").exists())
        in_net(routers[2].pid, "ip", "link", "set", "out16", "down")
        event("cable-down", 6)
        Path("cut").touch()
        send(5, 6)
        send(7, 8)
        if roam:
            # Give the second LAN a different public egress while clients
            # retain their private IPs and their original sockets.
            router = routers[2].pid
            in_net(router, "ip", "link", "set", "in2", "down")
            in_net(router, "ip", "addr", "del", "198.18.0.3/24", "dev", "in2")
            in_net(router, "ip", "addr", "add", "198.18.0.88/24", "dev", "in2")
            in_net(router, "ip", "link", "set", "in2", "up")
            event("new-egress", 2, "198.18.0.88")
        time.sleep(cut_seconds)
        in_net(routers[2].pid, "ip", "link", "set", "out16", "up")
        event("cable-up", 6)
        time.sleep(5)
        send(3, 6)
        send(6, 5)
        time.sleep(retry_after - 5)
        event("manual retry allowed")
        Path("retry").touch()
        time.sleep(10)
        event("main lighthouse restart")
        Path("stop.main").unlink()
        start("main")
        time.sleep(8)
        for a, b in reversed(edges):
            send(b, a)
        time.sleep(45)
        for n, p in routers.items():
            event(
                "router",
                n,
                in_net(p.pid, "nft", "list", "table", "ip", "router").strip(),
            )
        if any(p.poll() is not None for p in children.values()):
            raise RuntimeError("a participant terminated unexpectedly")
        event("end")
    finally:
        for mon in monitors:
            if mon.poll() is None:
                mon.terminate()
            mon.wait()
        Path("stop").touch()
        for p in children.values():
            try:
                p.wait(timeout=5)
            except sp.TimeoutExpired:
                p.terminate()
                p.wait()
        for p in routers.values():
            p.terminate()
            p.wait()
        log.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--seed", type=int, default=1227)
    parser.add_argument("--roam", action="store_true")
    parser.add_argument("--bounded", action="store_true", help="include the short-route policy")
    parser.add_argument("--routes", choices=("open", "filtered"), help="paired route comparison on nine clients")
    parser.add_argument("--static", action="store_true", help="one-to-one UDP NAT")
    parser.add_argument("--sites", type=int, choices=(3, 4, 5, 6, 8, 12, 16), default=3)
    parser.add_argument("--unique", action="store_true")
    parser.add_argument(
        "--mapping", choices=("plain", "mixed", "random"), default="mixed"
    )
    parser.add_argument("--trace", action="store_true")
    parser.add_argument("--probe", action="store_true")
    parser.add_argument(
        "--drop-input",
        action="store_true",
        help="Drop unsolicited UDP destined for router itself before local conntrack confirmation",
    )
    parser.add_argument("--cut-seconds", choices=(3, 12, 24, 60), type=int, default=24)
    parser.add_argument("--retry-after", choices=(5, 25), type=int, default=5)
    parser.add_argument("--continuity", choices=("move","peer","strict","cycle","pressure","hold","upstream"))
    parser.add_argument("--settle", type=int, choices=(0,60), default=0)
    args = parser.parse_args()
    if args.continuity and (args.routes or args.roam or args.probe or args.static or not args.unique):
        parser.error("continuity uses unique dynamic LANs without other experiments")
    if args.bounded and not args.routes:
        parser.error("--bounded requires --routes")
    if args.routes and (args.sites != 3 or args.roam or args.probe or args.static):
        parser.error("route experiment requires three dynamic, stationary sites")
    if args.static and args.roam:
        parser.error("roaming needs a dynamic mapping")
    binary, out = args.binary.resolve(), args.output.resolve()
    with tempfile.TemporaryDirectory(dir="/tmp") as tmp, contextlib.chdir(tmp):
        os.environ.update(
            HOME=tmp, TMPDIR=tmp, PATH="/usr/sbin:/usr/bin:/bin", GOMAXPROCS="2"
        )
        experiment(
            binary,
            out,
            args.seed,
            args.static,
            args.cut_seconds,
            args.retry_after,
            unique=args.unique,
            mapping=args.mapping,
            trace=args.trace,
            probe=args.probe,
            drop_input=args.drop_input,
            sites=args.sites,
            roam=args.roam,
            routes=args.routes,
            bounded=args.bounded,
            continuity=args.continuity,
            settle=args.settle,
        )
