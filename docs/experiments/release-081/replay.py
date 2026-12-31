"""Recompute the published UI and handoff evidence without launching a client."""
import json
import re
from pathlib import Path

root = Path(__file__).resolve().parent
topology = root / "topology"


def require(ok, detail):
    if not ok:
        raise ValueError(detail)


def read(path):
    return json.loads(path.read_text(encoding="utf-8"))


for stage in ("before", "after", "real-drop"):
    nodes = "ABC" if stage == "real-drop" else "ABCD"
    stats = [read(topology / stage / f"{node}-sample.json") for node in nodes]
    for node, sample in zip(nodes, stats):
        tag = (stage, node)
        require(sample["frames"] > 0 and sample["changes"], tag)
        require(all(c["status"][3] == "125%" for c in sample["changes"]), tag)
        if stage == "before":
            require(sample["remount"] > 0 and sample["missingFrames"] > 0, tag)
        else:
            for metric in ("remount", "missingFrames", "replacedCanvases"):
                require(sample[metric] == 0, (tag, metric))
            if stage == "after":
                require(sample["replacedEdges"] == 0, tag)
    print(stage, {k: sum(s[k] for s in stats) for k in ("frames", "remount", "missingFrames")})

phases = read(topology / "real-drop" / "phases.json")
require(len(phases) == 9, "expected three observations per observer")
for tag in "ABC":
    rows = [p for p in phases if p["tag"] == tag]
    require([p["phase"] for p in rows] == ["online", "offline", "restored"], tag)
    require([p["live"] for p in rows] == [3, 2, 3], tag)
    require(all(p["zoom"] == "125%" and p["selected"] == "晚照" for p in rows), tag)
    print(tag, "connected", [p["live"] for p in rows])

rings = (root / "results/rings.txt").read_text(encoding="utf-8")
handoffs = re.findall(r"workers=(\d+) calls=(\d+) confirmed=(\d+) phase=(\w+)", rings)
require(handoffs == [(str(n), str(2*n), str(2*n), "blocked") for n in (2, 3, 4)], handoffs)
print("swarm", handoffs)
