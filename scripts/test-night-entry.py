"""Exercise the actual double-click wrappers under a process-only Restricted policy.

Uses a fresh %LOCALAPPDATA%, loopback transports and no live join secret.
Pass the common update or add the small launcher update over a previous kit.
"""
import http.client
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time
import zipfile


def run(root, archives):
    for path in archives:
        with zipfile.ZipFile(path) as z:
            for name in z.namelist():
                if name.endswith((".cmd", ".ps1", ".exe")) and "/" not in name:
                    z.extract(name, root)
    for name in ("Rhyaxon.cmd", "打开工作台.cmd", "1-Campus.cmd", "2-Classmates.cmd", "3-Prepare.cmd"):
        data = (root/name).read_bytes()
        assert data.isascii() and b"-ExecutionPolicy Bypass" in data, name
    for name in ("Launch.ps1", "Start.ps1", "Local.ps1"):
        assert (root/name).read_bytes().startswith(b'\xef\xbb\xbf'), name

    # Leave both CMDs and Launch.ps1 untouched. Bind only loopback in this
    # temporary copy of Start.ps1, with no real server, peers, key or provider.
    file = root/"Start.ps1"
    start = file.read_text("utf-8-sig")
    lo = start.index("'-mesh-udp'")
    hi = start.index("'-mesh-lighthouse',$light", lo) + len("'-mesh-lighthouse',$light")
    file.write_text(start[:lo] + "'-mesh-listen','127.0.0.1:0'" + start[hi:], "utf-8-sig")
    (root/"lighthouse.json").write_text("{}")
    guides = root/"Lab"/"campus"
    guides.mkdir(parents=True)
    (root/"Lab"/"role.txt").write_text("C")
    (guides/"guides.json").write_text(json.dumps(dict(collection="night-campus-c",current="r1",guides={"r1":"course.md"})))
    (guides/"course.md").write_text("test only")
    (guides/"profile.json").write_text(json.dumps(dict(material="night-campus-c.r1",name="test",role="test",description="test",tags=["test"])))
    home = root/"user"
    home.mkdir()
    env={k:v for k,v in os.environ.items() if not k.upper().startswith(("RHYAX","OPENAI","DEEPSEEK","PSMODULEPATH"))}
    env.update(LOCALAPPDATA=str(home), APPDATA=str(home), HOME=str(home), USERPROFILE=str(home),
               PSExecutionPolicyPreference="Restricted", GIT_CONFIG_NOSYSTEM="1")
    policy = subprocess.check_output(["powershell.exe","-NoProfile","-Command","Get-ExecutionPolicy"], env=env)
    assert policy.strip()==b"Restricted", policy
    slot = home/"Rhyaxon/Tonight/Lab/C/campus"
    exe = slot/"Bin/rhyaxon.exe"
    with socket.socket() as sock:
        sock.bind(("127.0.0.1",0))
        port=sock.getsockname()[1]
    assert port != 47831

    def launch(entry, data=b"\r\n"):
        with (root/"result.txt").open("wb") as out:
            proc=subprocess.run(["cmd.exe","/d","/c",entry,"-NoBrowser","-Port",str(port)],
                                cwd=root,env=env,input=data,stdout=out,stderr=out,timeout=36,
                                creationflags=subprocess.CREATE_NO_WINDOW)
        text=(root/"result.txt").read_bytes()
        if proc.returncode or b"UnauthorizedAccess" in text:
            print(text.decode("gb18030",errors="replace")[-540:])
            if (slot/"Launch-error.log").exists():
                print((slot/"Launch-error.log").read_bytes()[-500:])
            raise AssertionError((entry,proc.returncode))
        if data!=b'X\r\n':
            assert f"127.0.0.1:{port}/".encode() in text, text[-240:]

    def page():
        conn=http.client.HTTPConnection("127.0.0.1",port,timeout=5)
        conn.request("GET","/")
        res=conn.getresponse()
        raw=res.read()
        conn.close()
        assert res.status==200 and b'id="join"' in raw, raw[:120]

    try:
        launch("打开工作台.cmd")
        page()
        print("PASS Restricted -> 打开工作台.cmd -> Launch.ps1 -> Start.ps1 -> HTTP 200",flush=True)
        launch("1-Campus.cmd")
        page()
        launch("Rhyaxon.cmd",b"X\r\n")
        launch("Rhyaxon.cmd")
        page()
        print("PASS reopen, menu X, menu Enter -> HTTP 200", flush=True)
        launch("Rhyaxon.cmd",b"X\r\n")
    finally:
        # Only the exact binary in the disposable profile can be a test child.
        env["TEST_EXE"]=str(exe)
        subprocess.run(["powershell.exe","-NoProfile","-Command",
            "Get-Process -Name rhyaxon -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $env:TEST_EXE } | Stop-Process"],
            env=env,cwd=root,timeout=10)
        time.sleep(.45)


if __name__=="__main__":
    with tempfile.TemporaryDirectory(prefix="潮生 联测 ") as tmp:
        run(Path(tmp),sys.argv[1:])
