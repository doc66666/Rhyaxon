import hashlib,json,zipfile,re,collections,datetime
from pathlib import Path
base=Path(__file__).parent
def read(path):return json.loads(path.read_text(encoding='utf-8-sig'))
def log(name):return [json.loads(r) for r in (base/name/'events.jsonl').read_text(encoding='utf-8-sig').splitlines() if r]
def save(name,val):(base/name).write_text(json.dumps(val,ensure_ascii=False,indent=2),encoding='utf8')
def sha(data):return hashlib.sha256(data).hexdigest()
def one(folder,pat):
 files=list((base/folder).rglob(pat))
 assert len(files)==1,files
 return files[0]
o={}
with zipfile.ZipFile(one('joint/A/state.json.network/deliveries','project.zip')) as z:
 assert len(z.namelist())==3
 o['zip']={}
 for filename in z.namelist():
  assert z.read(filename)==one('joint/A/work',filename).read_bytes()
  o['zip'][filename]=sha(z.read(filename))
o['beforeTools']=[dict(at=d['at'],phase=d['phase'],state=d.get('state')) for d in log('crash2') if d['event']=='status']
o['afterWrite']=next(d for d in log('effect') if d['event']=='effect-check')
assert o['beforeTools'][-1]['phase']=='completed' and o['afterWrite']['lines']==['713'] and o['afterWrite']['accepted']==1 and o['afterWrite']['phase']=='blocked'
o['replay']=[d for d in log('chain') if d['event']=='replay'][0]
assert o['replay']['id']==o['replay']['replay']
o['files']=[]
for tag,folder in [('T1','hub'),('S','single'),('R','crash2')]:
 view=read(base/f'current/restored-{tag}-ui.json')['text']
 for d in set(re.findall('axon-[0-9]+',view)):
  p=base/folder/tag/'work'/d
  assert p.is_dir() and str(p) in view
  o['files'].append([tag,d,sorted(str(f.name) for f in p.iterdir())])
assert len(o['files'])==3
o['copies']=[e for e in log('current') if e['event']=='restored-paths']
assert len(o['copies'])==3 and all(e['matches']>0 for e in o['copies'])
graphs=read(base/'graphs.json')
o['topology']={}
for run,stages in graphs.items():
 for label,views in stages.items():
  live=set(v['tag'] for v in views)
  adj=collections.defaultdict(set)
  for v in views:
   for e in v['connected']:
    a,b=e.split('-');adj[a].add(b);adj[b].add(a)
  reached={views[0]['tag']}
  for _ in views:
    reached.update(*[adj[n] for n in list(reached)])
  assert reached==live
  assert all(v['local']==v['connected'] and set(v['nodes'])>=live and len(v['bad'])==0 for v in views)
  o['topology'][run+'/'+label]={'views':len(views),'edges':sum(map(len,adj.values()))//2,'allConnected':True,'fullEdgeAgreement':sum(not (v['missing'] or v['extra']) for v in views)}
o['phaseResults']={name:dict(events=collections.Counter(v['event'] for v in log(name)),model=log(name)[0].get('model'),hash=log(name)[0].get('sha256'))for name in ('single','delegated','joint','chain','hub','star1','ring','decline','path','reloaded','restart','crash2','effect','double','finalview','steady','current')}
save('audit-results.json',o)
print('Graph views',sum(v['views'] for v in o['topology'].values()),'agree',sum(v['fullEdgeAgreement'] for v in o['topology'].values()))
print('Confirmed creator files',o['files'])
