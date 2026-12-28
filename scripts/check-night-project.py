"""Offline organizer check. Reads CSV data and optional exported summaries only."""

import argparse
import csv
import itertools
import sys
from collections import defaultdict
from decimal import Decimal, InvalidOperation, ROUND_HALF_UP
from pathlib import Path
from typing import NamedTuple


ROOT = Path(__file__).resolve().parents[1] / "lab/night/engineering"
FIELDS = ["link", "seq", "send_ms", "rtt_ms", "bytes", "path"]


class Probe(NamedTuple):
    link: str
    seq: int
    time: int
    rtt: int | None
    size: int
    path: str


def read_csv(filename):
    with filename.open(encoding="utf-8-sig", newline="") as f:
        for row in csv.reader(f):
            if row:
                yield [value.strip() for value in row]


def load(filename):
    rows = read_csv(filename)
    if next(rows, []) != FIELDS:
        raise ValueError("CSV 列名或顺序不符")
    rejected = duplicates = 0
    records = {}
    for row in rows:
        try:
            link, seq, when, rtt, size, path = row
            if not link or path not in {"direct", "relay"}:
                raise ValueError
            if any(not n.isascii() or not n.isdecimal() for n in (seq, when, rtt or "0", size)):
                raise ValueError
            p = Probe(link, int(seq), int(when), int(rtt) if rtt else None, int(size), path)
            if not p.seq or not p.size:
                raise ValueError
        except ValueError:
            rejected += 1
            continue
        key = p.link, p.seq
        if key in records:
            duplicates += 1
        else:
            records[key] = p
    return sorted(records.values(), key=lambda p: (p.time, p.link, p.seq)), rejected, duplicates


def ratio(n, d):
    return str((Decimal(n) / d).quantize(Decimal("0.01"), rounding=ROUND_HALF_UP))


def stats(rows, switches):
    times = sorted(p.rtt for p in rows if p.rtt is not None)
    n, ok = len(rows), len(times)
    return [
        n, ok, ratio((n - ok) * 100, n) if n else "",
        ratio(sum(times), ok) if ok else "",
        times[(95 * ok - 1) // 100] if ok else "",
        sum(p.size for p in rows if p.rtt is not None), switches,
    ]


def analyze(rows):
    groups = defaultdict(list)
    for p in rows:
        groups[p.link].append(p)
    summaries, outages = {}, []
    for link, probes in sorted(groups.items()):
        switches = sum(p.path != q.path for p, q in zip(probes, probes[1:]))
        summaries[link] = stats(probes, switches)
        # A success closes a run but is not itself counted as a timeout.
        start = 0
        for i, p in enumerate(probes + [None]):
            if p and p.rtt is None:
                continue
            if i - start >= 2:
                first = probes[start].time
                changed = len({q.path for q in probes[start:i+1]}) > 1
                outages.append([link, first, i - start, p.time if p else "未恢复",
                                p.time - first if p else "", "是" if changed else "否"])
            start = i + 1
    total = stats(rows, sum(v[-1] for v in summaries.values()))
    return summaries, total, outages


def replay(rows):
    last_second, previous = -1, {}
    for sec, group in itertools.groupby(rows, lambda p: p.time // 1000):
        if sec > last_second + 1:
            gap = last_second + 1
            yield [gap if gap == sec - 1 else f"{gap}..{sec-1}", 0, 0, "0.000", "无采样"]
        last_second = sec
        samples = list(group)
        paths = defaultdict(list)
        for p in samples:
            prior = previous.get(p.link)
            if not paths[p.link] and prior and prior != p.path:
                paths[p.link].append(prior)
            if not paths[p.link] or paths[p.link][-1] != p.path:
                paths[p.link].append(p.path)
            previous[p.link] = p.path
        ok = [p.size for p in samples if p.rtt is not None]
        states = " ".join(f"{k}={'→'.join(v)}" for k, v in sorted(paths.items()))
        yield [sec, len(samples), len(samples) - len(ok), f"{Decimal(sum(ok))/125:.3f}", states]


def compare(filename, summaries, total):
    rows = list(read_csv(filename))
    if len(rows) == len(summaries) + 2:
        rows.pop(0)  # optional header
    if len(rows) != len(summaries) + 1 or any(len(row) != 8 for row in rows):
        raise ValueError("请仅提供八列 CSV 汇总，含每条链路与最后一行全网汇总")
    if {row[0] for row in rows[:-1]} != set(summaries):
        raise ValueError("链路名与输入数据不一致")
    errors = []
    for i, row in enumerate(rows):
        expected = total if i == len(rows) - 1 else summaries[row[0]]
        for j, (actual, want) in enumerate(zip(row[1:], expected), 2):
            if j == 4:
                actual = actual.removesuffix("%")
            try:
                match = (actual == "") if want == "" else Decimal(actual) == Decimal(want)
            except InvalidOperation:
                match = False
            if not match:
                errors.append(f"{row[0]} 第 {j} 列，得到 {actual!r}，应为 {want!r}")
    if errors:
        raise ValueError("\n".join(errors))
    print("核算通过。请另核对清洗计数、逐秒回放和中断明细。")


def main():
    parser = argparse.ArgumentParser(description="独立核对教学记录，不执行模型交付的代码。")
    parser.add_argument("data", nargs="?", type=Path, default=ROOT / "public/replay.csv")
    parser.add_argument("--summary", type=Path, help="从交付中单独导出的八列 CSV 汇总")
    args = parser.parse_args()
    rows, rejected, duplicates = load(args.data)
    summaries, total, outages = analyze(rows)
    print(f"有效 {len(rows)}，无效 {rejected}，重复 {duplicates}")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    print("链路,发送,成功,丢包率%,平均RTT毫秒,P95毫秒,成功字节,切换")
    for name, values in summaries.items():
        writer.writerow([name, *values])
    writer.writerow(["全网", *total])
    print("\n秒,发送,超时,kbit/s,路径")
    writer.writerows(replay(rows))
    print("\n链路,中断开始毫秒,连续超时,恢复毫秒,持续毫秒,是否换路")
    writer.writerows(outages)
    if args.summary:
        compare(args.summary, summaries, total)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, csv.Error) as error:
        sys.exit(str(error))
