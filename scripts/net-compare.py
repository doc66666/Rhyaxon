"""Repeat the fixed 12/27 experiments in WSL, or recheck an archived run offline."""
import argparse
import ast
import csv
from pathlib import Path
import json
import os
import subprocess as sp
import sys
import statistics
import re
import runpy
import tempfile

HERE = Path(__file__).resolve().parent
CONTROL = dict(control=(2771, "mixed"), controlhard=(9255, "random"),
               retest=(2771, "mixed"), retesthard=(9255, "random"))
ROUTES = {}
for prefix, bound in (("route", False), ("short", True)):
    for i in range(1, 4):
        ROUTES[prefix + str(i)] = (2770+i, "plain", "filtered", bound)
for prefix, mapping, flag, base, seeds in (
    ("random", "random", "filtered", 1, [9255, 9256]),
    ("open", "plain", "open", 1, [9256, 9255]),
    ("strict", "random", "filtered", 3, [9255, 9256]),
    ("clear", "plain", "open", 3, [9256, 9255]),
):
    for i, seed in enumerate(seeds, base):
        ROUTES[prefix+str(i)] = (seed, mapping, flag, base == 3)


def run_lab(folder, binary, old):
    env = dict(os.environ, PATH="/usr/sbin:/usr/bin:/bin")
    folder.mkdir(parents=True, exist_ok=False)

    def lab(script, *args):
        cmd = ["unshare", "-Urn", "python3", HERE/script, *args]
        print(*cmd, flush=True)
        sp.run(cmd, check=True, env=env)

    for name, (seed, mapping) in CONTROL.items():
        lab("net-audit.py", old if name.startswith("control") else binary, folder/name,
            "--seed", str(seed), "--sites", "8", "--unique", "--mapping", mapping,
            "--drop-input", "--roam", "--cut-seconds", "24")
    for name, (seed, mapping, flag, bound) in ROUTES.items():
        lab("net-audit.py", binary, folder/name, "--seed", str(seed), "--sites", "3",
            "--unique", "--mapping", mapping, "--drop-input", "--routes", flag,
            *(["--bounded"] if bound else []))
    lab("net-path-lab.py", binary, folder/"handover1.log")
    lab("net-lease-lab.py", folder/"lease3.jsonl")
    for script in ("net-risk-replay.py", "net-multipath-replay.py"):
        sp.run([sys.executable, HERE/script, folder/"model"], check=True)


def write(path, rows):
    with path.open("w", newline="", encoding="utf8") as fd:
        writer = csv.DictWriter(fd, rows[0].keys(), lineterminator="\n")
        writer.writeheader()
        writer.writerows(rows)


def require(ok, *why):
    if not ok:
        raise ValueError(why)


def route_view(folder, out):
    samples = runpy.run_path(str(HERE/"net-route-report.py"))["records"]
    replay = {}
    for name in ROUTES:
        events = (folder/name/"events.log").read_text().splitlines()
        edges = ast.literal_eval(events[0].split(" paired ")[1])
        require(len(edges) == 15 and all(1 <= a < b <= 9 for a, b in edges), name)
        failed = {}
        for r in samples(folder/name/"1.log", "sample"):
            if r["ok"] == "false":
                path = [int(n) for n in r["path"][1:-1].split()]
                failed.setdefault(r["id"], []).append([path, r["us"]])
        replay[name] = dict(edges=edges, failed=failed, rows=[])
    with (out/"blocks.csv").open() as f:
        for row in csv.DictReader(f):
            run = replay[row["run"]]
            run["scene"] = row["scenario"]
            run["seed"] = int(row["seed"])
            ref = int(row["block"])
            fail = run["failed"].get(ref, [])
            require(len(fail) == int(row["retries"]), ref)
            run["rows"].append([
                int(row["phase"]), ref % 100 % 20, ref % 100 // 20, int(row["turn"]),
                [int(n) for n in row["path"].split("-")], int(row["lighthouse"]),
                int(row["peer_forwarded"]), int(row["elapsed_us"]), fail, ref,
            ])
    for entry in replay.values():
        del entry["failed"]
    view = (HERE/"net-route-view.html").read_text(encoding="utf8")
    page = view.replace("/*routes*/{}", json.dumps(replay, separators=(",", ":")))
    (out/"routes.html").write_text(page, encoding="utf8", newline="\n")


def validate(folder, out):
    if not __debug__:
        raise RuntimeError("run without -O, assertions required by file audit")
    out.mkdir(parents=True, exist_ok=True)

    def py(name, *args):
        return sp.check_output([sys.executable, HERE/name, *args], text=True)

    for name, (seed, mapping, flag, bound) in ROUTES.items():
        events = (folder/name/"events.log").read_text()
        for tag in (f" seed {seed} ", f" mapping {mapping} ", f" routes {flag}\n",
                    " disconnected 7\n", " reconnected 7\n"):
            require(tag in events, name, tag)
        require((" bounded True" in events) == bound, name, "arms")
        require((" pair-filter " in events) == (mapping == "plain" and flag == "filtered"), name, "filter")
    py("net-route-report.py", *(folder/k for k in ROUTES), "--out", out)
    route_view(folder, out)
    paths = [folder/name for name in CONTROL]
    verified = list(map(json.loads, py("net-audit-paths.py", *paths).splitlines()))
    phases = list(map(json.loads, py("net-audit-map.py", "--strict", "--html", out/"playback.html",
                                    *paths).splitlines()))
    for r in verified:
        name = r["run"]
        seed, mode = CONTROL[name]
        events = (folder/name/"events.log").read_text()
        require(f" seed {seed} " in events and f" mapping {mode} " in events and " cut_seconds 24 " in events, name)
        require(r["clients"] == 24 and r["files"] == 93 and r["one_task"] and
                r["cross_unmeasured_bytes"] == 0, name)
        with (folder/name/"transfer.csv").open() as fd:
            transfers = list(csv.DictReader(fd))
        cut, = [x for x in transfers if x["bytes"] == "4194304"]
        require(0 < int(cut["retry_offset"]) < 4194304 and not any(x["operator_retry"] for x in transfers), name)
        r["offset"] = cut["retry_offset"]
        r["file_ms"] = cut["elapsed_ms"]
        for phase in ("start", "cable-down", "cable-up"):
            entry, = [p for p in phases if p["run"] == name and p["phase"] == phase]
            require(entry["stable"] == 24, name, phase)
            r[phase+"_ms"] = entry["lag_ms"]
    write(out/"recovery.csv", verified)
    text = (folder/"handover1.log").read_text()
    require("\nPASS\n" in text and re.search(r"counter packets [1-9]", text), "QUIC run incomplete")
    allrows = [dict(re.findall(r"(\w+)=(\S+)", row)) for row in text.splitlines() if row.startswith("handover ")]
    rows = []
    for kind in ("reconnect", "switch", "warm", "unreachable"):
        group = [x for x in allrows if x["kind"] == kind]
        require(sorted(int(x["round"]) for x in group) == list(range(6)), kind)
        same = kind in ("switch", "unreachable")
        ip = "127.0.0.2" if kind == "unreachable" else "127.0.0.3"
        require(all(r["remote"] == ip and int(r["sessions"]) == (1 if same else 2) and
                    r["original"] == str(same).lower() and r["blocks"] == "8" for r in group), kind)
        rows.append(dict(kind=kind, n=len(group), sessions=group[0]["sessions"], original=same,
                         prep_us_median=statistics.median(int(x["prep_us"]) for x in group),
                         gap_us_median=statistics.median(int(x["gap_us"]) for x in group)))
    write(out/"handover.csv", rows)
    events = list(map(json.loads, (folder/"lease3.jsonl").read_text().splitlines()))
    leases = []
    for trial in range(12):
        group = [e for e in events if e["trial"] == trial]
        mode = ("granted", "denied", "upstream")[trial % 3]
        tests = [e for e in group if "stage" in e]
        require([x["stage"] for x in tests] == ["before", "during", "after"], trial)
        require([x["delivered"] for x in tests] == [False, mode == "granted", False], trial)
        require([x["result"] for x in group if "result" in x] == ([2] if mode == "denied" else [0, 0]), trial)
        if mode == "upstream":
            require("counter packets 3 " in group[-1]["upstream"], trial)
        leases.append(dict(trial=trial, mode=mode, **{x["stage"]: x["delivered"] for x in tests}))
    write(out/"lease.csv", leases)
    with tempfile.TemporaryDirectory() as tmp:
        py("net-risk-replay.py", tmp)
        py("net-multipath-replay.py", tmp)
        for name in ("risk", "lag", "schedule"):
            for suffix in (".csv", ".jsonl"):
                fn = name + suffix
                generated = (Path(tmp)/fn).read_bytes()
                require(generated == (folder/"model"/fn).read_bytes(), fn, "replay mismatch")
                if suffix == ".csv":
                    (out/fn).write_bytes(generated)
    print("PASS: 14 matched route trials, 4 recovery trials, 24 handovers, 12 MAP trials and three seeded models")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("logs", type=Path)
    parser.add_argument("report", type=Path)
    parser.add_argument("--run", type=Path, help="new Linux test binary, omit to analyze saved logs")
    parser.add_argument("--baseline", type=Path, help="Linux test binary built at 256553a")
    args = parser.parse_args()
    if args.run:
        if not args.baseline:
            parser.error("specify the matching --baseline")
        run_lab(args.logs, args.run.resolve(), args.baseline.resolve())
    validate(args.logs, args.report)
