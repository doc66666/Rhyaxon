from pathlib import Path
from hashlib import sha256
from zipfile import ZipFile
import csv, json, re
D=Path(__file__).resolve().parent
def read(p):return p.read_text(encoding='utf-8-sig')
def load(p):return json.loads(read(p))
def stream(p):return list(map(json.loads,read(p).splitlines()))
def digest(p):return sha256(p.read_bytes()).hexdigest()
runs={}
fresh='before-review review restart books books-fixed decline shop'.split()
offline='before-versions history history-final history-markup project-before project-after'.split()
for name in fresh+offline+['before-draft','drafts','before-view','before-archive','before-history']:
 d=D/name
 es=stream(d/'events.jsonl')
 obs=stream(d/'observations.jsonl') if (d/'observations.jsonl').exists() else []
 usage={k:v for k,v in {e['tag']:e['data'].get('usage')for e in obs if e['op']=='/api/state'}.items()if v}
 row=runs[name]=dict(binary=es[0]['sha256'],first=es[0]['at'],last=es[-1]['at'],screenshots=len(list(d.glob('*.png'))),usage=usage if name in fresh else {},wire=[e['op'] for e in es if e['event']=='wire'],errors=[e['event'] for e in es if e['event'].endswith('error')])
 if name in ('before-view','before-archive','before-history'):
  row['harnessOnly']=True
  continue
 assert es[-1]['event']=='end' and (name=='project-before' or not row['errors']), (name,row['errors'])
 if name in fresh:
  assert sum(i.get('calls',0) for i in usage.values())>0
  assert es[0]['model']=='gpt-6.2-sol' and es[0]['effort']=='high'
  assert row['wire'].count('coop.accept')==2 and row['wire'].count('coop.start')==(4 if name=='decline' else 2)
  assert len([e for e in es if e['event']=='decision' and e['yes']])==2
 rec=load(d/'records.json')if(d/'records.json').exists()else{}
 if rec:row['phases']={t:[j['phase']for j in r['jobs']]for t,r in rec.items()}
 for e in es:
  if e['event']=='download':assert digest(d/e['file'])==e['sha']
 if name in ('before-review','books'):
  assert row['phases']['A']==['done','hung']
  row['blocked']=[p['answer'] for e in obs if e['tag']=='C' and e['op']=='/api/flows' for p in e['data'] if p['phase']=='blocked'][-1]
 if name in ('books','books-fixed','shop'):
  payload=[e['collab']for e in es if e.get('op')=='coop.start'][1]
  row['fixedAssignments']=[p['Role']for p in payload['Parties'] if p['Role']]
  assert bool(row['fixedAssignments'])==(name=='books')
 if name in ('review','restart','decline','books-fixed'):
  tag='B'if name=='decline' else 'C'
  assert row['phases']['A']==(['done','hung','done','hung'] if name=='decline'else ['done','done'])
  assert row['phases'][tag][-1]=='done'
  if name=='decline':
   assert not rec['A']['jobs'][-1]['inherited'] and not rec['A']['jobs'][-1]['contextCount']
   assert not rec['C']['inputs'] and row['phases']['C']==['left','left']
  if name=='restart':assert [e['event']for e in es if e['event']in ('down','up')]==['down','up']
  verified=[]
  for f in d.glob('original-*'):
   if f.suffix not in ('.md','.csv'):continue
   assert digest(f) in {x['sha']for x in rec[tag]['inputs']},f
   verified.append(digest(f))
  row['verifiedSources']=sorted(verified)
  old,new=[list(csv.reader(read(next(d.glob(t+'-*.csv'))).splitlines()))for t in ('original','revised')]
  ledger=name=='books-fixed'
  assert len(old)==(11 if ledger else 13) and len(new)==len(old)+(not ledger)
  assert old==[r[:4]for r in new[:len(old)]]
  assert all(len(r)==5 and int(r[4])==int(r[2])*int(r[3]) for r in new[1:len(old)])
  total=sum(int(r[2])*int(r[3]) for r in old[1:])
  qty=sum(int(r[2 if ledger else 3])for r in old[1:])
  if ledger:
   m1,m2=[read(next(d.glob(t+'-*.md')))for t in ('original','revised')]
   assert all(l in m2 for l in m1.splitlines()) and str(total) in m2 and str(qty) in m2
  else:assert int(new[-1][4])==total and int(new[-1][3])==qty
  row.update(lines=len(old)-1,units=qty,total=total)
 if name=='shop':
  assert row['phases']=={'A':['done','done'],'B':['done'],'C':['done']}
  codes=rec['A']['jobs']
  assert all('exit 0' in j['checks'][-1]for j in codes)
  keys={k:v for tree in codes[1]['seeds']for k,v in tree.items()}
  p,q=[next(d.glob(t+'-*.zip')) for t in ('original','revised')]
  with ZipFile(p)as z,ZipFile(q)as other:
   assert keys=={n:sha256(z.read(n)).hexdigest()for n in z.namelist()}
   assert z.namelist()==other.namelist()
   for s in ['73160428','纸渡拾页书摊']:
    assert all(s in f.read('README.md').decode()for f in (z,other))
  checks=load(d/'cli-check.json')
  assert len(checks)==18 and all(x['ok'] and x['expected']==x['actual'] and digest(d/x['zip'])==x['sha256'] for x in checks)
  row.update(cli=len(checks),verifiedSources=keys)
 if name in ('before-versions','history','history-final','history-markup'):
  v=next(e for e in es if e['event']=='expanded')
  back=next(e for e in es if e['event']=='returned')
  fixed=name!='before-versions'
  assert v['count']==2 and v['expanded']==2+int(fixed) and back['back']==fixed
  if fixed:
   j=rec['A']['jobs'][0]
   assert {e['sha']for e in es if e['event']=='download'}=={f['Hash']for f in j['files']+j['versions']}
   assert back['links']==3 and next(e['count']for e in es if e['event']=='collapsed')==2
 if name in ('before-draft','drafts'):
  texts=[e['text']for e in es if e['event']=='draft']
  a,b="订单编号脱敏后展示。","场地需要能容纳五十人。"
  assert texts==([a,a,b,'',a,a] if name=='drafts'else ['']*6)
 if name.startswith('project-'):
  e=next(e for e in es if e['event']=='continued')
  assert e['composer']==(name=='project-before')
  assert len(rec['A']['jobs'])==(1 if e['composer']else 2)
def passed(log):
 s=read(log)
 assert '\nPASS' in s and '--- FAIL' not in s and '--- SKIP' not in s,log
 return re.findall(r'^--- PASS: (\w+) ',s,re.M)
tests=sum([passed(D/('final-%d.log'%i))for i in range(4)],[])
assert len(tests)==len(set(tests))==56
station=read(D/'station-verified.log')
ui=read(D/'ui-d.log')
assert station.count("OK ")==31 and "OK read-only preview, stop and revocation" in station
assert ui.count("\nOK ")==230 and 'OK memory propagation' in ui
assert runs['history-markup']['binary']==read(D/'d.exe.sha').strip()
render=load(D/'history-markup'/'closed-A-ui.json')['text']
assert "本期净收益为 2,416 元。" in render and '**' not in render[render.rfind("本期净"):]
report=dict(runs=runs,station=station.count("OK "),tests=len(tests),race=len(passed(D/'race-final.log')),ui=ui.count('\nOK '),calls=sum(v['calls'] for r in runs.values()for v in r['usage'].values()),tokens=sum(v['tokens']for r in runs.values()for v in r['usage'].values()))
(D/'audit.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),'utf8')
print({k:v for k,v in report.items() if k!='runs'})
