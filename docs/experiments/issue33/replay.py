"""Replay the nine matched namespace scenarios from a Linux shell."""
import argparse
from pathlib import Path
import subprocess
import sys

# label, site count, seed, fault, UDP mapping, discard unmatched router UDP
CASES = [
    ("12-move", 4, 3301, "move", "mixed", False),
    ("12-peer", 4, 3302, "peer", "mixed", False),
    ("12-strict", 4, 3303, "strict", "mixed", False),
    ("18-move", 6, 3401, "move", "mixed", False),
    ("18-peer", 6, 3402, "peer", "mixed", False),
    ("18-strict", 6, 3403, "strict", "mixed", False),
    ("36-plain", 12, 3501, "peer", "plain", False),
    ("36-silent", 12, 3501, "peer", "plain", True),
    ("12-random", 4, 3502, "strict", "random", True),
]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("destination", type=Path)
    parser.add_argument("--baseline", action="store_true")
    parser.add_argument("--case", choices=[case[0] for case in CASES])
    parser.add_argument("--print-only", action="store_true")
    args = parser.parse_args()
    audit = Path("scripts/net-audit.py")
    for label, sites, seed, mode, mapping, drop in CASES:
        if args.case and label != args.case:
            continue
        name = "accepted" + label
        if args.baseline:
            size, variant = label.split("-")
            name = ("old18-" if size == "18" else "before-") + variant
            if size == "36":
                name += size
        target = args.destination / name
        command = ["unshare", "-Urn", sys.executable, str(audit), str(args.binary),
                   str(target), "--seed", str(seed), "--sites", str(sites), "--unique",
                   "--continuity", mode, "--mapping", mapping]
        if drop:
            command.append("--drop-input")
        print(command, flush=True)
        if not args.print_only:
            args.destination.mkdir(parents=True, exist_ok=True)
            if target.exists():
                raise FileExistsError(target)
            subprocess.run(command, check=True)


if __name__ == "__main__":
    main()
