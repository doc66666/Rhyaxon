"""Offline acceptance test for packaged Linux clients. No user profile or paid API."""
import concurrent.futures
import http.server
import json
import os
from pathlib import Path
import pty
import select
import socket
import subprocess as sp
import sys
import tempfile
import threading
import time

binary, lighthouse = (str(Path(p).resolve()) for p in sys.argv[1:3])
desktop = "--desktop" in sys.argv
new_binary = binary
if "--upgrade-from" in sys.argv:
    binary = str(Path(sys.argv[sys.argv.index("--upgrade-from")+1]).resolve())
seen = []


class Provider(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"data":[]}')

    def do_POST(self):
        data = self.rfile.read(int(self.headers['Content-Length']))
        assert all(s not in data for s in [b'LH1-', b'NET1-', b'linux-fixture-key'])
        req = json.loads(data)
        seen.append(self.path)
        msg = json.dumps(req['messages'][-1], ensure_ascii=False).rsplit('用户本轮请求：', 1)[-1]
        content = json.dumps(dict(role="研发", description="开发与测试", tags=["研发"], capabilityIds=[]))
        for word in ("cobalt", "copper"):
            if word in msg:
                content = "echo-" + word
        response = dict(role="assistant", content=content)
        self.send_response(200)
        if req.get("stream"):
            self.send_header("Content-Type", "text/event-stream")
            body = "data: " + json.dumps(dict(choices=[dict(delta=response, finish_reason='stop')])) + "\n\ndata: [DONE]\n\n"
        else:
            self.send_header("Content-Type", "application/json")
            body = json.dumps(dict(choices=[dict(message=response, finish_reason='stop')]))
        self.end_headers()
        self.wfile.write(body.encode())


def client(name, *args, data="", check=True):
    p = sp.run([binary, *args], capture_output=True, input=data, text=True, env=env(name), timeout=40)
    if check and p.returncode:
        raise RuntimeError((name, args, p.stderr, p.stdout[-220:]))
    return p.stdout if check else p


def env(name):
    home = root / name
    home.mkdir(exist_ok=True)
    return dict(os.environ, HOME=str(home), XDG_CONFIG_HOME=str(home / ".config"), XDG_CACHE_HOME=str(home / ".cache"))


def read(name, op):
    return json.loads(client(name, op, "--json"))


def check_gui(name, page):
    if desktop:
        text = client(name, "gui", "--self-check")
        assert "PASS WebKitGTK " + page in text, text[-240:]
        if page == "workbench":
            assert "PASS WebKitGTK contacts and code import" in text, text[-240:]
            print("PASS WebKitGTK contacts and code import")
            assert "PASS WebKitGTK membership" in text, text[-240:]
            print("PASS WebKitGTK membership dialogs and cancel")
        print("PASS native desktop", page)


def terminal(name):
    master, slave = pty.openpty()
    try:
        with sp.Popen([binary, "tui"], stdin=slave, stdout=slave, stderr=slave, env=dict(env(name), TERM="xterm-256color")) as proc:
            os.write(master, b"/tasks\n/network\n/contacts\n/jobs\n/members\n/leave\nn\n/history\n/q\n")
            result = b""
            for _ in range(80):
                if select.select([master], [], [], 0.1)[0]:
                    result += os.read(master, 16384)
                elif proc.poll() is not None:
                    break
            assert proc.wait(timeout=3) == 0
            assert "└─".encode() in result
            assert "我的联系人".encode() in result and "同灯塔发现".encode() in result
            assert "灯塔与子网".encode() in result and "已取消".encode() in result
            assert b"RHYAXON" in result and b"\x1b[" in result and "已配对设备".encode() in result
    finally:
        os.close(master)
        os.close(slave)



def await_state(description, predicate, timeout=35):
    until = time.monotonic()+timeout
    while time.monotonic()<until:
        if predicate():
            return
        time.sleep(.25)
    raise AssertionError(description)


def cross_network():
    a = read("a", "status")["node"]
    d = read("d", "status")["node"]
    for name in "ad":
        await_state("directory unavailable", lambda: read(name, "contacts")["status"] == "ready")
        assert not read(name, "contacts")["peers"]
    original = {p["node"] for p in read("a", "members")["members"]}
    client("d", "contact", "show", "远山")
    await_state("missing card", lambda: any(c["node"] == d for c in read("a", "contacts")["cards"]))
    assert "已取消" in client("a", "contact", "add", "远山", data="n\n")
    assert not read("a", "contacts")["peers"]
    client("a", "contact", "add", "远山", data="y\n")
    client("d", "contact", "hide")
    assert not read("b", "contacts")["cards"]
    code = client("d", "contact", "code", "私下").strip()
    assert code.startswith("CT1-") and code == client("d", "contact", "code", "私下").strip()
    assert code not in client("d", "contacts", "--json")
    assert client("b","contact","add", data=invite+"\ny\n", check=False).returncode
    for name in "bc":
        assert code not in client(name, "contact", "add", data=code+"\ny\n")
    client("d","contact","revoke")
    assert client("a","contact","add", data=code+"\ny\n", check=False).returncode
    await_state("missing contacts", lambda: len(read("d","contacts")["peers"]) == 3)
    assert {p["node"] for p in read("a","members")["members"]} == original
    assert not read("d","members")["members"]
    print("PASS public discovery, hidden CT1 reuse, revoke and subnet isolation")

    def history():
        return json.loads(client("d", "dm", "--json", a))["items"] or []
    text = "私聊分段" * 3500
    client("a", "dm", d, text)
    await_state("text delivery",lambda: any(i["text"] == text for i in history()))
    src, dst = root/"跨网 实验.dat", root/"收件.dat"
    src.write_bytes(os.urandom(262151))
    client("a", "attach", d, str(src))
    await_state("attachment delivery",lambda: any(i.get("attachments") for i in history()))
    file = next(i["attachments"][0] for i in history() if i.get("attachments"))
    assert file["name"] == src.name
    client("d", "save", a, file["id"], str(dst))
    assert dst.read_bytes() == src.read_bytes()
    assert client("d", "save", a, file["id"], str(dst), check=False).returncode
    print("PASS private long message, attachment transfer, integrity and no overwrite")

    def auto():
        return {p["node"] for p in read("d", "contacts")["peers"] if p.get("auto")}
    assert not auto()
    client("d", "trust", a, "allow")
    assert auto() == {a}
    client("d", "trust", a, "ask")
    assert not auto()
    job = client("a","delegate",d,"请回复 cobalt").strip()
    await_state("incoming delegation", lambda: read("d","jobs").get(job,{}).get("Phase")=="invited")
    client("d","decline",job)
    assert read("d","jobs")[job]["Phase"] == "left"
    print("PASS paired ordinary delegation, scoped opt-in, revoke and decline")
    for receive, marker in (("manual","copper"),("auto","cobalt")):
        if receive=="auto":
            client("d", "trust", a, "allow")
        job = client("a","delegate",d,"请回复 "+marker).strip()
        if receive=="manual":
            await_state("manual delegation",lambda:read("d","jobs").get(job,{}).get("Phase")=="invited")
            client("d","accept",job)
        await_state("delegation answer "+receive,lambda:read("a","jobs")[job]["Phase"]=="done",50)
        assert marker in read("a","jobs")[job]["Answer"]
    client("d","trust",a,"ask")
    print("PASS manual and automatic delegated answers")


def membership(cfg):
    # A, B, C are in the original subnet. D creates an independent second
    # subnet on the same lighthouse, then C changes membership.
    client("d", "setup", data="\n".join(cfg+["1", "第二子网", "节点d", "", "", "", ""])+"\n")
    cross_network()
    other = client("d","invite").strip()
    assert other.startswith("NET1-")
    old = read("c","status")["node"]
    new_owner = read("d","status")["node"]
    for invalid in ("NET1-invalid",invite):
        assert client("c","switch",data=invalid+"\ny\n",check=False).returncode
        assert read("c","status")["node"]==old
    client("c","switch",data=other+"\nn\n")
    assert read("c","status")["node"]==old
    out = client("c","switch",data=other+"\ny\n")
    assert other not in out and "已切换" in out
    view = read("c","members")
    assert view["device"]=="节点c" and view["network"]=="第二子网" and view["done"]
    assert view["node"]!=old and {m["node"] for m in view["members"]}=={new_owner}
    assert "pin" not in view["members"][0] and "offer" not in view
    client("c","shutdown")
    client("c","start")
    assert read("c","status")["node"]==view["node"]
    await_state("departed C still listed",lambda: all(p["node"]!=old for p in read("a","members")["members"]))
    print("PASS four nodes, no change on cancel or invalid/same invite, switch preserved device, replaced identity and trust, restart")

    target_id = read("b","status")["node"]
    client("b","shutdown")
    client("a","remove",target_id,data="n\n")
    assert target_id in {m["node"] for m in read("a","members")["members"]}
    client("a","remove",target_id,data="y\n")
    assert target_id not in {m["node"] for m in read("a","members")["members"]}
    client("b","start")
    await_state("target missed offline removal",lambda: read("b","status")["setup"])
    evicted=read("b","members")
    assert evicted["configured"] and not evicted["done"] and evicted["address"]==address
    assert "移出" in client("b","status")
    check_gui("b","setup")
    print("PASS cancelled removal, offline removal delivered on restart, profile returns to subnet picker")

    alternate=[lighthouse,"-state",str(root/"alternate")]
    with socket.socket() as sock:
        sock.bind(("127.0.0.1",0))
        addr2="127.0.0.1:"+str(sock.getsockname()[1])
    sp.run(alternate+["-init",addr2],check=True)
    ticket2=sp.check_output(alternate+["-invite"],text=True).strip()
    with sp.Popen(alternate+["-listen",addr2]) as second:
        try:
            assert client("c","lighthouse",data=addr2+"\n"+ticket+"\ny\n",check=False).returncode
            assert read("c","members")["address"]==address
            response=client("c","lighthouse",data=addr2+"\n"+ticket2+"\ny\n")
            changed=read("c","members")
            assert ticket2 not in response and changed["address"]==addr2 and changed["node"]==view["node"]
            assert {m["node"] for m in changed["members"]}=={new_owner}
            assert read("d","members")["address"]==address
            client("c","shutdown")
            client("c","start")
            assert read("c","members")["address"]==addr2
            print("PASS two lighthouses, invalid key preserves connection, live replacement local only, trust and address persisted")
            client("c","leave",data="y\n")
            assert read("c","status")["setup"]
            client("c","shutdown")
            client("c","start")
            detached=read("c","members")
            assert detached["configured"] and not detached["done"] and not detached["node"]
            assert detached["address"]==addr2
            client("c","setup",data="1\n重新创建\n重入节点\n-\n研发\n开发与测试\n研发\n")
            assert read("c","members")["network"]=="重新创建"
            assert read("c","status")["node"]!=view["node"]
            print("PASS leave, restart and re-enroll without reconfiguring model or lighthouse")
        finally:
            second.terminate()


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    model = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Provider)
    threading.Thread(target=model.serve_forever, daemon=True).start()
    lh = [lighthouse, "-state", str(root/"lighthouse")]
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        address = "127.0.0.1:" + str(s.getsockname()[1])
    sp.run(lh + ["-init", address], check=True)
    ticket = sp.check_output(lh + ["-invite"], text=True).strip()
    service = sp.Popen(lh + ["-listen", address])
    try:
        client("a", "start")
        assert read("a", "status")["setup"]
        check_gui("a", "setup")
        for name in "abc":
            choice = ["1", "Linux 实验室"] if name == "a" else ["2", invite]
            cfg = [address, ticket, "3", "http://127.0.0.1:"+str(model.server_port), "chat", "fixture", "linux-fixture-key", "y"]
            prompts = cfg + choice + ["节点"+name, "", "", "", ""]
            out = client(name, "setup", data="\n".join(prompts)+"\n")
            assert ticket not in out and "linux-fixture-key" not in out and '已加入' in out
            assert read(name, "status")["name"] == "节点"+name
            if name == "a" and binary != new_binary:
                original = read("a", "status")["node"]
                original_invite = client("a", "invite")
                client("a", "shutdown")
                binary = new_binary
                client("a", "start")
                assert read("a", "status")["node"] == original
                assert client("a", "invite") == original_invite
                print("PASS in-place upgrade, identity, saved model and invitation")
            if name == "a":
                invite = client(name, "invite").strip()
                assert invite.startswith("NET1-")
        assert len(seen) == 3
        print("PASS lighthouse + reusable invitation + three AI profiles")
        for i in range(80):
            net = read('a', 'network')
            if len([p for p in net['peers'] if p['connected']]) >= 2:
                break
            time.sleep(.25)
        else:
            raise AssertionError("paired links did not converge")
        print("PASS network", [(p.get("displayName"),p["route"]) for p in net["peers"]])
        check_gui("a", "workbench")
        assert client('a', 'serve', check=False).returncode != 0
        assert client("a", "--version").strip() == "rhyaxon 0.6.0-1"
        assert read("a", "limit")["axonLimit"] == 0
        assert "不限" in client("a", "status") and read("a", "status")["unlimited"]
        assert client("a", "limit", "-1", check=False).returncode
        client("a", "limit", "1")
        assert read("a", "limit")["axonLimit"] == 1
        assert not read("a", "status").get("unlimited")
        print("PASS unlimited, explicit capacity and invalid limit")
        terminal("a")
        print("PASS SSH-style PTY, singleton, detach")
        with concurrent.futures.ThreadPoolExecutor(2) as workers:
            jobs = [(word, workers.submit(client, "a", "chat", "请回复 "+word)) for word in ("cobalt","copper")]
            for word, job in jobs:
                response = job.result()
                assert "echo-"+word in response, response[-200:]
        print("PASS concurrent replies")
        if "--files" in sys.argv:
            peer = read("b", "status")["node"]
            owner = read("a", "status")["node"]
            source = root / "报告 数据.bin"
            source.write_bytes(os.urandom(345678))
            file_id = client("a", "share", peer, str(source)).strip()
            assert source.name in client("b", "inbox", owner)
            target = root / "target.bin"
            client("b","fetch",owner,file_id,str(target))
            assert target.read_bytes()==source.read_bytes()
            assert client("b","fetch",owner,file_id,str(target),check=False).returncode
            print("PASS binary share, receive, no overwrite")
        before = read("a","status")["node"]
        client("a", "invite", "revoke")
        assert client("a", "invite", check=False).returncode
        client("a","shutdown")
        client("a","start","--resume-committed=false")
        assert read("a","limit")["axonLimit"] == 1
        client("a","limit","0")
        assert read("a","status")["unlimited"]
        print("PASS saved capacity and disabled automatic resume on startup")
        assert before == read("a","status")["node"]
        assert 'echo-cobalt' in client('a','history')
        for op in ("tasks","logs","flow","results","timers","transfers"):
            read("a",op)
        print("PASS revocation, restart, identity, model, timeline and JSON views")
        membership(cfg)
    finally:
        for name in "abcd":
            client(name, "shutdown", check=False)
        service.terminate()
        service.wait(timeout=5)
        model.shutdown()
