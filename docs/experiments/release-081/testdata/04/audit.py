"""Replay UI-visible facts and download integrity from this evidence directory.
Never contacts an API or launches a client. All instants are in UTC."""
from pathlib import Path
import hashlib,json,re,zipfile
from datetime import datetime
D=Path(__file__).resolve().parent
def load(p):return json.loads(p.read_text('utf-8-sig'))
def write(p,v):p.write_text(json.dumps(v,indent=2,ensure_ascii=False,sort_keys=True),encoding='utf8')
def events(d,k):return [json.loads(x) for x in (d/(k+'.jsonl')).read_text('utf-8-sig').splitlines()]
def hashfile(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def seconds(start,end):return round((datetime.fromisoformat(end)-datetime.fromisoformat(start)).total_seconds(),3)
def net(d):
 result={}
 for f in sorted(d.glob('*-map.json')):
  label,tag,_=f.stem.split('-')
  v=load(f);names=v['labels']
  edges=sorted(set(' ↔ '.join(sorted([names[a],names[b]]))for a,b,c in v['pairs'] if c and c.strip()!='available'))
  result.setdefault(label,{})[tag]={'devices':len(v['nodes']),'links':len(edges),'edges':edges}
 return result
def process(d):
 e=events(d,'events');o=events(d,'observations');start=next(x['at']for x in e if x['event']=='submit')
 tags=[x['tag'] for x in e if x['event']=='ready']
 out=dict(start=start,devices=tags,build=next(x for x in e if x['event']=='build'),samples=len(o),screenshots=len(list(d.glob('*.png'))),events=len(e),actions=[x for x in e if x['event'] in ('interrupt','down','up','lighthouse-back','lighthouse-down','decision','submit','withoutOrigin','incomplete','error')],problems=[x for x in e if 'error' in x['event'] or x['event']=='incomplete'])
 downloads={p.name:hashfile(p) for p in sorted(d.glob('download-*'))}
 out['downloads']=downloads
 if 'A' in tags:
  jobs={x['tag']:x['data'][0]for x in o if x['op']=='coop.list' and x['data']}
  j=jobs['A']
  out.update(job=j['id'],phase={tag:v['phase'] for tag,v in jobs.items()},headers=j['parties'],versions=j.get('versions')or[],submissionCount=sum(x.get('op')=='coop.start'for x in e),sameId=all(v['id']==j['id']for v in jobs.values()),files=[f['Name']for f in j['files']or[]])
  out['agreed']=len(tags)==len(jobs) and out['sameId'] and out['submissionCount']==1 and set(out['phase'].values())=={'done'} and bool(downloads) and downloads=={'download-'+f['Name']:f['Hash']for f in j['files']or[]}
  out['alternateDownloads']={p.name:hashfile(p)for p in sorted(d.glob("version-*"))}
  out['versionsVerified']=out['alternateDownloads']=={'version-'+f['Name']:f['Hash']for f in out['versions']}
  out['expectedFiles']=2 if d.name.startswith(('dual','review'))else 1
  out['usable']=out['agreed'] and out['versionsVerified'] and len(downloads)==out['expectedFiles'] and len(set(downloads.values()))==len(downloads)
  if d.name.startswith('review') and downloads:
   csv=next((p for p in d.glob('download-*.csv')),None)
   txt='\n'.join(p.read_text('utf-8-sig')for p in d.glob('download-*.md')).lower().replace(',','')
   for zip_path in d.glob('download-*.zip'):
    with zipfile.ZipFile(zip_path)as z:
     out['packed']={n:hashlib.sha256(z.read(n)).hexdigest()for n in z.namelist()}
     txt+=''.join(z.read(n).decode('utf-8-sig')for n in z.namelist() if n.endswith('.md')).lower().replace(',','')
   out['receipt']={'hash':csv is not None and hashfile(csv)in txt,'bytes':csv is not None and str(csv.stat().st_size)in txt,'name':csv is not None and csv.name[9:].lower()in txt}
   out['usable']=out['usable'] and any(n.endswith('.md') for n in downloads) and all(out['receipt'].values()) and '207' in txt and re.search(r'(?<![0-9])9(?:\.00)?(?![0-9])',txt) is not None
  return out
 out['network']=net(d)
 out['uniqueViews']={label:len(set(tuple(m['edges'])for m in group.values()))for label,group in out['network'].items()}
 flows=[x for x in o if x['op']=='/api/flows']
 table={x['tag']:x['data']for x in flows}
 out['phase']={tag:[p['phase']for p in table.get(tag,[])]for tag in tags}
 out['job']=next(p['id']for rows in table.values()for p in rows)
 out['terminalSeconds']={tag:seconds(start,min(x['at']for x in flows if x['tag']==tag and any(p['phase']=='completed'for p in x['data'])))for tag in tags if any(x['tag']==tag and any(p['phase']=='completed' for p in x['data'])for x in flows)}
 out['distinctIds']=sorted(set(p['id'] for i in flows for p in i['data']))
 out['states']={tag:[list(x['data'][0].get('state',{}).values())if x['data'] else []for x in flows if x['tag']==tag]for tag in tags}
 rows=[p for vals in table.values() for p in vals]
 def canonical(p):
  data={k:p.get(k)for k in ('id','goal','revision','phase','steps','state','answer','creator','coordinator')}
  data['files']={k:[v.get('digest'),v.get('files')] for k,v in (p.get('deliveries')or{}).items()}
  return json.dumps(data,sort_keys=True,ensure_ascii=False)
 out['distinctTerminalViews']=len(set(map(canonical,rows)))
 out['localCoordinator']=rows[0].get('coordinator')==rows[0].get('creator')
 out['routes']=load(d/'routes.json') if (d/'routes.json').is_file()else{}
 out['maxHops']=max((len(x['route'])-1 for v in out['routes'].values()for x in v),default=0)
 out['saves']={t:[x['name']for x in e if x['event']=='saved' and x['tag']==t]for t in tags}
 manifest={tag:{n:downloads['download-'+tag+'-'+n]for n in names} for tag,names in out['saves'].items()}
 out['distinctManifests']=len(set(json.dumps(m,sort_keys=True) for m in manifest.values()))
 out['agreed']=all(out['phase'][t]==['completed']and manifest[t]and len(manifest[t])==len(out['saves'][t])for t in tags) and out['distinctTerminalViews']==out['distinctManifests']==len(out['distinctIds'])==1
 if d.name.startswith('leader'):out['chat833']=any('833' in str(x['data'].get('messages',[]))for x in o if x['op']=='/api/state' and x['tag']=='G')
 if d.name=='shop1':
  out['reproduced']=all(hashfile(d/'recheck'/n)==manifest['G'][n]for n in ('daily-report.md','ledger.csv'))
 out['chatMatches']=all(downloads['download-'+e['name']]==manifest['G'].get(e['name'])for e in events(d,'events') if e['event']=='download' and 'G'in manifest and 'download-'+e['name']in downloads)
 out['allStations']=len(out['network'].get('settled',{}))==len(tags) and all(g['devices']==len(tags) for g in out['network'].get('settled',{}).values())
 out['usable']=out['agreed'] and out['chatMatches'] and out['allStations'] and out.get('reproduced',True) and out.get('chat833',True) and out['uniqueViews'].get('settled')==1
 return out
runs={d.name:process(d)for d in sorted(D.iterdir())if d.is_dir()and (d/'events.jsonl').is_file() and events(d,'events')[-1]['event']in ('end','screenshot','error') and (any(r['event']=='error'for r in events(d,'events'))or events(d,'events')[-1]['event']=='end')}
tests={}
for name in ['core','dispatch4','race','final','handoff5','project-tree2','extra','checks5','race5','desk5','race6','handoff6','race7','records7','handoff7']:
 f=D/(name+'.log')
 if not f.is_file():continue
 t=f.read_text('utf-8-sig',errors='replace')
 tests[name]={k:sorted(set(re.findall('^--- '+k+r': (\w+)',t,re.M)))for k in ('PASS','SKIP','FAIL')}
 tests[name]['finished']=bool(re.search(r'^ok\s+',t,re.M))
overall=sorted(set(v for t in tests.values()for v in t['PASS']))
write(D/'audit.json',dict(runs=runs,suites=tests,passedDistinct=len(overall)))
for name,v in runs.items():print(name,v['agreed'],v['usable'],v.get('distinctTerminalViews'),v.get('maxHops'),v.get('uniqueViews',{}).get('settled'),len(v['downloads']),v.get('receipt',''))
print(len(overall),[(name,len(t['PASS']),len(t['SKIP']),t['FAIL'])for name,t in tests.items()])
