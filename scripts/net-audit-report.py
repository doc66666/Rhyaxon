"""Summarize the isolated net-audit.py experiment without consulting ICE."""

import argparse
import csv
import itertools
from pathlib import Path


def summarize(folder):
    events = (folder / "events.log").read_text().splitlines()
    sends = {}
    roles = {}
    for line in events:
        words = line.split()
        if len(words) < 2 or not words[0].isdigit():
            continue
        if words[1] == "send":
            _, _, key, a, b, size = words
            sends[key] = (a, b, int(size))
        elif words[1:] == ["main", "lighthouse", "stopped"]:
            roles["failover"] = int(words[0])
        else:
            roles[words[1]] = int(words[0])
    clients = max(int(n) for a, b, _ in sends.values() for n in (a, b))
    if len(sends) != 10 * (clients // 3) + 13 or "end" not in roles:
        raise ValueError(f"{folder}: incomplete network run")
    states = {}
    contradictions = []
    offers = {}
    results = {}
    retries = {}
    cursors = {}
    for node in range(1, clients + 1):
        lines = (folder / f"{node}.log").read_text().splitlines()
        if not lines or lines[-1] != "PASS":
            raise ValueError(f"client {node} did not shut down cleanly")
        for line in lines:
            words = line.split()
            if len(words) < 5 or not words[0].isdigit():
                continue
            ms, role, op, key = words[:4]
            if op == "peer":
                states.setdefault((role, key), []).append((int(ms), words[4]))
                if "online=false connected=true" in line:
                    contradictions.append((role, key, int(ms)))
            if op not in ("result", "offer", "operator-retry", "cursor"):
                continue
            a, b, size = sends[key]
            if role != (a if op == "offer" else b):
                raise ValueError(f"{folder}: wrong endpoint for {key}")
            if op == "cursor" and not line.endswith("offset=0"):
                cursors[key] = int(words[-1].split("=")[1])
            if op == "operator-retry":
                retries[key] = line.partition(" err=")[2]
            if op in ("result", "offer"):
                parts = dict(word.split("=", 1) for word in words[4:] if "=" in word)
                if int(parts["bytes"]) != size:
                    raise ValueError(f"{folder}: size mismatch for {key}")
                target = offers if op == "offer" else results
                if key in target:
                    raise ValueError(f"{folder}: duplicate {op} for {key}")
                target[key] = (
                    parts["sha"],
                    parts.get("elapsed_ms"),
                    line.partition(" err=")[2],
                )
    if sends.keys() != offers.keys() or sends.keys() != results.keys():
        raise ValueError(f"{folder}: missing file evidence")

    def route(a, b, ms):
        return next(
            (v for t, v in reversed(states.get((a, b), [])) if t <= ms), "unknown"
        )

    def at(ms):
        pairs = {tuple(sorted((a, b))) for a, b, _ in sends.values()}
        return sum(route(a, b, ms) == route(b, a, ms) == "direct" for a, b in pairs)

    failure = []
    with (folder / "transfer.csv").open("w", newline="", encoding="utf-8") as out:
        writer = csv.writer(out)
        writer.writerow(
            [
                "job",
                "from",
                "to",
                "bytes",
                "expected_sha256_prefix",
                "elapsed_ms",
                "initial",
                "operator_retry",
                "retry_offset",
            ]
        )
        for key, (a, b, size) in sends.items():
            sha, elapsed, err = results[key]
            if sha != offers[key][0] or not err:
                raise ValueError(f"{folder}: unmatched handoff {key}")
            if err != "<nil>":
                failure.append(key)
            writer.writerow(
                [key, a, b, size, sha, elapsed, err, retries.get(key), cursors.get(key)]
            )
    durations = []
    for a, b, ts in contradictions:
        end = next((t for t, _ in states[a, b] if t > ts), None)
        if end is not None:
            durations.append(end - ts)
    if "task" in roles:
        worker = (folder / "3.log").read_text()
        coordinator = (folder / "6.log").read_text()
        if (
            worker.count("worker completed calls=") != 1
            or "dispatch completed ok=true err=<nil>" not in coordinator
        ):
            raise ValueError("missing or repeated task")
    print(
        folder.name,
        "first",
        len(sends) - len(failure),
        "/",
        len(sends),
        "failures",
        failure,
        "retry",
        retries,
        "restart_offset",
        cursors,
        "direct_observations_at_11s",
        at(roles["start"] + 11000),
        "at_end",
        at(roles["end"] - 1000),
        "offline_connected_observations",
        len(contradictions),
        "max_ms_until_next_update",
        max(durations, default=None),
    )
    # Exclude both ends of any link with independent fault injection.
    stop = roles["failover"]
    gaps = []
    for (src, dst), history in sorted(states.items()):
        if {src, dst} & {"5", "7"}:
            continue
        for (_, before), (t, current) in itertools.pairwise(history):
            if (
                not stop <= t < stop + 12000
                or before != "relay"
                or current != "offline"
            ):
                continue
            back = next(
                (
                    s
                    for s, r in history
                    if t < s < stop + 12000 and r in ("relay", "direct")
                ),
                None,
            )
            gaps.append((src, dst, t - stop, back - t if back else None))
    print("  failover gaps (from, to, start_ms, duration_ms)", gaps)
    for a in ("3", "5", "9"):
        edge = states.get(("6", a), [])
        bad = next(
            (
                t
                for t, r in edge
                if roles["cable-down"] <= t < roles["cable-up"]
                and r in ("offline", "unknown", "stale")
            ),
            None,
        )
        good = next(
            (t for t, r in edge if t >= roles["cable-up"] and r in ("direct", "relay")),
            None,
        )
        print(
            "  6->" + a,
            "offline_lag_ms",
            bad - roles["cable-down"] if bad else None,
            "online_lag_ms",
            good - roles["cable-up"] if bad and good else None,
        )


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("folders", nargs="+", type=Path)
    for folder in parser.parse_args().folders:
        summarize(folder)
