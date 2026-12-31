"""Offline reader. Neither queries the stations nor invokes a model."""
from pathlib import Path, PurePosixPath
from urllib.parse import urlsplit,unquote
from hashlib import sha256
import re,json,zipfile
D=Path(__file__).resolve().parent
def read(p):return p.read_text('utf-8-sig')
def load(p,default=None):return json.loads(read(p)) if p.exists() else default
def lines(p):return [json.loads(x)for x in read(p).splitlines() if x]
def H(b):return sha256(b).hexdigest()
def goSum(files):
 j=json.dumps({k:b.decode() for k,b in files.items()},ensure_ascii=False,sort_keys=True,separators=(',',':'))
 for c in '<>&\u2028\u2029':j=j.replace(c,'\\u%04x'%ord(c))
 return H(j.encode())
def tree(z):
 with zipfile.ZipFile(z) as f:
  assert len(set(f.namelist()))==len(f.namelist())and f.testzip()==None
  return {name:f.read(name) for name in f.namelist()}
def count(patterns):
 txt='\n'.join(read(f) for pat in patterns for f in sorted(D.glob(pat)))
 return {k:len(re.findall('^--- '+k+': ',txt,re.M))for k in ['PASS','FAIL','SKIP']}
builds={read(f).strip().lower():f.name[0]for f in D.glob("*.exe.sha")}
runs={}
for path in sorted(D.glob("*/records.json")):
 d=path.parent;n=d.name
 es=lines(d/'events.jsonl');obs=lines(d/'observations.jsonl')
 header=es[0];b=builds[header['sha256'].lower()]
 rec=load(path);a=rec['A'];notes=a['notes']or []
 for e in es:
  if e['event']=='download':assert H((d/e['file']).read_bytes())==e['sha']
 snap={o['tag']:o['data']['usage'] for o in obs if o['op']=='/api/state' and o['data'].get('usage')}
 usage={k:sum(t[k] for t in snap.values())for k in ('calls','tokens','reported')}
 ops=[e.get('op')for e in es if e['event']=='wire']
 assert all(k in ops for k in ['coop.start','coop.accept'])
 endpoints=[e['via'] for e in es if e['event']=='ready']
 assert len(set(endpoints))>=2
 candidates={}
 for row in load(d/'versions.json'):
  if 'archive'not in row:continue
  t=tree(d/row['archive'])
  assert {k:H(x)for k,x in t.items()}=={k:h for r in row['key'][2]for k,h in (r[2]or{}).items()}
  candidates[goSum(t)[:12]]=row['archive']
 checks=[]
 for c in a.get('checks')or[]:
  m=re.search('文件摘要 ([a-f0-9]+)',c);h=m[1]if m else ''
  ex=re.search('exit (-?[0-9]+)',c);ok=re.search('# pass ([0-9]+)',c)
  status='通过'if '独立验收 · 通过' in c else '返工'if '独立验收 · 需修订' in c else '未证实' if '独立验收未完成' in c else '集成失败'
  skip=re.search(r'skipped (\d+)',c)
  checks.append(dict(skipped=int(skip[1])if skip else 0,digest=h,zip=candidates.get(h),exit=int(ex[1]) if ex else None,tests=int(ok[1])if ok else None,review=status,browser='浏览器 · /'in c))
 trials=[]
 for group in load(d/'acceptance.json'):
  for s in group['records']:
   if not s.startswith('browser_test · '):continue
   try:
    req,out=s.split(' · ',1)[1].split('\n',1);q=json.loads(req);r=json.loads(out)
    item=dict(width=r['width'],address=r['address'],passed=r['passed'],actions=len(q['steps']),clicks=sum(x.strip().startswith('click ')for x in q['steps']),error=(r.get('errors')or[''])[0][:155])
    if item not in trials:trials.append(item)
   except (ValueError,KeyError):continue
 v=load(d/'visit.json',{});z=next(d.glob('delivery-*-project.zip'),None)
 hashes=0;match=False;src=None;problems=[]
 if z and a['web']:
  src=z.name;files=tree(z)
  assert {k:H(x)for k,x in files.items()}=={k:h for r in a['reports'] for k,h in (r['tree']or{}).items()},n
  w=a['web'];match=goSum(files)==w['Digest'] and checks[-1]['digest']==w['Digest'][:12]
  assert match,n
  for r in v['requests']:
   p=unquote(urlsplit(r['url']).path)
   if not p.startswith(w['mount']):problems.append(p);continue
   rel=p[len(w['mount']):]
   key=str(PurePosixPath(w['entry']).parent/(rel+('index.html'if not rel or rel.endswith('/')else'')))
   if key not in files or H(files[key])!=r.get('sha256'):problems.append(p)
   else:hashes+=1
 fails=[x[0]for x in v.get('checks',[]) if not x[1]]+v.get('errors',[])+v.get('exceptions',[])+problems
 passed=bool(a['phase']=='done' and v.get('url')and v.get('restarted')and match and hashes and not fails and es[-1]['event']=='end')
 repairs=[c['digest']for c in checks[:-1] if c['exit']==0 and c['review']=='返工'and c['browser']and c['digest']!=checks[-1]['digest']]
 c=load(d/'control.json')
 control=dict(exit=c['node']['code'],checks=[(z['width'],z['ok']) for z in c['checks']]) if c else None
 runs[n]=dict(build=b,model=header['model'],effort=header['effort'],phase={k:v['phase']for k,v in rec.items()},events=ops,usage=usage,fromUTC=header['at'],toUTC=es[-1]['at'],end=es[-1]['event']=='end',notes=len(notes),checks=checks,trials=trials,control=control,match=match,download=src,observations=len(obs),browserSuccess=passed,confirmedRepair=repairs if passed else [],externalChecks=len(v.get('checks',[])),externalFailed=fails,resourceHashes=hashes,shots=len(list(d.glob('*.png'))))
 print(n,b,a['phase'],len(checks),len(trials),passed,repairs, str(fails)[:59])
restart=load(D/'studio/reopen.json')
assert restart["passed"] and restart["sha"] in builds
replay={}
for key in ['candidate-01','candidate-02','delivery-2-project']:
 z=tree(D/'archive'/(key+'.zip'))
 data=load(D/'archive'/('observe-'+key+'.json'))
 r=read(D/('http-'+key+'.log'))
 assert all(x['status']==200 for x in data)
 replay[key]=dict(sha=goSum(z),nodePassed=int(re.search(r'# pass (\d+)',r)[1]),nodeFailed=int(re.search(r'# fail (\d+)',r)[1]),nodeSkipped=int(re.search(r'# skipped (\d+)',r)[1]),clicks={str(v['width']):v['ok']for v in data})
assert [q['sha'][:12]for q in replay.values()]==[v['digest']for v in runs['archive']['checks']]
evidence=dict(runs=runs,restart=restart["passed"],replay=replay,tests={k:count(v)for k,v in [('suite',['final-?.log']),('race',['race.log']),('browser',['web-final.log'])]})
print(evidence['tests'])
(D/'audit.json').write_text(json.dumps(evidence,ensure_ascii=False,indent=2),'utf8')
