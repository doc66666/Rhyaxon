"""Create private one-launch bundles for the selected cloud roles only."""
import argparse
import json
from pathlib import Path
import zipfile

RUN = """from pathlib import Path
import os
import platform
import subprocess
import sys

root=Path(__file__).resolve().parent
arch=platform.machine().lower()
exe={"x86_64":"natlab-x64","amd64":"natlab-x64","arm64":"natlab-arm64","aarch64":"natlab-arm64"}.get(arch)
if platform.system()!="Linux" or not exe:
    sys.exit("Needs Linux x86_64 or arm64 on the cloud computer")
program=root/exe
program.chmod(0o700)
sys.exit(subprocess.call([str(program)],cwd=root))
"""

def pack(root,out,bin_dir):
    roster=json.loads((root/"natlab.json").read_text(encoding="utf-8"))
    out.mkdir(parents=True,exist_ok=True)
    for role,name in (("G","Grok"),("D","Dot")):
        d=root/role
        if not d.is_dir():
            continue
        profile=json.loads((d/"trial.json").read_text(encoding="utf-8"))
        identity=json.loads((d/"identity.json").read_text(encoding="utf-8"))
        light=json.loads((d/"lighthouse.json").read_text(encoding="utf-8"))
        if not (profile["Role"]==role and profile["Until"]==roster["Until"]
                and identity["node"]==profile["Run"]+"/"+role and identity["publicKey"] in roster["Keys"]
                and light["access"]==roster["Access"]):
            raise ValueError("Not the expected isolated trial")
        dest=out/("Rhyaxon-"+name+".zip")
        with zipfile.ZipFile(dest,"x",zipfile.ZIP_DEFLATED) as z:
            for file in ("identity.json","peers.json","trial.json","lighthouse.json"):
                z.write(d/file,file)
            for file in ("natlab-x64","natlab-arm64"):
                z.write(bin_dir/file,file)
            z.writestr("run.py",RUN)
        with zipfile.ZipFile(dest) as z:
            if z.testzip() is not None: raise ValueError("Damaged archive")
        print(dest.name, dest.stat().st_size)

if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("trial",type=Path)
    parser.add_argument("output",type=Path)
    parser.add_argument("--bin-dir",type=Path,default=Path(".local"))
    args=parser.parse_args()
    pack(args.trial,args.output,args.bin_dir)
