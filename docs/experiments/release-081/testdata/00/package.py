from pathlib import Path
import hashlib,re,json,zipfile
from html.parser import HTMLParser
base=Path(__file__).parent
archive=base/'潮生-0.6.2-多网实测.zip'
load=lambda p:json.loads(p.read_text(encoding='utf-8-sig'))
encode=lambda obj:json.dumps(obj,ensure_ascii=False,separators=(',',':')).encode()
omit=set('pin pins originpin coordinatorpin key apikey authorization accesskey token ticket invite offer secret chatEpoch fingerprint shares grant grants nonce shareid session cookie networkSetup localreceipts signature privatekey rawkey'.lower().split())
def clean(x):
    if isinstance(x,list):return [clean(i) for i in x]
    if isinstance(x,dict):return {k:clean(v) for k,v in x.items() if k.lower() not in omit}
    return x
files={}
def add(p):
    file=p.relative_to(base).as_posix()
    assert p.resolve().is_relative_to(base.resolve()) and file not in files and p.is_file()
    if p.suffix=='.jsonl':
        contents=b''.join(encode(clean(json.loads(line)))+b'\n' for line in p.read_text(encoding='utf-8-sig').splitlines() if line.strip())
    elif p.suffix=='.json' and p.parent.parent==base:
        contents=encode(clean(load(p)))
    else:contents=p.read_bytes()
    if p.suffix not in ['.png','.zip']:
        assert not re.search(rb'(?i)(?:sk-(?:proj-)?[a-z0-9_-]{23,}|CT1-[a-z0-9_.=-]{20,}|BEGIN [A-Z ]*PRIVATE KEY|Bearer [a-z0-9_.=-]{30,})',contents),file
    files[file]=contents
for name in ('README.md index.html graphs.json checked.json display.json independent.json files.json lab.mjs solo.mjs pair.mjs cross.mjs crosslib.mjs boundary.mjs cards.mjs delegate.mjs mesh.mjs mesh-run.mjs fault.mjs star.mjs verify.cjs audit.py files.py display.py gallery.py package.py').split():
    add(base/name)
for p in sorted(base.glob('rerun-*.log')):add(p)
for d in load(base/'display.json')['sets']:
    for p in sorted((base/d).iterdir()):
        if p.is_file() and p.suffix in ('.json','.jsonl','.png'):add(p)
for item in load(base/'files.json')['files']:
    p=base/item['path'];add(p)
    assert hashlib.sha256(files[item['path']]).hexdigest()==item['sha256']
class Check(HTMLParser):
    def handle_starttag(self,tag,attrs):
        for k,v in attrs:
            if k in ('src','href') and not v.startswith('#'):assert v in files,v
Check().feed(files['index.html'].decode())
for link in re.findall(r'\]\(([^)]+)\)',files['README.md'].decode('utf-8-sig')):assert link in files,link
files['SHA256SUMS.txt']=''.join(hashlib.sha256(v).hexdigest()+'  '+k+'\n' for k,v in sorted(files.items())).encode()
with zipfile.ZipFile(archive,'w',zipfile.ZIP_DEFLATED,compresslevel=5) as z:
    for name,v in files.items():z.writestr(name,v)
with zipfile.ZipFile(archive) as z:
    assert z.testzip()==None
    for name,v in files.items():assert z.read(name)==v
digest=hashlib.sha256(archive.read_bytes()).hexdigest()
(base/'SHA256.txt').write_text(digest+'  '+archive.name+'\n',encoding='utf8')
print(len(files),archive.stat().st_size,digest)
