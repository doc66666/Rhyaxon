"""Offline checks against recorded inputs and independent business calculations."""
from collections import Counter
from pathlib import Path
import json
import sys

ROOT = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).parent / "trials"


def expected():
    sales = {}
    for name, version, paid, count, price, discount in [
        ("X", 1, True, 5, 12, 3), ("Y", 1, True, 6, 9, 4),
        ("X", 2, True, 3, 12, 1), ("Z", 1, True, 2, 17, 2),
        ("Y", 2, False, 6, 9, 4), ("W", 1, True, 4, 7, 0),
    ]:
        if name not in sales or version > sales[name][0]:
            sales[name] = version, paid, count * price - discount
    amounts = {k: val for k, (_, paid, val) in sales.items() if paid}
    edges = ["PQ", "PR", "QS", "RS", "TU", "UT", "UV"]
    left = set("".join(edges))
    rounds = []
    while ready := sorted(left - {b for a, b in edges if a in left}):
        rounds.append(ready)
        left.difference_update(ready)
    reach = {n: {b for a, b in edges if a == n} for n in left}
    for mid in left:
        for n in left:
            if mid in reach[n]:
                reach[n].update(reach[mid])
    cycle = {n for n in left if n in reach[n]}
    north = 38 + sum(dict([("a", 7), ("b", 9), ("a", 7), ("c", -16)]).values()) - 8
    south = 27 + sum(dict([("d", -6), ("e", -3), ("d", -6)]).values()) + 8
    visits = set("00Ax 00Ay 00Ax 01Ax 01Bx 01Bx 02Cy".split())
    minutes = Counter("09:" + v[:2] for v in visits)
    paths = Counter("/" + v[3] for v in visits)
    eligible = 3 * (1440 - 30) + 2 * (1440 - 15)
    failures = 3 * 15 + 2 * 9
    pct = 100 * (eligible - failures) / eligible
    route = {"/old": "/tmp", "/tmp": "/blog", "/v1": "/old", "/x": "/y",
             "/y": "/x", "/z": "/y", "/ok": "/home", "/loop": "/loop"}
    redirects, rejected = {}, []
    for origin in route:
        seen = set()
        node = origin
        while node in route and node not in seen:
            seen.add(node)
            node = route[node]
        if node in seen:
            rejected.append(origin)
        else:
            redirects[origin] = node
    return [
        (dict(amounts=amounts, total=sum(amounts.values())),
         dict(rounds=rounds, cycle=sorted(cycle), blocked=sorted(left - cycle))),
        (dict(north=north, south=south, total=north+south, shortfall=max(30-south, 0)),
         dict(minutes=minutes, paths=paths, total=len(visits))),
        (dict(eligibleMinutes=eligible, failureMinutes=failures, availabilityPct=round(pct, 3), meets=pct >= 99.10),
         dict(redirects=redirects, rejected=sorted(rejected))),
    ]


def verify(run, case):
    def read(name):
        return (ROOT / run / name).read_text(encoding="utf-8-sig")

    data = [json.loads(line) for line in read("events.jsonl").splitlines()]
    def events(kind):
        return [x for x in data if x["event"] == kind]

    trial = json.loads(read("tasks.json"))
    labels = {x["id"]: x["label"] for x in events("station")}
    assert set(labels.values()) == set("ABCD")
    links = {(x["node"], x["to"], x["route"]) for x in events("link") if x["online"]}
    assert links == {(a, b, "direct" if "C" in (a, b) else "relay") for n in "BCD" for a, b in [("A", n), (n, "A")]}
    for x in events("pair-test") + events("final-pair"):
        assert not x["B_knows_C"] and not x["C_knows_B"]
    assert events("final-pair")[0]["tcp"] == 4
    assert [x["B_rtt_ms"] for x in events("latency")] == [230, 270]
    sinan, swarm = events("submit")
    chat = events("chat-submit")[0]
    reply = events("chat-answer")[0]
    assert sinan["ms"] <= chat["ms"] <= swarm["ms"] < reply["ms"]
    assert chat["load"]["Running"] > 0 and reply["sinan_active"]
    assert reply["answer"].strip() == trial["Expected"]
    messages = json.loads(read("chat.json"))
    question = next(m for m in messages if m["role"] == "user" and m["text"] == trial["Chat"])
    assert any(m.get("replyTo") == question["id"] and m["text"].strip() == trial["Expected"] for m in messages)
    if run == "r4":
        assert any(m["text"].startswith("蜂群 · ") for m in messages)
    nodes = {}
    for job, answer, key in zip((sinan, swarm), expected()[case], ("Plan", "Swarm")):
        kind = job["kind"]
        obj = json.loads(read(kind + ".json"))
        assert obj["phase"] == "completed" and obj["goal"] == trial[key] and obj["id"] == job["id"]
        assert json.loads(obj["answer"]) == answer, (run, obj["answer"], answer)
        nodes[kind] = {s["id"]: labels[s["node"]] for s in obj["steps"]}
    assignments = [
        {"整理": "A", "复核": "B", "交付": "C"},
        {"north_review": "B", "south_review": "C", "summary": "A"},
        {"东区审核": "A", "西区审核": "B", "合计复核": "C"},
    ]
    assert nodes["sinan"] == assignments[case]
    assert sorted(x["node"] for x in events("request") if x["original"] == trial["Plan"]) == list("ABC")
    assert nodes["swarm"]["1"] == trial["Entry"]
    samples = [x["snapshot"] for x in events("progress")]
    peaks = {k: max(s[4+i]["Running"] for s in samples) for i, k in enumerate("ABC")}
    queued = any(s[3].get("1") == "queued" for s in samples)
    if trial["Limit"]:
        assert queued and max(peaks.values()) <= trial["Limit"]
    if run == "r3":
        assert peaks["A"] >= 2
    responses = events("response")
    end = events("end")[0]
    assert len(responses) == len(events("request")) == end["calls"]
    assert all(x["status"] == 200 and x["finish"] == "completed" for x in responses)
    assert {x["node"] for x in responses} == set("ABC")
    return dict(run=run, limit=trial["Limit"], nodes=nodes, queued=queued, peaks=peaks,
                chat_ms=reply["latency_ms"], second_submit_ms=swarm["latency_ms"],
                both_done_ms=end["ms"]-sinan["ms"], calls=len(responses),
                **{k: sum(x.get(k) or 0 for x in responses) for k in ("input", "cached", "output")})


if __name__ == "__main__":
    if not __debug__:
        sys.exit("Run without -O to enable assertions.")
    results = [verify(run, case) for run, case in zip(["queue", "r2", "r3", "r4"], [0, 1, 2, 2])]
    def read_input(name):
        return json.loads((ROOT / name / "tasks.json").read_text(encoding="utf-8-sig"))
    assert dict(read_input("r3"), Limit=1) == read_input("r4")
    print(json.dumps(results, ensure_ascii=False, indent=2))
