from pathlib import Path
import re, csv, json, hashlib, collections, statistics
from datetime import datetime
D=Path(__file__).resolve().parent
def events(k,f='events'):
 return [json.loads(line) for line in (D/k/(f+'.jsonl')).read_text(encoding='utf-8-sig').splitlines() if line]
def item(p):return json.loads(p.read_text(encoding='utf-8-sig'))
def interval(a,b):return round((datetime.fromisoformat(b['at'])-datetime.fromisoformat(a['at'])).total_seconds(),3)
def digest(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def artifact(k,p):
 text=p.read_text(encoding='utf-8-sig').replace('−','-').replace('－','-')
 if p.suffix=='.md':
  v=text.replace(',','')
  for n in [40,75,135,51,47,300,301]+[a*m-b for m in (40,75,135) for a,b in ((55,2800),(54,2500))]:
   assert str(n) in v,(p,n)
  return '场地利润、两个保本点和切换点'
 rows=list(csv.reader(text.splitlines()))
 def numbers(row):
  out=[]
  for c in row:
   try:out.append(round(float(c.strip(' \t%元').replace(',','')),3))
   except ValueError:pass
  return out
 def check(numbers_wanted):
  assert any(all(n in numbers(row) for n in numbers_wanted) for row in rows),(p,numbers_wanted)
 if k.startswith('canopy'):
  for total,loan in [(420,153),(260,107),(350,148)]:check([total,loan,total-loan,round(loan*100/total,2)])
  check([1030,408,622])
  return '馆藏、借出、在架和借出率'
 if k in ('busy0','offline0'):
  check([171,168,-3,-37.5]);check([128,132,4,65]);check([27.5]);check([102.5])
  return '库存净额、绝对额及两仓数据'
 for n in (4000,7500,9000,12500):
  a=1800+n*.08;b=900+n*.2
  check([n,a,b,n-a,n-b])
 return '市集四档场地费用与扣费后收入'
def maps(k,ev):
 result={}
 for s in (z for z in ev if z['event']=='sampling'):
  label=s['label']
  groups={};labels={};counts={};unconfirmed={};spans={}
  for p in sorted((D/k).glob(label+'-*-map.json')):
   tag=p.name.split('-')[1];o=item(p)
   labels[tag]=o['nodes'];counts[tag]=len(o['nodes'])
   unconfirmed[tag]=[n.split('\n')[0]for n in o['nodes'] if any(t in n for t in ['等待回应','待验证','暂不可达','确认连接'])]
   if 'pairs' not in o:continue
   pairs=sorted(set(tuple(sorted((o['labels'][a],o['labels'][b])))for a,b,c in o['pairs'] if c and c.strip()!='available'))
   pairs=tuple(pairs)
   groups.setdefault(pairs,[]).append(tag)
   graph=collections.defaultdict(set)
   for a,b in pairs:graph[a].add(b);graph[b].add(a)
   span=set([o['labels']['']]);todo=list(span)
   while todo:
    for b in graph[todo.pop()]-span:todo.append(b);span.add(b)
   spans[tag]=len(span)
  result[label]=dict(time=s['at'],nodes=counts,unconfirmed=unconfirmed,components=spans,observations=[dict(observers=t,edges=g,count=len(g)) for g,t in groups.items()])
  if label=='settled' and k!='canopy0':
   assert len(groups)==1 and set(counts.values())=={len(s['tags'])} and set(spans.values())=={len(s['tags'])} and len(counts)==len(s['tags']),(k,counts,spans)
  if k=='outage2' and label.startswith('cut') and int(label[3:])>=12:
   assert len(groups)==1 and set(spans.values())=={7},(k,label,spans)
 return result
def audit(k):
 ev=events(k);obs=events(k,'observations')
 meta=next(e for e in ev if e['event']=='build')
 revision='round9' if k[-1]=='0' else 'r'+k[-1]
 assert meta['sha256']==(D/(revision+'.exe.sha')).read_text().strip().lower()
 assert all(e['op'] in {'create','finish','renew','join','register','model','status'}for e in ev if e['event']=='configuration')
 wires=[e for e in ev if e['event']=='wire']
 submits=[e for e in ev if e['event']=='submit']
 assert len(submits)==(0 if k=='outage2' else 1)
 cards=[e for e in ev if e['event']=='card-visible']
 assert all(e['inViewport'] for e in cards)
 assert all(not p.get('Role') and not p.get('Preference') for e in wires if e.get('op')=='coop.start' for p in e['collab']['Parties'])
 phases={};ids=set();starts={};jobs={};paths={}
 for o in obs:
  if o['op'] not in ('coop.list','/api/flows'):continue
  for a in (o['data'] or []):
   if o['op']=='coop.list':
    jobs[o['tag']]=a;ids.add(a['id'])
   else:
    paths[o['tag']]=a.get('events',[])
    starts.setdefault(o['tag'],o)
   line=phases.setdefault(o['op']+' '+o['tag'],[])
   if not line or line[-1][1]!=a['phase']:line.append([o['at'],a['phase']])
 assert len(ids)<=1,(k,ids)
 repro=k in {'origin0','receiver0','decline1','late2','leader4'}
 assert (ev[-1]['event']=='end')!=repro,(k,ev[-1])
 checks=[]
 docs=list((D/k).glob("download-*"))
 for p in docs:
  checks.append([p.name,digest(p),artifact(k,p)])
 if jobs and not repro:
  if k.startswith(('decline','receipt')):
   r=[x for x in ev if x['event']=='reconnect'][-1]
   assert jobs['C']['phase']=='stopped' and r['accept']==0,(k,r)
  else:
   assert docs and all(j['phase']=='done' for j in jobs.values()),(k,list(jobs))
   assert {i['Hash'] for i in jobs['A']['files']}=={digest(p) for p in docs}
   assert len(cards)==len(jobs)-1
 if k=='decline1':assert [e['accept']for e in ev if e['event']=='reconnect'][-1]==1
 if k in ('origin0','receiver0','late2'):assert jobs['A']['phase']=='hung'
 if k=='leader4':assert not starts and any(e['event']=='http-error' and e['op']=='plan' for e in ev)
 if k.startswith(('leader','healthy','canopy')) and not repro:
  viewer='X' if k.startswith('canopy') else 'G'
  assert docs and '833' in item(D/k/f'answer-{viewer}-ui.json')['text']
  assert phases['/api/flows '+viewer][-1][1]=='completed'
 times={t:interval(submits[0],x)for t,x in starts.items()}if submits else {}
 return dict(model=meta,binary=revision,classification='故障复现' if repro else '通过',begin=ev[0]['at'],end=ev[-1]['at'],shots=len(list((D/k).glob('*.png'))),cards=len(cards),clientActions=[w['op'] for w in wires],firstFlowSec=times,phases=phases,terminal={t:j['phase']for t,j in jobs.items()},artifacts=checks,maps=maps(k,ev),flowEvents=paths)
allruns={}
for p in sorted(D.glob('*/events.jsonl')):
 k=p.parent.name
 try:allruns[k]=audit(k)
 except Exception as e:print('CHECK',k,str(e)[:145])
suites={};cases=set()
for f in ['transport','faults','recheck','final','dispatch','dispatch-final','paths','path-reverse','path-mux']:
 raw=(D/(f+'.log')).read_text(encoding="utf-8-sig")
 passed=re.findall(r'^--- PASS: (\w+)',raw,re.M)
 cases.update(passed)
 suites[f]=dict(passed=len(passed),skipped=re.findall(r'^--- SKIP: (\w+)',raw,re.M),failed=re.findall(r'^--- FAIL: (\w+)',raw,re.M),finished=bool(re.findall(r'^ok\s',raw,re.M)))
report=dict(runs=allruns,suites=suites,uniqueTestNames=len(cases))
for src in ['paths','path-reverse']:
 phases=collections.defaultdict(list)
 for flag,phase,route,n in re.findall(r'adaptive=(\w+) step=\d+ phase=(\w+) route=(\w+) us=(\d+)',(D/(src+'.log')).read_text()):
  phases[flag+' '+phase].append((route,int(n)))
 report[src]={k:dict(counts=dict(collections.Counter(x[0] for x in l)),median_ms=round(statistics.median(x[1] for x in l)/1000,1))for k,l in phases.items()}
(D/'audit.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),encoding='utf8')
print(len(allruns),'runs',sum(z['shots']for z in allruns.values()),'shots',sum(len(z['artifacts'])for z in allruns.values()),'downloads',len(cases),'test names')
assert len(allruns)==len(list(D.glob('*/events.jsonl'))) and all(z['finished'] and not z['failed'] for z in suites.values())
