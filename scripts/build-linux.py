"""Build Linux CLI and desktop distributions. Run from the repository root."""
import argparse
import hashlib
import os
from pathlib import Path
import platform
import shutil
import subprocess as sp
import tarfile
import tempfile

VERSION = "0.8.1-1"
NODE = "24.12.0"
NODE_ARCHIVES = {
    "amd64": ("x64", "0312687a29c9503f8c17a7892e8e5e7c46e8971c14130d787b3e828187e3ffe7"),
    "arm64": ("arm64", "239dbdb99692cc6737acb28624608e887a831c23133a2932b907f7f9c2bea5bc"),
}
HOST = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine())
parser = argparse.ArgumentParser()
parser.add_argument("--arch", choices=NODE_ARCHIVES, default=HOST)
parser.add_argument("--cli-only", action="store_true")
parser.add_argument("--binary", type=Path, help="prebuilt Linux mesh,client executable")
parser.add_argument("--node-cache", type=Path, default=Path(".local/linux"))
parser.add_argument("--out", type=Path, default=Path(".local/linux/dist"))
args = parser.parse_args()
if args.arch != HOST and not args.cli_only:
    parser.error("Build the GTK window on its target architecture or pass --cli-only")
args.out.mkdir(parents=True, exist_ok=True)


def run(*command, **kwargs):
    sp.run(command, check=True, **kwargs)


def node_tools(folder):
    arch, digest = NODE_ARCHIVES[args.arch]
    file = args.node_cache / f"node-linux-{arch}-{NODE}.tgz"
    if not file.exists():
        args.node_cache.mkdir(exist_ok=True, parents=True)
        run("npm", "pack", "--ignore-scripts", "--pack-destination", args.node_cache,
            f"node-linux-{arch}@{NODE}")
    if hashlib.sha256(file.read_bytes()).hexdigest() != digest:
        raise ValueError("Node archive checksum mismatch")
    folder.mkdir()
    with tarfile.open(file) as pkg:
        for path in ("bin/node", "LICENSE"):
            with pkg.extractfile("package/"+path) as src, (folder/Path(path).name).open("wb") as dst:
                shutil.copyfileobj(src, dst)
    (folder/"node").chmod(0o755)
    (folder/"SOURCE").write_text(f"node-linux-{arch}@{NODE}\nsha256 {digest}\n")


def metadata(info):
    info.uid = info.gid = 0
    info.uname = info.gname = "root"
    info.mtime = int(os.environ.get("SOURCE_DATE_EPOCH", info.mtime))
    return info


def package(work, desktop):
    variant = "desktop" if desktop else "cli"
    other = "cli" if desktop else "desktop"
    name = f"rhyaxon-{variant}"
    stem = f"{name}_{VERSION}_{args.arch}"
    root = work / name
    app = root / "usr/lib/rhyaxon"
    app.mkdir(parents=True)
    shutil.copyfile(work/"rhyaxon", app/"rhyaxon")
    (app/"rhyaxon").chmod(0o755)
    shutil.copytree(work/"tools", app/"tools")
    shutil.copyfile("docs/linux.md", app/"README.md")
    bindir = root / "usr/bin"
    bindir.mkdir()
    (bindir/"rhyaxon").symlink_to("../lib/rhyaxon/rhyaxon")
    systemd = root / "usr/lib/systemd/user"
    systemd.mkdir(parents=True)
    shutil.copyfile("desktop/linux/rhyaxon.service", systemd/"rhyaxon.service")
    deps = "git, ca-certificates, bubblewrap (>= 0.8), libc6 (>= 2.28), libstdc++6, libgcc-s1"
    if desktop:
        deps += ", libgtk-3-0 (>= 3.24), libwebkit2gtk-4.1-0 (>= 2.40), libglib2.0-bin, libc6 (>= 2.34), xdg-utils"
        flags = sp.check_output(["pkg-config","--cflags","--libs","webkit2gtk-4.1"],text=True).split()
        run("cc", "-Wall", "-Werror", "-O2", "-o", app/"rhyaxon-window", "desktop/linux/window.c", *flags)
        desk = root / "usr/share/applications"
        desk.mkdir(parents=True)
        shutil.copyfile("desktop/linux/rhyaxon.desktop", desk/"rhyaxon.desktop")
        icons = root / "usr/share/icons/hicolor/scalable/apps"
        icons.mkdir(parents=True)
        mark = Path("assets/beacons.svg").read_text().replace("#0B2A59","#ffffff")
        (icons/"rhyaxon.svg").write_text(
            '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 400">'
            '<rect width="400" height="400" fill="#101113" rx="92"/>'
            '<g transform="translate(36 71)">'+mark+'</g></svg>')
    with tarfile.open(args.out/(stem+".tar.gz"), "w:gz", compresslevel=4) as archive:
        archive.add(app, arcname=stem, filter=metadata)
    control = root/"DEBIAN"
    control.mkdir()
    (control/"control").write_text(
        f"Package: {name}\nVersion: {VERSION}\nArchitecture: {args.arch}\n"
        "Maintainer: Rhyaxon Team <doc66666@users.noreply.github.com>\n"
        "Section: utils\nPriority: optional\n"
        f"Depends: {deps}\n"
        + ("Recommends: chromium | google-chrome-stable | chromium-browser\n" if desktop else "Suggests: chromium | google-chrome-stable | chromium-browser\n")
        + f"Provides: rhyaxon\nConflicts: rhyaxon-{other}\nReplaces: rhyaxon-{other}\n"
        f"Description: Rhyaxon {variant} client for Linux\n"
        " Per-user agent runtime, terminal console and private device networking.\n")
    run("dpkg-deb", "-Zgzip", "-z4", "--root-owner-group", "--build", root, args.out/(stem+".deb"))


with tempfile.TemporaryDirectory() as tmp:
    work = Path(tmp)
    if args.binary:
        shutil.copyfile(args.binary, work/"rhyaxon")
    else:
        run("npm", "run", "build")
        run("go", "build", "-trimpath", "-tags=mesh,client", "-ldflags=-s -w", "-o", work/"rhyaxon",
            "./cmd/rhyax", env=dict(os.environ, GOOS="linux", GOARCH=args.arch, CGO_ENABLED="0"))
    header = (work/"rhyaxon").read_bytes()[:20]
    if header[:6] != b"\x7fELF\x02\x01" or int.from_bytes(header[18:], "little") != {"amd64":62,"arm64":183}[args.arch]:
        parser.error("Expected a Linux executable for " + args.arch)
    if args.arch == HOST:
        (work/"rhyaxon").chmod(0o755)
        if sp.check_output([work/"rhyaxon","--version"],text=True).strip() != "rhyaxon " + VERSION:
            parser.error("Linux client version differs from package version")
    node_tools(work/"tools")
    package(work, False)
    if not args.cli_only:
        package(work, True)
