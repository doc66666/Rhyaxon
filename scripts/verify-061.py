"""Independently crawl a local test deployment and match raw bytes to the deploying node. No server startup."""
import hashlib
import json
from html.parser import HTMLParser
from pathlib import Path
import socket
import sys
from urllib.parse import urljoin, urlsplit, urldefrag
from urllib.request import build_opener, ProxyHandler, HTTPRedirectHandler


class References(HTMLParser):
    def __init__(self):
        super().__init__()
        self.urls = set()

    def handle_starttag(self, tag, attrs):
        for key, value in attrs:
            if key in {"src", "href"} and value and tag in {"a", "link", "img", "script", "source"}:
                self.urls.add(value)


class SameAddress(HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        raise ValueError("unexpected redirect")


def digest(data):
    return hashlib.sha256(data).hexdigest()


def verify(root, base, stage):
    origin = urlsplit(base)
    hosts = {x[4][0] for x in socket.getaddrinfo(socket.gethostname(), None)}
    hosts.update(["127.0.0.1", "::1", "localhost"])
    if origin.scheme != "http" or origin.hostname not in hosts or not origin.port or origin.username:
        raise ValueError("expected a local test listener")
    opener = build_opener(ProxyHandler({}), SameAddress())
    node = root / "2" / "work"
    manifest = {}
    for f in node.rglob("*"):
        if f.is_file() and ".rhyax-history" not in f.parts:
            manifest.setdefault(digest(f.read_bytes()), []).append(f.name)
    requested = set()
    pending = {base}
    results = []
    while pending:
        url = pending.pop()
        if url in requested:
            continue
        requested.add(url)
        with opener.open(url, timeout=10) as response:
            data = response.read()
            mime = response.headers.get_content_type()
            sha = digest(data)
            path = urlsplit(url).path or "/"
            results.append(dict(path=path, status=response.status, bytes=len(data), sha256=sha,
                                type=mime, onDeployingNode=sha in manifest))
            if response.status != 200 or not data:
                raise ValueError(path)
            if mime == "text/html":
                parser = References()
                parser.feed(data.decode("utf-8"))
                for ref in parser.urls:
                    nxt = urldefrag(urljoin(url, ref))[0]
                    if urlsplit(nxt)[:2] == origin[:2] and nxt not in requested:
                        pending.add(nxt)
    results.sort(key=lambda x: x["path"])
    (root / ("http-" + stage + ".json")).write_text(json.dumps(results, indent=2), encoding="utf-8")
    pages = [item for item in results if item["type"] == "text/html"]
    print(f"{stage} http={len(results)}, pages={len(pages)}, matching={sum(x['onDeployingNode'] for x in results)}")
    if len({x["sha256"] for x in pages}) < 2 or not any(x["type"] == "text/css" for x in results):
        raise ValueError("missing distinct pages or stylesheet")
    if not all(item["onDeployingNode"] for item in results):
        raise ValueError("responses missing from deploying node")


if __name__ == "__main__":
    verify(Path(sys.argv[1]), sys.argv[2], sys.argv[3])
