"""Seeded counterfactual models. No Rhyaxon sessions or measurements of real CPU time."""
import csv
from collections import Counter
import json
from pathlib import Path
import random
import sys


def cuts(n, edges):
    graph = [[] for _ in range(n)]
    for a, b in sorted(edges):
        graph[a].append(b)
        graph[b].append(a)
    entered, low, bridges, joints = {}, {}, [], set()

    def visit(v, parent):
        entered[v] = low[v] = len(entered)
        children = 0
        for w in graph[v]:
            if w == parent:
                continue
            if w in entered:
                low[v] = min(low[v], entered[w])
                continue
            children += 1
            visit(w, v)
            low[v] = min(low[v], low[w])
            if low[w] > entered[v]:
                bridges.append((v, w, entered[w], len(entered)))
            if parent is not None and low[w] >= entered[v]:
                joints.add(v)
        if parent is None and children > 1:
            joints.add(v)

    visit(0, None)
    if len(entered) != n:
        raise ValueError("initial graph must be connected")
    return bridges, joints, entered


def design(n, shape, rng):
    # Groups of twelve form local rings with one extra chord per node pair.
    edges = set()
    groups = n // 12
    for i in range(n):
        base = i // 12 * 12
        for d in (1, 6):
            edges.add(tuple(sorted((i, base + (i+d) % 12))))
    for j in range(1, groups):
        edges.add((0 if shape == "hub" else j*12-10, j*12))
    if shape == "ring":
        edges.add((0, n-10))
    # Only these pre-approved pairs may form a standby link, with no oracle
    # for the future failure or its impact. "local" has no cross-site trust.
    eligible = set()
    while len(eligible) < n * 2:
        a = rng.randrange(n)
        b = (a//12*12 + rng.randrange(12)) if shape == "local" else rng.randrange(n)
        edge = tuple(sorted((a, b)))
        if a != b and edge not in edges:
            eligible.add(edge)
    pool = sorted(eligible)
    rng.shuffle(pool)
    return sorted(edges), pool


def reserve(n, pool, analysis, budget, aware):
    bridges, joints, entered = analysis
    used = Counter()
    pairs = []
    covered = set()
    weights = [(end-start)*(n-end+start) for _, _, start, end in bridges]
    spans = {}
    for a, b in pool:
        spans[a, b] = {j for j, (_, _, start, end) in enumerate(bridges)
                       if (start <= entered[a] < end) != (start <= entered[b] < end)}

    def merit(edge):
        # Greedy protection of the largest still-exposed cuts, avoid using
        # articulation points as the endpoints of their own recovery paths.
        return (sum(weights[j] for j in spans[edge] - covered),
                -sum(v in joints for v in edge))

    for _ in range(budget):
        if not pool:
            break
        edge = max(pool, key=merit) if aware else pool[0]
        pairs.append(edge)
        covered.update(spans[edge])
        used.update(edge)
        pool = [(a, b) for a, b in pool if used[a] < 2 and used[b] < 2 and (a, b) != edge]
    return pairs


def heal(n, edges, lost, standby):
    # Optimistic upper bound: every surviving candidate can connect instantly.
    parent = list(range(n))

    def root(a):
        while a != parent[a]:
            parent[a] = parent[parent[a]]
            a = parent[a]
        return a

    added = []
    for source in (edges, standby):
        for a, b in source:
            if a in lost or b in lost:
                continue
            x, y = root(a), root(b)
            if x != y:
                parent[x] = y
                if source is standby:
                    added.append((a, b))
    sizes = Counter(root(i) for i in range(n) if i not in lost)
    total = n - len(lost)
    missing = (total**2 - sum(v*v for v in sizes.values()))//2
    return added, missing, len(sizes)


def topology(log):
    for n in (96, 384, 768):
        for shape in ("chain", "hub", "ring", "local"):
            for seed in range(510, 518):
                rng = random.Random(seed + n)
                edges, pool = design(n, shape, rng)
                analysis = cuts(n, edges)
                bridges, joints, _ = analysis
                budget = n // 48
                backups = {"none": [], "random": reserve(n, pool, analysis, budget, False),
                           "risk": reserve(n, pool, analysis, budget, True)}
                assert len(backups["random"]) == len(backups["risk"]) == budget
                faults = {"junction": [rng.choice(sorted(joints)) if joints else rng.randrange(n)],
                          "scatter": sorted(rng.sample(range(n), n // 24)),
                          "site": list(range(n//2, n//2+12))}
                print(json.dumps(dict(n=n, shape=shape, seed=seed, edges=edges, pool=pool,
                                      backups=backups, faults=faults)), file=log)
                for event, lost in faults.items():
                    for mode, standby in backups.items():
                        added, missing, parts = heal(n, edges, set(lost), standby)
                        assert not heal(n, edges, set(), standby)[0]
                        yield dict(n=n, shape=shape, seed=seed, event=event, mode=mode,
                                   active=len(edges), bridges=len(bridges), joints=len(joints),
                                   reserve=len(standby), added=len(added), parts=parts, missing=missing)


def suspicion(log):
    # Each sample is one independent heartbeat episode. The receiver knows
    # scheduler lag, never the ground truth or the next arrival time.
    for seed in range(510, 518):
        for scene in ("quiet", "local_load", "network_jitter", "combined"):
            rng = random.Random(seed)
            samples = []
            for i in range(1000):
                delay = rng.randint(20, 300)
                stall = rng.choice((0, 0, 0, 500, 1100, 1700))
                jitter = rng.choice((0, 0, 0, 0, 1000, 1600))
                lag = stall if scene in ("local_load", "combined") else 0
                wire = delay + (jitter if scene in ("network_jitter", "combined") else 0)
                measured = max(0, lag + rng.randint(-180, 180)) if lag else 0
                outage = i % 10 == 0
                samples.append([None if outage else lag+wire, measured])
            print(json.dumps(dict(seed=seed, scene=scene, samples=samples)), file=log)
            for mode in ("fixed", "aware", "long"):
                alarms = false = delay_sum = late = 0
                for arrival, lag in samples:
                    budget = 1100 + {"fixed": 0, "aware": min(1200, lag), "long": 1200}[mode]
                    if arrival is None:
                        alarms += 1
                        delay_sum += budget
                        late += budget > 2000
                    elif arrival > budget:
                        false += 1
                yield dict(seed=seed, scene=scene, mode=mode, healthy=len(samples)-alarms,
                           outages=alarms, false_suspicions=false, over_2s=late,
                           detection_ms_sum=delay_sum)


if __name__ == "__main__":
    assert cuts(3, [(0, 1), (1, 2), (0, 2)])[:2] == ([], set())
    assert cuts(3, [(0, 1), (1, 2)])[1] == {1}
    assert heal(3, [(0, 1), (1, 2)], {1}, [(0, 2)]) == ([(0, 2)], 0, 1)
    out = Path(sys.argv[1])
    out.mkdir(exist_ok=True, parents=True)
    for name, trial in (("risk", topology), ("lag", suspicion)):
        with (out / (name + ".jsonl")).open("w", newline="\n") as log:
            rows = list(trial(log))
        with (out / (name + ".csv")).open("w", newline="") as fd:
            writer = csv.DictWriter(fd, rows[0].keys(), lineterminator="\n")
            writer.writeheader()
            writer.writerows(rows)
