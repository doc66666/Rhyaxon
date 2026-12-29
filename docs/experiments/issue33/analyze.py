"""Produce comparable metrics from net-audit.py stdout and the relay delay test."""
import ast
import csv
import json
from pathlib import Path
import re
import sys

root = Path(sys.argv[1])
dest = Path(sys.argv[2]) if len(sys.argv) > 2 and not sys.argv[2].startswith("--") else root
dest.mkdir(parents=True, exist_ok=True)

def read(path):
    b = path.read_bytes()
    return b.decode("utf-16" if b.startswith(b"\xff\xfe") else "utf-8-sig", errors="replace")

def save(name, rows):
    if not rows:
        return
    with (dest / (name + ".csv")).open("w", encoding="utf-8-sig", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=list(rows[0]))
        writer.writeheader()
        writer.writerows(rows)

def numbers(pattern, text):
    return [int(i) for i in re.findall(pattern, text)]

transitions = []


def measure(path):
    events = read(path / "events.log")
    seed = re.search(r"seed (\d+)", events)[1]
    start = int(re.search(r"(\d+) start\b", events)[1])
    focal = re.search(r"checkpoint (job.\d+) (\S+) (\d+)", events)
    job = focal[1]
    sent = {key: (int(a),int(b),int(size)) for key,a,b,size in
            re.findall(r"send (job\.\d+) (\d+) (\d+) (\d+)", events)}
    nodes = sorted([f for f in path.glob("*.log") if f.stem.isdigit()])
    n = len(nodes)
    paired = set(ast.literal_eval(events.splitlines()[0].split("paired ")[1]))
    matching_edges = 0
    logs = [read(f) for f in nodes]
    all_logs = "\n".join(logs)
    offers = {k:(int(b),s) for k,b,s in re.findall(r"offer (job\.\d+) bytes=(\d+) sha=(\w+)", all_logs)}
    results = [(k,int(b),s,int(ms)) for k,b,s,ms in re.findall(
        r"result (job\.\d+) bytes=(\d+) sha=(\w+) elapsed_ms=(\d+) err=<nil>", all_logs)]
    ok = {k for k,b,s,ms in results if offers.get(k)==(b,s) and k in sent and sent[k][2]==b}
    # Require the actual endpoints in the logs to agree with the send ledger.
    endpoints = all(
        (int(f.stem) == sent[k][0 if role == "offer" else 1])
        for f,log in zip(nodes, logs)
        for role,k in re.findall(r" (offer|result) (job\.\d+) bytes=", log)
    )
    full, direct, reconnect = [], set(), 0
    dials, checks, attempts, verified, peak, forwarded, moves = 0,0,0,0,0,0,0
    for f,log in zip(nodes,logs):
        frames = re.findall(r"(\d+) \d+ graph (\d+) (.*)",log)
        if frames and int(frames[-1][1])==n:
            observed = {tuple(sorted(map(int, item.split("-")))) for item in frames[-1][2].split(",") if item}
            matching_edges += observed == paired
            full.append(int(next(t for t,total,_ in frames if int(total)==n))-start)
        state = {}
        pending = {}
        fault = re.search(r"(\d+) (?:helper|cable)-down (\d+)", events)
        restore = re.search(r"(\d+) (?:helper|cable)-up (\d+)", events)
        for ts,peer,route,up in re.findall(r"(\d+) \d+ peer (\d+) (\S+) online=(\w+)",log):
            if state.get(peer) and up=="false":
                reconnect+=1
                item = dict(run=path.name, observer=f.stem, peer=peer, down_ms=int(ts),
                            restored_ms=None, duration_ms=None, affected_node=fault[2] if fault else None,
                            link_restored_ms=int(restore[1]) if restore else None)
                transitions.append(item)
                pending[peer] = item
            if up=="true" and peer in pending:
                item = pending.pop(peer)
                item.update(restored_ms=int(ts), duration_ms=int(ts)-item["down_ms"])
            state[peer]=up=="true"
            if route=="direct" and up=="true":
                direct.add(tuple(sorted([int(f.stem), int(peer)])))
        for k in ("dials","checks","ice_attempt","ice_verified"):
            v=max(numbers(k+r"=(\d+)", log),default=0)
            if k=="dials": dials+=v
            if k=="checks": checks+=v
            if k=="ice_attempt": attempts+=v
            if k=="ice_verified": verified+=v
        loads=[json.loads(i) for i in re.findall(r" load (\{.*\})",log)]
        peak=max([peak]+[l["peak"] for l in loads])
        forwarded+=max([0]+[l["bytes"] for l in loads])
        moves+=max([0]+[l["moved"] for l in loads])
    meters={k:int(a)+int(b) for k,a,b in re.findall(r"meter (\w+) (\d+) (\d+)",events)}
    task=sum(numbers(r"executions (\d+)",all_logs))
    receipt=("received "+job+" true" in events and
             all_logs.count("dispatch completed ok=true err=<nil>")==1)
    paths=re.findall(r"path "+re.escape(job)+r" direct=(\d+) relay=(\d+) replay=(\w+) peer=(\d+)",all_logs)
    t=next((ms for k,b,s,ms in results if k==job),None)
    progress=numbers(r"attempt "+re.escape(job)+r" offset=(\d+)",all_logs)
    transfer = bool(paths) and sum(int(paths[-1][i]) for i in (0,1,3)) == sent[job][2]
    good=(len(ok)==len(sent)==len(results)==len(offers)==n+7 and endpoints and transfer
          and len(paired)*3 == 5*n and set(range(1,n+1)) == {int(f.stem) for f in nodes}
          and task==1 and receipt and len(full)==matching_edges==n and all(
        "--- PASS: TestNetworkAuditNamespace" in text for text in logs))
    return dict(run=path.name,seed=seed,nodes=n,pass_all=good,verified_files=len(ok),
                sent_files=len(sent),verified_bytes=sum(sent[k][2] for k in ok),task_exec=task,
                task_receipt=receipt,paired_edges=len(paired),matching_edges=matching_edges,final_full=len(full),last_first_full_ms=max(full,default=-1),
                direct_pairs_ever=len(direct),dials=dials,checks=checks,down_events=reconnect,
                focal_initial=focal[2],focal_ms=t,focal_direct=int(paths[-1][0]) if paths else None,
                focal_relay=int(paths[-1][1]) if paths else None,focal_peer=int(paths[-1][3]) if paths else None,
                replay=paths[-1][2] if paths else None,resume_offset=max(progress,default=0),
                gateway_rx_tx=meters.get("end",0)-meters.get("start",0),peer_peak=peak,
                forwarded=forwarded,moves=moves,ice_attempts=attempts,ice_verified=verified,
                ice_timeouts=all_logs.count(" result=timeout quic="))

# The first nine directories are baselines. Keep the development runs
# separate from the final common build. Missing cases must fail the audit.
matrix = [
    ("before-move", "accepted12-move", 3301),
    ("before-peer", "accepted12-peer", 3302),
    ("before-strict", "accepted12-strict", 3303),
    ("old18-move", "accepted18-move", 3401),
    ("old18-peer", "accepted18-peer", 3402),
    ("old18-strict", "accepted18-strict", 3403),
    ("before-plain36", "accepted36-plain", 3501),
    ("before-silent36", "accepted36-silent", 3501),
    ("before-random", "accepted12-random", 3502),
]
extra = ["final-move", "final-peer", "final-strict", "new18-move", "new18-peer",
         "new18-strict", "final-plain36", "final-silent36", "recheck-silent36", "recheck-random"]
if "--paired-only" in sys.argv:
    extra = []
rows = []
for name in [pair[k] for k in (0,1) for pair in matrix] + extra:
    path = root/name
    if not re.search(r"\d+ end\b", read(path/"events.log")):
        raise ValueError("unfinished run " + name)
    rows.append(measure(path))
for i,(old,new,seed) in enumerate(matrix):
    def conditions(name):
        return [line.split(" ",1)[1] for line in read(root/name/"events.log").splitlines()[:3]]
    if conditions(old) != conditions(new) or int(rows[i]["seed"]) != seed:
        raise ValueError("different seed, pairing or fabric for " + old + " and " + new)
save("runs",rows)
save("transitions",transitions)
for r in rows:
    print(*(r[k] for k in ("run","pass_all","verified_files","final_full","direct_pairs_ever","focal_ms","focal_initial","peer_peak","ice_verified","down_events")))
summary=[]
for key in ("verified_files", "verified_bytes", "task_exec", "final_full", "paired_edges",
            "direct_pairs_ever", "down_events", "dials", "checks", "gateway_rx_tx",
            "forwarded", "moves", "ice_attempts", "ice_verified"):
    old=sum(r[key] for r in rows[:9])
    new=sum(r[key] for r in rows[9:18])
    summary.append(dict(metric=key,baseline=old,accepted=new,delta=new-old))
save("comparison",summary)
if "--paired-only" in sys.argv:
    sys.exit(int(any(not row["pass_all"] for row in rows)))
latency=[]
for ver in ("before","final"):
    f=root/(ver+"-latency.log")
    for i,match in enumerate(re.finditer(r"endRTT=50\+(\d+) ms op=(\w+) budget=(\d+) elapsed=(\d+) err=(.*?) route=(\w+) tier=(\w+)",read(f))):
        delay,op,budget,ms,err,route,tier=match.groups()
        latency.append(dict(version=ver,run=i//20+1,seq=i%20+1,end_rtt_ms=int(delay),op=op,
                            budget_ms=int(budget),elapsed_ms=int(ms),error=err,route=route,tier=tier))
    hot=[l for l in latency if l["version"]==ver and l["op"]!="probe" and l["end_rtt_ms"]>200]
    if len([r for r in latency if r["version"]==ver]) != 60 or len(hot)!=18:
        raise ValueError("incomplete delay experiment " + ver)
    if ver=="final" and any(r["error"]!="<nil>" or r["route"]=="offline" for r in hot):
        raise ValueError("delay regression")
    print(ver,"slow requests",len(hot),"fail",sum(r["error"]!="<nil>" for r in hot),
          "offline",sum(r["route"]=="offline" for r in hot))
save("latency",latency)
if any(not row["pass_all"] for row in rows):
    sys.exit(1)
