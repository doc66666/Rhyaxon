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
for file in ['README.md','commit.txt','iteration.patch','index.html','audit.json','verification.log','audit.log','audit.py','verify.py','gallery.py','pack.py']:
 add(D/file)
for pattern in ['*.mjs','*.log','*.exe.sha','test-list-*.txt','node-evidence.json','inspect_office.py','preview-*.png','check_archive.py']:
 for f in D.glob(pattern):
  if f.name!='body.mjs' and not f.name.startswith('integrity-'):add(f)
for name in raw:
 case=D/name
 for pat in ['events.jsonl','observations.jsonl','*.png','*-ui.json','*-map.json','download-*']:
  for f in case.glob(pat):add(f)
 if name in {'before','direct3','stacked6','stacked8','code2'}:
  for f in (case/'A/state.json.network/deliveries').glob('*/*'):
   if f.suffix in ['.zip','.csv']:add(f)
 if name.startswith(('solo','tree','star'))or name in ['chain3','chain5','chain8']:
  for f in (case/'X/work').rglob('*'):
   if f.suffix in ['.csv','.xlsx','.docx','.txt','.md'] and not any(x.startswith('input-')for x in f.parts):add(f)
for name in ['reopen-round8','reopen-round9']:
 for f in (D/name).iterdir():
  if f.name in {'chat.png','diff.json'}or re.match(r'^\d+-采购审计_.*\.(csv|txt|docx|xlsx)$',f.name):add(f)
for p in (D/'chain5/initial').glob('*'):
 if p.suffix in ['.docx','.xlsx']:add(p)
forbid=rb'(?i)(?:sk-[a-z0-9_-]{25,}|-----BEGIN [^-\n]*PRIVATE KEY-----|Bearer\s+[a-z0-9_.\-]{24,}|(?:api[_-]?key|access[_-]?token|private[_-]?key|password|secret|invite[_-]?code)["\x27]?\s*[:=]\s*["\x27][\w.\-+/=]{16,})'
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
