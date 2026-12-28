"""Reconcile per-block sender, forwarding and receiver logs. Never assume the route."""
import argparse
from collections import Counter, defaultdict
import csv
import hashlib
import math
from pathlib import Path
import re
from statistics import median

MODES = ["current", "peer", "bounded"]


def check(value, *detail):
    if not value:
        raise ValueError(detail)


def records(path, kind):
    for line in path.read_text().splitlines():
        if " " + kind + " " in line:
            attrs = re.findall(r"(\w+)=(\[[0-9 ]+\]|\S+)", line)
            yield {k: int(v) if v.isdecimal() and k != "sha" else v for k, v in attrs}


def reconcile(folder):
    events = (folder / "events.log").read_text()
    check(events.rstrip().endswith(" end"), folder, "not finished")
    seed = int(re.search(r"seed (\d+)", events)[1])
    scenario = ("filtered" if " pair-filter " in events else
                "random" if " mapping random " in events else "open")
    modes = 3 if " bounded True" in events else 2
    expected = {p * 100 + m * 20 + k for p in range(5) for m in range(modes) for k in range(12)}
    sends, commits, hops = defaultdict(list), defaultdict(list), defaultdict(list)
    for i in range(1, 10):
        log = folder / f"{i}.log"
        check(log.read_text().rstrip().endswith("\nPASS"), log, "node did not pass")
        for r in records(log, "hop"):
            hops[r["id"]].append((i, r))
    for r in records(folder / "4.log", "commit"):
        commits[r["id"]].append(r)
    for r in records(folder / "1.log", "sample"):
        sends[r["id"]].append(r)
    check(expected == set(commits) == set(sends) == set(hops), folder, "ID coverage")
    for ref in sorted(expected):
        p, tail = divmod(ref, 100)
        m, k = divmod(tail, 20)
        size = 768 if k < 4 else 32768
        digest = hashlib.sha256(bytes((j*17+p*31+k) % 256 for j in range(size))).hexdigest()
        attempts = sends[ref]
        final = attempts[-1]
        trace = (folder.name, ref)
        check(len(attempts) <= 3 and final["ok"] == "true", trace, "unconfirmed")
        for j, r in enumerate(attempts):
            check((r["phase"], r["mode"], r["size"], r["sha"], r["try"]) ==
                  (p, m, size, digest, j), trace, "attempt mismatch")
            check((r["turn"] + seed + p) % modes == m, trace, "wrong order")
            check((r["ok"] == "true") == (j == len(attempts)-1), trace, "unexpected retry")
        check(sum(c["duplicate"] == "false" for c in commits[ref]) == 1 and
              all(c["sha"] == digest and c["bytes"] == size for c in commits[ref]), trace, "commit")
        path = [int(i) for i in final["path"][1:-1].split()]
        via = final["relay"] == "true"
        check(path[0] == 1 and path[-1] == 4 and len(set(path)) == len(path) <= 5, trace)
        check(not via or len(path) == 2, trace, "nested relay")
        check(m != 0 or len(path) == 2, trace)
        check(m != 2 or len(path) <= (2 if size == 768 else 3), trace)
        good = Counter((a, h["to"], h["relay"]) for a, h in hops[ref] if h["ok"] == "true")
        check(all(good[(a, b, final["relay"])] for a, b in zip(path, path[1:])), trace, "missing hop")
        check(all(h["bytes"] == size+28 for _, h in hops[ref]), trace, "sealed length")
        yield dict(run=folder.name, seed=seed, scenario=scenario, arms=modes, phase=p,
                   policy=MODES[m], turn=final["turn"], block=ref, path="-".join(map(str, path)),
                   payload=size, lighthouse=size if via else 0,
                   peer_forwarded=size*(len(path)-2), retries=len(attempts)-1,
                   duplicate_receipts=len(commits[ref])-1, elapsed_us=final["us"],
                   sealed_hop_attempt_bytes=sum(h["bytes"] for _, h in hops[ref]))


def aggregate(rows, keys):
    groups = defaultdict(list)
    for r in rows:
        groups[tuple(r[k] for k in keys)].append(r)
    for name, group in sorted(groups.items()):
        times = sorted(r["elapsed_us"] for r in group)
        yield dict(zip(keys, name), n=len(group),
                   **{k: sum(r[k] for r in group) for k in (
                       "payload", "lighthouse", "peer_forwarded", "sealed_hop_attempt_bytes",
                       "retries", "duplicate_receipts")},
                   p50_us=median(times), p95_us=times[math.ceil(.95*len(times))-1], max_us=max(times))


def save(path, rows):
    rows = list(rows)
    with path.open("w", newline="", encoding="utf8") as f:
        writer = csv.DictWriter(f, rows[0].keys(), lineterminator="\n")
        writer.writeheader()
        writer.writerows(rows)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("folders", nargs="+", type=Path)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    args.out.mkdir(exist_ok=True, parents=True)
    blocks = [r for path in sorted(args.folders) for r in reconcile(path)]
    save(args.out / "blocks.csv", blocks)
    save(args.out / "phases.csv", aggregate(blocks, ["run", "phase", "policy"]))
    save(args.out / "routes.csv", aggregate(blocks, ["arms", "scenario", "policy"]))
