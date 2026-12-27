"""Synthetic ACK-clocked two-path scheduler. No QUIC stack, packet or wall-clock measurements."""
import csv
import heapq
import json
from pathlib import Path
import random
import sys

BLOCK = 8192
COUNT = 256
WINDOW = 24
# (serialization time per 8 KiB in us, round trip propagation time in us).
SIMILAR = ((3200, 25000), (3600, 30000))
SCENES = {"similar": SIMILAR, "asymmetric": ((3200, 25000), (21000, 120000)),
          "shared": SIMILAR, "break": SIMILAR}


def run(scenario, policy, seed, trace):
    rng = random.Random(seed)
    # Same deterministic jitter for each block/path in all arms. The
    # scheduler receives only the nominal service rate, RTT and ACKs.
    jitter = [[rng.randint(-2500, 2500) for _ in range(COUNT)] for _ in range(2)]
    links = SCENES[scenario]
    busy, predicted = [0, 0], [0, 0]
    events, retries, acked, used = [], [], set(), [0, 0]
    now = sent = failures = next_id = peak = prefix = 0
    blocked = set()
    while prefix < COUNT:
        while len(events) < WINDOW and (next_id < COUNT or retries):
            if retries:
                seq = heapq.heappop(retries)
            else:
                seq = next_id
                next_id += 1
            options = [p for p in range(2) if p not in blocked]
            if not options:
                raise RuntimeError("no simulated path")
            if policy == "primary":
                path = options[0]
            elif policy == "round_robin":
                path = options[sent % len(options)]
            else:
                path = min(options, key=lambda p: max(now, predicted[p]) + sum(links[p]))
            serial, rtt = links[path]
            predicted[path] = max(now, predicted[path]) + serial
            # The shared uplink is not disclosed to the scheduler.
            queue = 0 if scenario == "shared" else path
            busy[queue] = max(now, busy[queue]) + serial
            drop = scenario == "break" and path == 0 and 180000 <= now < 360000
            due = now + 200000 if drop else busy[queue] + rtt + jitter[path][seq]
            heapq.heappush(events, (due, seq, path, drop))
            trace.append([now, seq, path, due, int(drop)])
            sent += 1
            used[path] += 1
        now, seq, path, drop = heapq.heappop(events)
        if drop:
            # After an observed timeout retire the failed path for this job.
            blocked.add(path)
            heapq.heappush(retries, seq)
            failures += 1
        else:
            if seq in acked or seq < prefix:
                raise ValueError("duplicate acknowledgment")
            acked.add(seq)
            while prefix in acked:
                acked.remove(prefix)
                prefix += 1
            peak = max(peak, len(acked))
    assert not events and not retries and sent == COUNT + failures
    return dict(scenario=scenario, seed=seed, policy=policy, finish_us=now, retried=failures,
                primary_blocks=used[0], secondary_blocks=used[1], peak_ack_gap_blocks=peak)


def main(out):
    out.mkdir(parents=True, exist_ok=True)
    rows = []
    with (out/"schedule.jsonl").open("w", newline="\n") as log:
        for scenario in SCENES:
            for seed in range(510, 518):
                for policy in ("primary", "round_robin", "earliest"):
                    trace = []
                    row = run(scenario, policy, seed, trace)
                    rows.append(row)
                    print(json.dumps({**row, "trace": trace}, separators=(",", ":")), file=log)
    with (out/"schedule.csv").open("w", newline="") as f:
        writer = csv.DictWriter(f, rows[0].keys(), lineterminator="\n")
        writer.writeheader()
        writer.writerows(rows)


if __name__ == "__main__":
    main(Path(sys.argv[1]))
