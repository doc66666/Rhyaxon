"""Reconcile independent send and receive evidence. No IPs or credentials in output."""
import argparse
from collections import Counter, defaultdict
import csv
from datetime import datetime
import itertools
import json
from pathlib import Path
import re
import time

PATHS = ("quic4", "quic6", "relay", "tcp")
NAMES = {"A":"笔记本", "S":"云服务器", "D":"Dot", "G":"Grok Bot"}


def reconcile(records, roles):
    batches = defaultdict(dict)
    modes = {}
    failures = Counter()
    ice = defaultdict(dict)
    invalid = set()
    seen = set()
    reached = set()
    waiting = Counter()
    port_checks = Counter()
    coordination = Counter()
    for record in records:
        batch = record.get("Batch", "")
        if not re.fullmatch("[A-Z2-7]{12}", batch):
            continue
        src, dst = record["Role"], record["Peer"]
        kind = record["Kind"]
        if src == "A" and kind in ("start-auto","start-relay","start-v4"):
            modes[batch] = kind[6:]
            batches[batch]
        if src not in set(roles) or dst not in set(roles) or src == dst:
            continue
        sig = json.dumps(record,sort_keys=True)
        if sig in seen:
            continue
        seen.add(sig)
        pair = "".join(sorted((src,dst)))
        if kind == "port-check" and dst == "S":
            port_checks[batch,pair,record.get("Comparison","unknown")] += 1
        if kind == "coordination-failed":
            coordination[batch,pair] += 1
        if kind == "failed":
            if (batch,src,dst) in reached:
                failures[batch,pair] += 1
            else:
                waiting[batch,pair] += 1
        if kind in ("sent","received","ice"):
            reached.add((batch,src,dst))
        if kind == "ice":
            data = record.get("ICE") or {}
            identity = data.get("round", "")
            if re.fullmatch("[A-Z2-7]{12}", identity):
                ice[batch,pair,identity][src] = data
        if kind not in ("sent","received"):
            continue
        digest = record.get("Hash","")
        if not re.fullmatch("[0-9a-f]{64}",digest):
            continue
        if kind == "received":
            src,dst = dst,src
        rows = batches[batch].setdefault((src,dst,digest), {})
        if kind in rows and rows[kind] != record:
            invalid.add((batch,src,dst,digest))
        rows[kind] = record
    for batch, group in batches.items():
        for a,b in itertools.combinations(sorted(roles),2):
            pair = a+b
            stats = Counter()
            for (src,dst,digest), rows in group.items():
                if {a,b}!={src,dst}:
                    continue
                tx,rx = rows.get("sent",{}),rows.get("received",{})
                path = tx.get("Path")
                if ((batch,src,dst,digest) in invalid or path not in PATHS or rx.get("Path")!=path
                        or tx.get("Bytes")!=196639 or rx.get("Bytes")!=196639):
                    stats["unmatched"] += 1
                    if (batch,src,dst,digest) not in invalid and not tx and rx.get("Path") in PATHS and rx.get("Bytes")==196639:
                        stats["receiver_only"] += 1
                    continue
                stats[path] += 1
                stats[src] += 1
                if path != "relay":
                    stats["direct_" + src] += 1
                stats["bytes"] += tx["Bytes"]
            rounds = [r for (bid,p,_),r in ice.items() if bid==batch and p==pair]
            both = [r for r in rounds if a in r and b in r]
            def no_inbound(r):
                checks = [e.get("main") or {} for e in r.values()]
                return all(c.get("state") == "timeout" and
                           sum(c.get(k,0) for k in ("Sent4","Sent6")) > 0 and
                           all(c.get(k) == 0 for k in ("Received4","Received6","responses"))
                           for c in checks)
            yield dict(batch=batch, mode=modes.get(batch,"unknown"), pair=pair,
                       forward=stats[a], reverse=stats[b], **{p:stats[p] for p in PATHS},
                       direct_forward=stats["direct_"+a], direct_reverse=stats["direct_"+b],
                       bytes=stats["bytes"], unmatched=stats["unmatched"], receiver_only=stats["receiver_only"],
                       before_contact=waiting[batch,pair], after_contact=failures[batch,pair], paired_ice=len(both),
                       both_selected=sum(all(e.get("main",{}).get("state")=="selected" for e in r.values()) for r in both),
                       both_authenticated=sum(all(e.get("quic")=="authenticated" for e in r.values()) for r in both),
                       coordination_failed=coordination[batch,pair], one_sided_ice=len(rounds)-len(both),
                       no_inbound=sum(map(no_inbound,both)),
                       learned_rounds=sum(any(e.get("main",{}).get("learned4") for e in r.values()) for r in both),
                       no_pair=sum(any(e.get("main",{}).get("state")=="no-pair" for e in r.values()) for r in both),
                       same_endpoint=port_checks[batch,pair,"same-endpoint"],
                       different_port=port_checks[batch,pair,"different-port"],
                       different_ip=port_checks[batch,pair,"different-ip"])


def dashboard(results, live):
    """Only render verified counts and fixed labels. No remote strings or scripts."""
    refresh = '<meta http-equiv="refresh" content="10">' if live else ""
    latest = results[-1]["batch"]
    rows = [r for r in results if r["batch"] == latest]
    verified = sum(min(r["forward"],r["reverse"])>0 for r in rows)
    views = []
    probes = []
    for r in rows:
        a,b = r["pair"]
        if min(r["direct_forward"],r["direct_reverse"]) > 0:
            status = "双向直传已验证"
        elif r["direct_forward"] + r["direct_reverse"]:
            status = "仅单向验证直传"
        elif r["relay"]:
            status = "仅验证了中继"
        else:
            status = "等待传输收据"
        if r["unmatched"]>r["receiver_only"]:
            status += " · 有缺失或冲突"
        elif r["receiver_only"]:
            status += " · 有单端记录"
        if not (r["bytes"] or r["paired_ice"] or r["unmatched"]):
            status = "尚无互通证据"
        views.append(f"""<tr><th>{NAMES[a]} ↔ {NAMES[b]}</th><td>{status}</td>
        <td>{r['forward']} / {r['reverse']}</td><td>{r['quic4']}</td><td>{r['quic6']}</td>
        <td>{r['tcp']}</td><td>{r['relay']}</td><td>{r['receiver_only']}</td><td>{r['both_authenticated']} / {r['paired_ice']}</td></tr>""")
        total = r["different_port"] + r["different_ip"] + r["same_endpoint"]
        change = f"{r['different_port'] + r['different_ip']} / {total}" if total else "—"
        probes.append(f"""<tr><th>{NAMES[a]} ↔ {NAMES[b]}</th>
        <td>{r['paired_ice']}</td><td>{r['learned_rounds']}</td><td>{r['no_pair']}</td><td>{r['no_inbound']}</td>
        <td>{r['one_sided_ice']}</td><td>{r['coordination_failed']}</td><td>{change}</td></tr>""")
    state = "自动更新中" if live else "停止更新"
    return f"""<!doctype html><html lang="zh-CN"><meta charset="utf-8">{refresh}
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>潮生 · 异网联测</title><style>
body{{background:#f6f7f6;color:#193934;margin:7vw auto;max-width:1050px;padding:20px;font:16px/1.7 system-ui,"Microsoft YaHei",sans-serif}}
article{{overflow:auto}}table{{width:100%;text-align:right;border-collapse:collapse;white-space:nowrap;font-variant-numeric:tabular-nums}}
th,td{{padding:15px 12px;border-bottom:1px solid #d4ddda}}th:first-child{{text-align:left}}
small,p{{color:#526864}}small{{letter-spacing:.05em}}h1{{font-weight:600}}thead{{font-size:14px}}
</style><small>潮生　/　异网联测　·　{latest}　·　{state}　{datetime.now():%m-%d %H:%M:%S}</small>
<h1>{verified} / {len(rows)} 组已有双向传输证据</h1>
<article><table><thead><tr><th>设备</th><th>验证结果</th><th>正向 / 反向</th>
<th>IPv4 直传</th><th>IPv6 直传</th><th>TCP 直传</th><th>中继</th><th>仅收端</th><th>双端认证 / ICE 轮次</th>
</tr></thead><tbody>{''.join(views)}</tbody></table></article>
<p>每份数据 196,639 字节。双方的路径、长度和摘要一致才计入。双向直传要求每个方向至少有一份直传文件。仅收端有记录的文件单独列出，未计入到达数。多个文件可能复用一条连接。</p>
<h2>直连探测</h2><article><table><thead><tr><th>设备</th><th>同轮记录</th><th>发现新出口</th><th>缺候选组合</th>
<th>双端发出未收到</th><th>仅单端记录</th><th>信令失败</th><th>出口变化 / 对照次数</th>
</tr></thead><tbody>{''.join(probes)}</tbody></table></article>
<p>同轮记录按双方 ICE 编号匹配。发现新出口统计通过本轮身份校验的新 IPv4 来源所在轮数。双端发出未收到表示双方都发过检查请求，均未记录到对方的请求或响应。仅凭这些计数无法判断丢包位置。</p>
<p>出口对照使用同一 UDP 套接字访问云服务器的两个端口，比较它们看到的公网地址和端口。横线表示没有可比较的观测。</p></html>"""


def read_records(paths, live=False):
    for p in paths:
        with p.open(encoding="utf-8") as f:
            for line in f:
                if live and not line.endswith("\n"):
                    break
                if line.strip():
                    yield json.loads(line)


def write_csv(path,results):
    temp=path.with_suffix(path.suffix+".tmp")
    with temp.open("w",encoding="utf-8",newline="") as f:
        w=csv.DictWriter(f,fieldnames=results[0])
        w.writeheader()
        w.writerows(results)
    temp.replace(path)


def main():
    ap=argparse.ArgumentParser()
    ap.add_argument("records",nargs="+",type=Path)
    ap.add_argument("--roles",default="ASGD")
    ap.add_argument("--csv",type=Path)
    ap.add_argument("--html",type=Path,help="write the latest controller batch to a local dashboard")
    ap.add_argument("--watch",action="store_true",help="refresh until controller exits or one day elapses")
    args=ap.parse_args()
    if len(args.roles)<2 or "A" not in args.roles or set(args.roles)-set("ASGD") or len(set(args.roles))!=len(args.roles):
        ap.error("choose distinct ASGD labels including A")
    deadline=time.monotonic()+24*60*60
    while True:
        rows=list(read_records(args.records,args.watch))
        results=list(reconcile(rows,args.roles))
        closed=next((r["Kind"]=="end" for r in reversed(rows)
                     if r["Role"]=="A" and (r["Kind"] in ("end","resume") or r["Kind"].startswith("start-"))),False)
        done=not args.watch or closed or time.monotonic()>=deadline
        if results and args.csv:
            try:
                write_csv(args.csv,results)
            except PermissionError:
                if done:
                    raise
        if results and args.html:
            args.html.write_text(dashboard(results,not done),encoding="utf-8")
        if done:
            break
        time.sleep(5)
    if not results:
        raise SystemExit("No valid batch. Include the controller's records.jsonl.")
    for r in results:
        print(r["batch"],r["mode"],r["pair"],
              "both directions" if min(r["forward"],r["reverse"])>0 and not r["unmatched"] else "INCOMPLETE",
              " ".join(f"{k}={r[k]}" for k in PATHS+("bytes","unmatched","receiver_only","before_contact","after_contact","paired_ice","both_authenticated")))
    if any(min(r["forward"],r["reverse"])==0 or r["unmatched"] for r in results):
        raise SystemExit(2)


if __name__=="__main__":
    main()
