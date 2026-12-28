"""Independent path and file evidence. Run on lab output folders (including --probe)."""

import json
import re
import sys
from collections import defaultdict
from pathlib import Path


def report(root):
    lines = (root / "events.log").read_text().splitlines()
    assert lines[-1].endswith(" end")
    sent = {}
    for line in lines:
        fields = line.split()
        if len(fields) < 2:
            continue
        if fields[1] == "send":
            _, _, job, a, b, n = fields
            sent[job] = (int(a), int(b), int(n))
    count = max(max(a, b) for a, b, _ in sent.values())
    states = defaultdict(list)
    paths = {}
    offers = {}
    received = {}
    task = []
    retries = []
    for node in range(1, count + 1):
        rows = (root / f"{node}.log").read_text().splitlines()
        assert rows[-1] == "PASS", (root, node)
        for line in rows:
            f = line.split()
            if len(f) < 4 or not f[0].isdigit():
                continue
            ms, n, op, key = f[:4]
            assert int(n) == node
            if op == "peer":
                states[node, int(key)].append((int(ms), f[4]))
            if op == "operator-retry":
                retries.append(key)
            if op in ("worker", "dispatch"):
                task.append(" ".join(f[2:]))
            if op not in ("path", "offer", "result"):
                continue
            a, b, size = sent[key]
            d = dict(s.split("=", 1) for s in f[4:] if "=" in s)
            if op == "path":
                assert node == b and d["replay"] == "false" and key not in paths
                paths[key] = int(d["direct"]), int(d["relay"])
                continue
            store = offers if op == "offer" else received
            assert node == (a if op == "offer" else b) and key not in store
            if op == "result":
                assert d["err"] == "<nil>", line
            assert size == int(d["bytes"])
            store[key] = d["sha"]
    assert sent.keys() == received.keys() and received == offers and not retries
    if any("task in progress" in x for x in lines):
        assert sorted(task) == [
            "dispatch completed ok=true err=<nil>",
            "worker completed calls=1",
        ], task
    edges = {(min(a, b), max(a, b)) for a, b, _ in sent.values()}
    cross = {(a, b) for a, b in edges if (a - 1) // 3 != (b - 1) // 3}

    def direct(t):
        def side(a, b):
            return next((v for ts, v in reversed(states[a, b]) if ts <= t), None)

        return sum(side(a, b) == side(b, a) == "direct" for a, b in cross)

    start = next(int(x.split()[0]) for x in lines if x.endswith(" start"))
    result = {
        "run": root.name,
        "clients": count,
        "files": len(sent),
        "one_task": bool(task),
        "cross": len(cross),
        "direct11": direct(start + 11000),
        "directEnd": direct(int(lines[-1].split()[0])),
    }
    if paths:
        assert paths.keys() == sent.keys()
        direct_bytes = relay_bytes = other_bytes = 0
        for key, (a, b, size) in sent.items():
            if (min(a, b), max(a, b)) not in cross:
                continue
            d, r = paths[key]
            assert d + r <= size
            direct_bytes += d
            relay_bytes += r
            other_bytes += size - d - r
        result.update(
            cross_direct_bytes=direct_bytes,
            cross_relay_bytes=relay_bytes,
            cross_unmeasured_bytes=other_bytes,
        )
    # Count large UDP datagrams seen leaving an isolated router towards
    # another router, excluding both lighthouses. A capture may be lossy.
    if (root / "gateway-1.txt").is_file():
        packets = 0
        for path in root.glob("gateway-*.txt"):
            for line in path.open():
                m = re.search(
                    r" in\d+\s+Out IP 198\.18\.0\.\d+\.\d+ > 198\.18\.0\.(\d+)\.\d+: UDP, length (\d+)",
                    line,
                )
                if m and int(m[1]) > 1 and int(m[2]) > 900:
                    packets += 1
        result.update(large_peer_udp_observed=packets)
    return result


for item in sys.argv[1:]:
    print(json.dumps(report(Path(item))))
