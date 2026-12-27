"""An empty Linux namespace, four loopback addresses and one unavailable path."""
import os
import subprocess
import sys
from pathlib import Path

binary, log = sys.argv[1:]
os.unshare(os.CLONE_NEWNET)
if len(subprocess.check_output(["ip", "-o", "link"]).splitlines()) != 1:
    raise RuntimeError("empty network required")
subprocess.run(["ip", "link", "set", "lo", "up"], check=True)
subprocess.run(["nft", "-f", "-"], check=True, text=True, input="""
table ip handover {
    chain out {
        type filter hook output priority filter; policy accept;
        ip saddr 127.0.0.4 udp dport != 0 counter drop
    }
}
""")
with Path(log).open("x") as out:
    p = subprocess.run([binary, "-test.run=^TestPathAudit$", "-test.v", "-test.timeout=60s"],
                       env=dict(os.environ, RHYAX_PATH_FIXTURE="yes"), stdout=out, stderr=subprocess.STDOUT)
    subprocess.run(["nft", "list", "table", "ip", "handover"], check=True, stdout=out)
    sys.exit(p.returncode)
