"""Recompute the handover report from ordinal-only namespace logs. Standard library."""
import argparse
import ast
import csv
import json
import re
from collections import defaultdict
from pathlib import Path


def require(condition, *details):
    if not condition:
        raise ValueError(details)


def one(pattern, text):
    hits = re.findall(pattern, text, re.M)
    require(len(hits) == 1, pattern, hits[:3])
    return hits[0]


def files(folder, output):
    label = folder.name
    mode, seed, build = label.split("-")
    events = (folder / "events.log").read_text()
    pairs = ast.literal_eval(one(r"^\d+ seed \d+ .* paired (.+)$", events))
    expected = {(a, b) for i, j in pairs for a, b in ((i, j), (j, i))}
    n = max(a for a, _ in expected)
    meters = {phase: (int(rx), int(tx)) for phase, rx, tx in
              re.findall(r"^\d+ meter (\w+) (\d+) (\d+)$", events, re.M)}
    require(one(r"^\d+ continuity (\w+)$", events) == mode, label)
    focus, path, cp = one(r"^\d+ checkpoint (job\.\d+) (\w+) (\d+)$", events)
    resume = int(one(r"^(\d+) resume$", events))
    start = int(one(r"^(\d+) start$", events))
    fault_end = int(one(r"^(\d+) cable-up 6$", events)) if mode == "strict" else resume
    end_meter = int(one(r"^(\d+) meter end \d+ \d+$", events))
    check_at = int(one(r"^(\d+) meter start \d+ \d+$", events))
    logs = []
    attempts = defaultdict(list)
    loads = []
    for node in [*range(1, n+1), "main", "spare"]:
        log = (folder / f"{node}.log").read_text()
        require(log.strip().endswith("\nPASS") and "operator-retry" not in log and
                "FAIL" not in log and "panic:" not in log, label, node)
        if isinstance(node, str):
            continue
        logs.extend(line for line in log.splitlines() if any(k in line for k in (" offer ", " path ", " result ", " executions ", " dispatch ")))
        records = [json.loads(s) for s in re.findall(r"^\d+ \d+ load (.*)$", log, re.M)]
        graph = re.findall(r"^(\d+) \d+ graph (\d+) (.*)$", log, re.M)
        at_end = next(v for v in reversed(graph) if int(v[0]) <= end_meter)
        end_edges = {tuple(map(int,e.split("-"))) for e in at_end[2].split(",") if e}
        _, nodes, edges = graph[-1]
        observed = {tuple(map(int, e.split("-"))) for e in edges.split(",") if e}
        w = records[-1]
        loads.append(dict(run=label, node=node, moved=w["moved"], missed=w["missed"],
                          forwarded=w["bytes"], circuits=w["circuits"], busy=w["busy"],
                          peak=w["peak"], last_active=w.get("active", ""),
                          meter_nodes=int(at_end[1]), meter_missing=len(expected-end_edges),
                          meter_extra=len(end_edges-expected), final_nodes=int(nodes), missing=len(expected-observed),
                          extra=len(observed-expected),
                          peak_paths=max(map(int, re.findall(r"stats paths=(\d+)", log)))))
        for key, offset, transport, changes in re.findall(
                r"attempt (job\.\d+) offset=(\d+) path=(\w+) moves=(\d+)", log):
            attempts[key].append((int(offset), transport, int(changes)))
    output["nodes"].extend(loads)
    whole = "\n".join(logs)
    runs = int(one(r"^\d+ \d+ executions (\d+)$", whole))
    receipt = int(one(r"^(\d+) \d+ dispatch completed ok=true err=<nil>$", whole))
    require(runs == 1 and receipt >= resume, label, runs, receipt)
    jobs = re.findall(r"^(\d+) send (job\.\d+) (\d+) (\d+) (\d+)$", events, re.M)
    require(len(jobs) == whole.count(" result job.") == whole.count(" offer job."), label)
    critical = {}
    data = []
    for ts, key, src, dst, size in jobs:
        size = int(size)
        h = one(rf"^\d+ {src} offer {key} bytes={size} sha=(\w+)$", whole)
        stop, elapsed = one(rf"^(\d+) {dst} result {key} bytes={size} sha={h} elapsed_ms=(\d+) err=<nil>$", whole)
        direct, relay, peer = map(int, one(
            rf"^\d+ {dst} path {key} direct=(\d+) relay=(\d+) replay=false peer=(\d+)$", whole))
        a = attempts[key]
        offsets = [v[0] for v in a]
        require(direct + relay + peer == size and offsets and offsets[0] == 0, label, key)
        require(all(x < y <= size for x, y in zip(offsets, offsets[1:])), label, key, offsets)
        if len(a)==2 and a[0][1]=="peer" and a[1][1]=="relay":
            require(peer == offsets[1], label, key, "reopened at a different offset")
        if key == focus:
            require(a[0][1] == path and int(stop) >= resume, label, key)
        record = dict(run=label, job=key, sender=int(src), receiver=int(dst), size=size,
                      digest_prefix=h, start_ms=int(ts)-start, receipt_ms=int(stop)-start,
                      elapsed_ms=int(elapsed), direct=direct, lighthouse=relay, peer=peer,
                      paths=">".join(v[1] for v in a), offsets=">".join(map(str, offsets)),
                      client_switches=sum(v[2] for v in a), focus=int(key == focus))
        if key == focus:
            critical = record
        if int(ts) >= check_at:
            data.append(record)
        output["files"].append(record)
    rx, tx = (b-a for a, b in zip(meters["start"], meters["end"]))
    require(rx >= 0 and tx >= 0 and len(data) == 8, label, meters)
    summary = dict(run=label, mode=mode, seed=int(seed), variant=build, nodes=n, edges=len(pairs),
                   files=len(jobs), verified_bytes=sum(int(j[4]) for j in jobs),
                   task_runs=runs, task_ms=receipt-resume, task_after_link_ms=receipt-fault_end,
                   file_ms=critical["receipt_ms"]+start-resume,
                   file_after_link_ms=critical["receipt_ms"]+start-fault_end,
                   parallel_ms=data[4]["receipt_ms"]+start-resume,
                   checkpoint=int(cp), offsets=critical["offsets"], paths=critical["paths"],
                   reader_moves=critical["client_switches"], moves=sum(d["moved"] for d in loads),
                   missed=sum(d["missed"] for d in loads),
                   direct=sum(d["direct"] for d in data),
                   peer=sum(d["peer"] for d in data),
                   relay=sum(d["lighthouse"] for d in data),
                   hub_rx=rx, hub_tx=tx, hub_wire=rx+tx,
                   hub_pre=sum(meters["pre"])-sum(meters["start"]),
                   hub_post=sum(meters["end"])-sum(meters["restored"]),
                   forward=sum(d["forwarded"] for d in loads),
                   max_forward=max(d["forwarded"] for d in loads),
                   helpers=sum(d["circuits"] > 0 for d in loads),
                   peak=max(d["peak"] for d in loads), busy=sum(d["busy"] for d in loads),
                   meter_exact=sum(d["meter_nodes"] == n and not d["meter_missing"] and not d["meter_extra"] for d in loads),
                   exact=sum(d["final_nodes"] == n and not d["missing"] and not d["extra"] for d in loads),
                   peak_paths=max(d["peak_paths"] for d in loads))
    output["runs"].append(summary)


def report(root, dest, partial):
    data = defaultdict(list)
    for folder in sorted(root.iterdir()):
        if not (folder / "events.log").is_file():
            continue
        if partial and not (folder / "main.log").read_text().strip().endswith("\nPASS"):
            continue
        files(folder, data)
    groups = defaultdict(dict)
    workloads = defaultdict(list)
    for f in data["files"]:
        workloads[f["run"]].append(tuple(f[k] for k in ("sender","receiver","size","digest_prefix")))
    for r in data["runs"]:
        groups[(r["mode"],r["seed"])][r["variant"]] = r
    if not partial:
        expected = {(mode, seed) for mode in ("peer", "move", "strict") for seed in (341, 342, 343)}
        expected.update({("cycle", 344), ("pressure", 345), ("hold", 346), ("upstream", 344)})
        require(expected.issubset(groups), "missing groups", expected.difference(groups))
    for (mode, seed), versions in sorted(groups.items()):
        if "pilot" in versions:
            continue
        if not partial:
            needed = {"base","fixed"} if mode in ("cycle","pressure","hold","upstream") else {"base","new"}
            if mode=="hold":
                needed.update(["long","control"])
            if mode=="cycle":
                needed.add("retry")
            if mode=="peer":
                needed.add("fixed")
            require(needed == versions.keys(), mode, seed, versions.keys())
        if "base" not in versions:
            continue
        for k, v in versions.items():
            if k in ("base","control"):
                continue
            b = versions["control" if k == "long" else "base"]
            require(workloads[b["run"]] == workloads[v["run"]], v["run"], "mismatched jobs")
            data["pairs"].append(dict(mode=mode, seed=seed, variant=k, nodes=v["nodes"],
                base_wire=b["hub_wire"], candidate_wire=v["hub_wire"],
                wire_saved_pct=round(100*(1-v["hub_wire"]/b["hub_wire"]),3),
                base_payload=b["relay"], candidate_payload=v["relay"],
                peer=v["peer"], max_forward=v["max_forward"],
                file_delta_ms=v["file_ms"]-b["file_ms"],task_delta_ms=v["task_ms"]-b["task_ms"]))
    dest.mkdir(parents=True, exist_ok=True)
    for name, rows in data.items():
        with (dest / (name+".csv")).open("w", newline="", encoding="utf-8") as out:
            writer = csv.DictWriter(out, fieldnames=rows[0].keys(), lineterminator="\n")
            writer.writeheader()
            writer.writerows(rows)
    template = Path(__file__).with_name("net-continuity.html").read_text(encoding="utf8")
    for name in ("runs", "files"):
        safe = json.dumps(data[name], separators=(",", ":")).replace("<", r"\u003c")
        template = template.replace("__" + name.upper() + "__", safe)
    (dest / "replay.html").write_text(template, encoding="utf-8", newline="\n")
    print({name: len(rows) for name, rows in data.items()})


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=Path)
    parser.add_argument("dest", type=Path)
    parser.add_argument("--partial", action="store_true", help="during collection only")
    args = parser.parse_args()
    report(args.root, args.dest, args.partial)
