"""Produce a portable evidence set from local records. No node state, invites or binaries."""
from pathlib import Path
from zipfile import ZipFile, ZIP_DEFLATED
from hashlib import sha256
from io import BytesIO
import json, re
D=Path(__file__).resolve().parent
raw=json.loads((D/'audit.json').read_text('utf-8'))
entries={}
def add(p):
 key=p.relative_to(D).as_posix()
 assert p.resolve().is_relative_to(D.resolve())
 if not p.is_file():return
 entries[key]=p
for file in ['README.md','commit.txt','replay.md','iteration.patch','index.html','audit.json','audit.py','report.py','shards.py','extract.py','suite-summary.json','pack.py','check_archive.py','probe.py','live.txt']:
 add(D/file)
for pattern in ['*.mjs','contact-*.json.png','*.log','*.exe.sha','*suite.txt','suite*.jsonl','ui-checks.json']:
 for f in D.glob(pattern):
  if not f.name.startswith('integrity'):add(f)
add(D/'earlier'/'ledger-cli.json')
for folder in ['earlier','before-guards']:
 for f in (D/folder).glob('*.log'):add(f)
for name in raw['runs']:
 case=D/name
 for tag in 'ABC':add(case/tag/(tag+'.log'))
 for pat in ['cli-check.json','events.jsonl','observations.jsonl','*.png','*-ui.json','*-map.json','download-*','original-*','revised-*','saved-*','records.json','acceptance.json','checkpoint.zip','delivery-*.md','delivery-*.zip','stage-*.zip','stage-*.md','race-*.csv','race-*.md','left-*.csv','left-*.md','right-*.csv','right-*.md','print-*.csv','print-*.md']:
  for f in case.glob(pat):add(f)
forbid=rb'(?i)(?:NET1-[a-z0-9_-]{12,}|sk-[a-z0-9_-]{25,}|-----BEGIN [^-\n]*PRIVATE KEY-----|Bearer\s+[a-z0-9_.\-]{24,}|(?:api[_-]?key|access[_-]?token|private[_-]?key|password|secret|invite[_-]?code)["\x27]?\s*[:=]\s*["\x27][\w.\-+/=]{16,})'
def scan(key,b):
 if b[:4]==b'PK\x03\x04':
  with ZipFile(BytesIO(b))as z:
   assert z.testzip()is None,(key,'zip error')
   for n in z.namelist():scan(key+'!'+n,z.read(n))
 elif b[:4]!=b'\x89PNG':
  assert not re.search(forbid,b.replace(b'\0',b'')),(key,'sensitive match')
for key,p in entries.items():
 assert p.name not in ('state.json','owner-desk.json')and not p.name.endswith(('.exe','.key','.pem','.pfx','.env'))
 scan(key,p.read_bytes())
sums={k:sha256(p.read_bytes()).hexdigest() for k,p in sorted(entries.items())}
(D/'SHA256SUMS').write_text(''.join(h+'  '+k+'\n'for k,h in sums.items()),encoding='utf-8',newline='\n')
add(D/'SHA256SUMS')
with ZipFile(D/'evidence.zip','w',ZIP_DEFLATED,compresslevel=6)as z:
 for key,p in sorted(entries.items()):z.write(p,key)
with ZipFile(D/'evidence.zip')as z:
 assert len(entries)==len(z.namelist())and z.testzip()is None
 assert all(sha256(z.read(k)).hexdigest()==v for k,v in sums.items())
print(len(entries),'entries',sum(k.endswith('.png')for k in entries),'screenshots',sum(k.endswith('.jsonl')for k in entries),'jsonl files')
print('SHA256',sha256((D/'evidence.zip').read_bytes()).hexdigest(),(D/'evidence.zip').stat().st_size)
