"""Exercise an extracted Windows desktop runtime on loopback without a user profile.

Run python scripts/desktop-mcp-eval.py PATH_TO_EXTRACTED_DESKTOP
where PATH_TO_EXTRACTED_DESKTOP contains rhyaxon-node.exe and Tools.
Only the Python standard library is needed on the test host.
"""
import argparse
import base64
from contextlib import contextmanager
import hashlib
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile
import threading
import time


NAME = "rhyaxon-offline-mcp"
PACKAGE = {"name": NAME, "version": "1.0.0", "bin": {NAME: "service.js"}}
MCP = {"kind": "mcp", "id": "fixture", "mode": "npm", "address": NAME + "@1.0.0"}
SKILL = {"kind": "skill", "id": "offline-review", "body": "# 离线复核\n请列出复核依据。"}
SERVER = b"""#!/usr/bin/env node
const lines = require("node:readline").createInterface({ input: process.stdin });
const tool = {name:"echo", description:"Echo local text",
              inputSchema:{type:"object", properties:{text:{type:"string"}}}};
lines.on("line", line => {
  const { id, method, params } = JSON.parse(line);
  if (id === undefined) return;
  const reply = {jsonrpc:"2.0", id};
  if (method === "initialize") {
    reply.result = {protocolVersion:params.protocolVersion, capabilities:{tools:{}},
                    serverInfo:{name:"offline", version:"1.0.0"}};
  } else if (method === "tools/list") reply.result = {tools:[tool]};
  else if (method === "tools/call")
    reply.result = {content:[{type:"text", text:params.arguments.text}]};
  else if (method === "ping") reply.result = {};
  else reply.error = {code:-32601, message:"Method not found"};
  console.log(JSON.stringify(reply));
});
"""


def check(ok, reason):
    if not ok:
        raise RuntimeError(reason)


def tarball():
    data = io.BytesIO()
    with tarfile.open(fileobj=data, mode="w:gz") as archive:
        for name, body in [("package.json", json.dumps(PACKAGE).encode()), ("service.js", SERVER)]:
            item = tarfile.TarInfo("package/" + name)
            item.size = len(body)
            archive.addfile(item, io.BytesIO(body))
    return data.getvalue()


@contextmanager
def registry():
    # A real npm install must request both metadata and the tarball. No proxy
    # request or path outside the fixture is forwarded.
    files, seen = {}, set()

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_GET(self):
            if self.path not in files:
                self.send_error(404)
                return
            seen.add(self.path)
            mime, data = files[self.path]
            self.send_response(200)
            self.send_header("Content-Type", mime)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        url = f"http://127.0.0.1:{server.server_port}"
        path, data = "/" + NAME + "/-/fixture.tgz", tarball()
        integrity = "sha512-" + base64.b64encode(hashlib.sha512(data).digest()).decode()
        version = dict(PACKAGE, dist={"tarball": url + path, "integrity": integrity})
        meta = {"name": NAME, "dist-tags": {"latest": "1.0.0"}, "versions": {"1.0.0": version}}
        files["/" + NAME] = "application/json", json.dumps(meta).encode()
        files[path] = "application/octet-stream", data
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield url
            check(seen == set(files), f"Expected fresh npm downloads, saw {seen}")
        finally:
            server.shutdown()
            thread.join()


def clean_env(app, home, url):
    tools, windows = app / "Tools", Path(os.environ["SystemRoot"])
    path = [tools / "git/cmd", tools / "node", tools / "go/bin", tools / "python",
            windows / "System32", windows]
    for folder in ["Workspace", "Roaming", "Local", "Temp"]:
        (home / folder).mkdir()
    (home / ".npmrc").write_text(f"registry={url}/\nupdate-notifier=false\n"
                                 "audit=false\nfund=false\nfetch-retries=0\n", encoding="ascii")
    # Do not inherit a provider key, npm token, user PATH, global proxy or
    # development runtime. Divert any unexpected npm traffic to our fixture.
    env = dict(SystemRoot=str(windows), WINDIR=str(windows), PATH=os.pathsep.join(map(str, path)),
               PATHEXT=".COM;.EXE;.BAT;.CMD", COMSPEC=str(windows / "System32/cmd.exe"),
               USERPROFILE=str(home), HOME=str(home), APPDATA=str(home / "Roaming"),
               LOCALAPPDATA=str(home / "Local"), TMP=str(home / "Temp"), TEMP=str(home / "Temp"),
               RHYAXON_WINDOW="1", HTTP_PROXY=url, HTTPS_PROXY=url, NO_PROXY="127.0.0.1")

    def run(*args):
        return subprocess.check_output(args, env=env, cwd=home, timeout=20,
                                       encoding="utf-8", creationflags=subprocess.CREATE_NO_WINDOW).strip()

    node, git = tools / "node/node.exe", tools / "git/cmd/git.exe"
    cli = tools / "node/node_modules/npm/bin/npm-cli.js"
    for required in [app / "rhyaxon-node.exe", node, cli, git]:
        check(required.is_file(), f"Missing packaged file: {required}")
    check(Path(run(node, "-p", "require('node:os').homedir()")) == home, "Node ignored isolated profile")
    check(run(node, cli, "config", "get", "registry") == url + "/", "npm ignored loopback registry")
    print("OK isolated tools:", run(node, "--version"), "npm", run(node, cli, "--version"),
          run(git, "--version"), flush=True)
    return env


@contextmanager
def station(app, home, env):
    args = [app / "rhyaxon-node.exe", "-state", home / "state.json", "-workspace", home / "Workspace",
            "-node", "auto", "-port", "0", "-mesh-listen", "127.0.0.1:0"]
    with subprocess.Popen(args, env=env, cwd=home, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          creationflags=subprocess.CREATE_NO_WINDOW) as proc:
        try:
            watchdog = threading.Timer(45, proc.kill)
            watchdog.start()
            try:
                ready = proc.stdout.readline().decode().strip()
            finally:
                watchdog.cancel()
            match = re.fullmatch(r"READY http://127\.0\.0\.1:(\d+)/", ready)
            check(match, "Station did not publish a loopback address")
            port = int(match.group(1))

            def post(op, spec=None, **params):
                route = "enroll" if op == "create" else "extensions" if spec else "station"
                body = {"mode": op} if route == "enroll" else {"op": op, **params}
                if spec:
                    body["spec"] = spec
                headers = {"Origin": f"http://127.0.0.1:{port}", "Sec-Fetch-Site": "same-origin",
                           "Content-Type": "application/json", "X-Rhyaxon-Settings": "extensions"}
                # The backend allows two minutes for npm plus 15s for discovery.
                conn = http.client.HTTPConnection("127.0.0.1", port, timeout=145 if op == "scan" else 35)
                try:
                    conn.request("POST", "/api/" + route, json.dumps(body), headers)
                    resp = conn.getresponse()
                    data = resp.read().decode()
                    check(resp.status == 200, f"{op}: HTTP {resp.status} {data}")
                    return json.loads(data)
                finally:
                    conn.close()

            yield post
        finally:
            proc.stdin.close()
            try:
                proc.wait(timeout=12)
            except subprocess.TimeoutExpired:
                proc.kill()
                raise
        check(proc.returncode == 0, f"Station exited {proc.returncode}")


def verify(post):
    skills = post("skills.list")["items"]
    item = next(s for s in skills if s["id"] == SKILL["id"])
    saved = post("edit", {"kind": "skill", "id": SKILL["id"], "version": item["version"]})
    check(not item["disabled"] and saved["body"] == SKILL["body"], "Skill missing or changed")
    deadline = time.monotonic() + 20
    while True:
        services = post("mcp.status") or []
        if any(s["id"] == MCP["id"] and s["mode"] == "npm" and s["online"]
               and s["available"] == ["mcp.fixture.echo"] for s in services):
            return
        check(time.monotonic() < deadline, f"Tool did not become available: {services}")
        time.sleep(.15)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("desktop", type=Path)
    app = parser.parse_args().desktop.resolve(strict=True)
    if os.name != "nt":
        parser.error("Run on Windows x64")
    with tempfile.TemporaryDirectory(prefix="Rhyaxon MCP ") as tmp:
        home = Path(tmp).resolve()
        with registry() as url:
            env = clean_env(app, home, url)
            with station(app, home, env) as post:
                post("create")
                check(post("save", SKILL) is True, "Failed to save Skill")
                scan = post("scan", MCP)
                tool, = scan["tools"]
                check(tool["name"] == "echo" and tool["definition"], "Unexpected tool preview")
                spec = dict(MCP, tools=[dict(tool, alias="echo")])
                check(post("save", spec, token=scan["token"]) is True, "Failed to save MCP")
                verify(post)
        print("OK Skill, npm fetch, tool discovery, save and online MCP status", flush=True)
        # Terminate the registry before the second boot. Restore must load
        # the installed service without another download or scan ticket.
        with station(app, home, env) as post:
            verify(post)
        print("OK offline restart, Skill content and MCP tool restored", flush=True)


if __name__ == "__main__":
    main()
