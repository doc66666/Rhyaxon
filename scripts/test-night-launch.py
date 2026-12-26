"""Run against a common update ZIP on Windows. No live profile, model or mesh peers."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import zipfile
from http.server import BaseHTTPRequestHandler, HTTPServer


class Station(BaseHTTPRequestHandler):
    failure = True
    calls = []
    peers = []
    grants = []

    def log_message(self, *args):
        pass

    def reply(self, body, status=200):
        raw = body.encode() if isinstance(body, str) else json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "text/plain; charset=utf-8" if status == 400 else "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        self.reply({"/": '<button id="checkProject">', "/api/state": {"tasks": []},
                    "/api/flows": {"node": "test/cccccccc", "plans": [], "flows": []}}[self.path])

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        op = body["op"]
        if op=="allowProject":
            self.grants.append(body["peer"])
            self.reply(True)
            return
        self.calls.append(op)
        if op == "project.check":
            if self.failure:
                self.reply("工程沙箱不可用。Windows 拒绝创建隔离环境（AppContainer SID: 0x80070005）。\n", 400)
            else:
                self.reply(True)
            return
        self.reply({"desk.index": {"node": "test/cccccccc", "peers": self.peers},
                    "profile.review": {"draft":{"version":1},"resources": {"slots":2,"material": "night-campus-c.r1"}}}[op])


def test(path, root, port):
    with zipfile.ZipFile(path) as kit:
        assert set(kit.namelist()) == {"1-Campus.cmd","2-Classmates.cmd","3-Prepare.cmd",
                                      "Launch.ps1", "Start.ps1", "Local.ps1", "打开工作台.cmd",
                                      "Rhyaxon.cmd", "rhyaxon.exe", "SHA256SUMS.txt"}
        for line in kit.read("SHA256SUMS.txt").decode().splitlines():
            sha, name = line.split("  ", 1)
            assert hashlib.sha256(kit.read(name)).hexdigest() == sha
        for name in ("Launch.ps1", "Start.ps1", "Local.ps1"):
            assert kit.read(name).startswith(b"\xef\xbb\xbf")
        for name in ("Rhyaxon.cmd", "打开工作台.cmd"):
            assert b"-ExecutionPolicy Bypass -File" in kit.read(name)
        assert b"'-ExecutionPolicy','Bypass','-File'" in kit.read("Launch.ps1")
        kit.extractall(root)
    env = {k: v for k, v in os.environ.items() if not k.upper().startswith(("RHYAX", "OPENAI", "DEEPSEEK"))}
    env["LOCALAPPDATA"] = str(root)
    (root / "Lab").mkdir()
    (root / "Lab/role.txt").write_text("C")
    (root / "lighthouse.json").write_text("{}")
    ps = ["powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command"]
    setup = r"""
    $ErrorActionPreference='Stop'
    [Console]::OutputEncoding=[Text.Encoding]::UTF8
    if($PSVersionTable.PSVersion.Major -ne 5){throw 'need Windows PowerShell'}
    foreach($path in (Get-ChildItem *.ps1)) {
        $issues=$null
        [void][Management.Automation.Language.Parser]::ParseFile($path.FullName,[ref]$null,[ref]$issues)
        if($issues){throw ($issues|Out-String)}
    }
    function Stop-Process {Write-Host 'STOP_ATTEMPT'; throw 'stop blocked'}
    function Start-Process {Write-Host 'START_ATTEMPT'; throw 'start blocked'}
    function Read-Host {if($args -match '请选择'){return $env:CHOICE}; Write-Host 'EXTRA_PROMPT'; throw 'blocked'}
    """
    def launch(choice, mock=""):
        env["CHOICE"] = choice
        command = setup + "\n" + mock + "\n& .\\Launch.ps1 -NoBrowser -Port " + str(port)
        result = subprocess.run(ps + [command], cwd=root, env=env, timeout=15, capture_output=True)
        text = (result.stdout + result.stderr).decode("utf-8", errors="replace")
        assert all(flag not in text for flag in ["STOP_ATTEMPT", "EXTRA_PROMPT", "START_ATTEMPT"]), text
        return result.returncode, text

    code, text = launch("S")
    assert code and "AppContainer SID: 0x80070005" in text and "Node.js" not in text, text
    Station.failure = False
    code, text = launch("S")
    assert code == 0 and "沙箱启动成功" in text, text
    print("Windows PS5: script encoding, launcher, sandbox diagnostic and success OK")
    mocks = r"""
    function Get-NetTCPConnection { [pscustomobject]@{OwningProcess=123} }
    function Get-Process { [pscustomobject]@{Path=$exe;Handle=123; HasExited=$false} }
    function Get-CimInstance { [pscustomobject]@{ProcessId=123} }
    function Invoke-CimMethod { [pscustomobject]@{ReturnValue=0;Sid='different-user'} }
    """
    code, text = launch("M", mocks)
    assert code and "无法重启原客户端" in text, text
    assert set(Station.calls) == {"desk.index","profile.review","project.check"}, Station.calls
    print("Windows PS5: different owner rejected before credentials, no stop, launch or grant")
    (root/"Lab/campus").mkdir()
    (root/"Lab/campus/profile.json").write_text('{"material":"night-campus-c.r1"}')
    select = """function Read-Host {if($args -match '请选择'){return '3'};if($args -match '短码'){return 'a0000001'};throw 'blocked'}"""
    code, text = launch("3",select)
    assert code and "没有已配对" in text and not Station.grants, text
    Station.peers=[{"node":"test/one-a0000001"},{"node":"test/two-a0000001"}]
    code, text = launch("3",select)
    assert code and "唯一匹配" in text and not Station.grants, text
    Station.peers[1]={"node":"test/b0000002"}
    code, text = launch("3",select)
    assert code==0 and Station.grants==["test/one-a0000001"],text
    print("Windows PS5: active directory, absent, ambiguous and explicit recipient OK")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp, HTTPServer(("127.0.0.1", 0), Station) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            test(sys.argv[1], Path(tmp), server.server_port)
        finally:
            server.shutdown()
