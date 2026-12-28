"""Build a self-contained Linux amd64 lighthouse distribution, no instance data."""
from pathlib import Path
import hashlib
import io
import os
import subprocess
import tarfile
import tempfile

root = Path(__file__).resolve().parents[1]
out = root / ".local/clients/linux-amd64"
out.mkdir(exist_ok=True, parents=True)
src = root / "deploy/lighthouse"
with tempfile.TemporaryDirectory() as tmp:
    exe = Path(tmp) / "lighthouse"
    subprocess.run(["go", "build", "-trimpath", "-ldflags=-s -w", "-o", exe, "./cmd/lighthouse"],
                   cwd=root, env=dict(os.environ, GOOS="linux", GOARCH="amd64", CGO_ENABLED="0"), check=True)
    items = {"lighthouse": exe.read_bytes()}
for name in ("install.sh", "lighthouse-admin", "rhyaxon-lighthouse.service", "README.md"):
    items[name] = (src / name).read_bytes().replace(b"\r\n", b"\n")
items["SHA256SUMS"] = "".join(f"{hashlib.sha256(body).hexdigest()}  {name}\n"
                              for name, body in items.items()).encode("ascii")
path = out / "rhyaxon-lighthouse-linux-amd64.tar.gz"
with tarfile.open(path, "w:gz") as archive:
    for name, body in items.items():
        entry = tarfile.TarInfo("rhyaxon-lighthouse/" + name)
        entry.mode = 0o755 if name in ("lighthouse", "install.sh", "lighthouse-admin") else 0o644
        entry.size = len(body)
        archive.addfile(entry, io.BytesIO(body))
print(path, hashlib.sha256(path.read_bytes()).hexdigest())
