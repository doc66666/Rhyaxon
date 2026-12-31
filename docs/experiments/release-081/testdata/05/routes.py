"""Offline evidence extraction on this machine after clients have exited.
Only task IDs, pseudonymous device tags, actual upstream hops, states and
file digests are retained. No private key, pairing material or ticket."""
from pathlib import Path
import json,re
D=Path(__file__).resolve().parent
for d in D.iterdir():
 if not d.is_dir() or not (d/'events.jsonl').is_file():continue
 events=[json.loads(s)for s in (d/'events.jsonl').read_text(encoding='utf-8-sig').splitlines()]
 if events[-1]['event']!='end':continue
 tags={e['draft']['name']:e['tag']for e in events if e['event']=='ready'}
 books={}
 names={}
 for tag in tags.values():
  booksOnDisk=list((d/tag).rglob('owner-desk.json'))
  if len(booksOnDisk)!=1:continue
  m=json.loads(booksOnDisk[0].read_text('utf8'))
  books[tag]=m
  for node,name in m.get('DeviceNames',{}).items():names[node]=tags.get(name,name)
 if 'A' in tags.values():
  import hashlib,base64
  def sha(b):return hashlib.sha256(b).hexdigest()
  digests={}
  for p in (d/'A').rglob('outputs/C-*/*'):
   if not p.is_file() or not re.fullmatch('[a-f0-9]{64}',p.name):continue
   b=p.read_bytes()
   assert p.name==sha(b)
   digests[p.name]={n:sha(base64.b64decode(v))for n,v in json.loads(b).items()}
  if digests:(d/'bundle-hashes.json').write_text(json.dumps(digests,ensure_ascii=False,indent=2,sort_keys=True),encoding='utf8')
 if not books:continue
 paths={}
 for tag,m in books.items():
  paths[tag]=[]
  for id,v in m.get('Copies',{}).items():
   p=m['Remote'][id]
   paths[tag].append(dict(id=id,route=[names.get(k,k[-6:])for k in v['Path']]+[tag],phase=p['phase'],digests=[x['digest'] for x in (p.get('deliveries')or{}).values() if x.get('digest')]))
 (d/'routes.json').write_text(json.dumps(paths,ensure_ascii=False,indent=2),encoding='utf8')
 print(d.name,max((len(x['route'])-1 for tag in paths for x in paths[tag]),default=0))

 # Local-only projection of the persisted barriers, never export ticket contents.
 import hashlib
 def stamp(x):return hashlib.sha256(json.dumps(x,sort_keys=True,ensure_ascii=False,separators=(',',':')).encode()).hexdigest()
 records=dict(witness=[],plans=[],models={})
 for tag,m in books.items():
  state=json.loads((d/tag/'state.json').read_text('utf8'))
  records['models'][tag]={k:state.get(k)for k in ('model','workerModel','effort')}
  for key,j in (m.get("Projects")or{}).items():
   p=j["Record"]["View"]
   records['witness'].append(dict(tag=tag,id=key,term=j['Term'],phase=p['phase'],published=j['Published'],moving=j['Moving'],automatic=j.get("Automatic",False),serial=j['Record']['Resume'].get('serial',0)))
  for file in (d/tag/'state.json.network/plans').glob('*.json'):
   rec=json.loads(file.read_text('utf8'));p=rec['View']
   records['plans'].append(dict(tag=tag,id=p['id'],term=p.get('term'),phase=p['phase'],events=p.get('events')or[],state=p.get('state'),revision=p.get('revision'),partial=list(p.get('partial')or{}),files={k:stamp(v)for k,v in (rec.get('Files')or{}).items()},pending=list(rec['Resume'].get('Pending')or{})))
 (d/'records.json').write_text(json.dumps(records,ensure_ascii=False,indent=2),encoding='utf8')
