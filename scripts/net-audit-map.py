"""Compare every directed edge with the network fixture, not a peer's report."""

import argparse
import ast
import json
from pathlib import Path


def report(folder, strict):
    events = (folder / "events.log").read_text().splitlines()
    edges = ast.literal_eval(events[0].split("paired ")[1])
    desired = {(a, b) for x, y in edges for a, b in ((x, y), (y, x))}
    clients = sorted({a for a, _ in desired})
    times = {}
    for line in events:
        f = line.split()
        if len(f) >= 2 and f[0].isdigit():
            times[f[1]] = int(f[0])
    first_fault = min((int(s.split()[0]) for s in events if " change " in s), default=times["end"])
    phases = [("start", first_fault)]
    if "cable-down" in times:
        phases = [
            ("start", first_fault),
            ("cable-down", times["cable-up"]),
            ("cable-up", times["end"]),
        ]
    views = {}
    for node in clients:
        views[node] = []
        lines = (folder / f"{node}.log").read_text().splitlines()
        if lines[-1] != "PASS":
            raise ValueError(f"unfinished station {node}")
        for line in lines:
            fields = line.split()
            if len(fields) < 4 or fields[2] != "graph":
                continue
            at, source, _, rows = fields[:4]
            pairs = [] if len(fields) == 4 else [
                tuple(map(int, pair.split("-"))) for pair in fields[4].split(",")
            ]
            if int(source) != node or len(set(pairs)) != len(pairs) or set(pairs) - desired:
                raise ValueError(f"unexpected edge or duplicate at {node}, {at}")
            views[node].append((int(at), int(rows), set(pairs)))
    failures = []
    for phase, end in phases:
        start = times[phase]
        delays, missing = [], []
        for node, snapshots in views.items():
            expected = desired
            if phase == "cable-down":
                expected = {p for p in desired if 6 not in p and node != 6}
            consecutive = 0
            tail = None
            for at, rows, pairs in snapshots:
                if not start <= at < end:
                    continue
                if pairs != expected or phase != "cable-down" and rows != len(clients):
                    consecutive = 0
                    continue
                if not consecutive:
                    tail = at
                consecutive += 1
            if consecutive >= 2:
                delays.append(tail - start)
            else:
                missing.append(node)
        print(json.dumps(dict(run=folder.name, phase=phase, nodes=len(views),
                              stable=len(delays), lag_ms=max(delays, default=None),
                              duration_ms=end - start, incomplete=missing)))
        if missing and (strict or end == times["end"]):
            failures.append((phase, missing))
    if failures:
        raise ValueError(f"incomplete snapshots {failures}")
    # Two bits per edge, in opposite directions. Keep only relative
    # timestamps and fixture ordinals in the portable offline replay.
    origin = times["start"]
    links = sorted(edges)
    bits = {pair: 1 << i for i, pair in enumerate(
        p for a, b in links for p in [(a, b), (b, a)]
    )}
    return {
        "edges": links,
        "fault": first_fault - origin,
        "down": times.get("cable-down", times["end"]) - origin,
        "up": times.get("cable-up", times["end"]) - origin,
        "end": times["end"] - origin,
        "samples": [
            [[at - origin, count, format(sum(bits[p] for p in pairs), "x")]
             for at, count, pairs in views[node]]
            for node in clients
        ],
    }



if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("logs", type=Path, nargs="+")
    parser.add_argument("--strict", action="store_true", help="require every phase to converge")
    parser.add_argument("--html", type=Path, help="save an offline timeline")
    args = parser.parse_args()
    runs = [report(folder, args.strict) for folder in args.logs]
    if args.html:
        page = Path(__file__).with_suffix(".html").read_text(encoding="utf8")
        args.html.write_text(page.replace("/*samples*/[]", json.dumps(runs, separators=(",", ":"))),
                             encoding="utf8", newline="\n")
