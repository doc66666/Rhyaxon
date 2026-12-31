"""Offline consistency checks for the UI samples. Never controls the clients."""
from pathlib import Path
import json, hashlib,datetime,collections
D=Path(__file__).resolve().parent
def read(p):return json.loads(p.read_text('utf-8-sig'))
def seq(p):return [json.loads(line)for line in p.read_text('utf-8-sig').splitlines()]
def dt(x):return datetime.datetime.fromisoformat(x['at'].replace('Z','+00:00'))
runs={}
for name in ['restart','dialogue','interleave','after']:
 d=D/name
 ev=seq(d/'events.jsonl');obs=seq(d/'observations.jsonl')
 def allof(event):return [x for x in ev if x['event']==event]
 def first(event):return allof(event)[0]
 assert ev[-1]['event']=='end'and not [x for x in ev if 'error'in x['event']or x['event']in('no-cut','no-election','sync-miss','incomplete')]
 tags=sorted(o['tag']for o in allof('ready'))
 assert len(tags)==dict(restart=5,after=6,interleave=3,dialogue=1)[name]
 live=[t for t in tags if not(name=='after'and t=='X')]
 def latest(op):return {x['tag']:x['data']for x in obs if x['op']==op}
 states=latest('/api/state'); flows=latest('/api/flows')
 usage={t:states[t].get('usage',{})for t in tags}
 assert sum(v.get('calls',0)for v in usage.values())>0
 cli=first('build')
 assert cli['sha256']==(D/('b.exe.sha'if name=='after'else'a.exe.sha')).read_text('utf-8-sig').strip()
 records=read(d/'records.json')
 checks=read(d/'checks.json')
 assert all(x['pass']for x in checks['cases'])
 expected={Path(k).name:v for k,v in checks['sha256'].items()}
 views=[];graphs=[];leaders=[];completed=[]
 for tag in live:
  plans=flows[tag]
  assert len(plans)==(2 if name=='interleave'else 1)
  assert all(p['phase']=='completed' for p in plans)
  p,=[p for p in plans if p.get('project')]
  result=p['deliveries']['']
  assert sorted(result['files'])==sorted(checks['sha256'])
  assert len(p['partial'])==len(p['steps'])and set(p['state'].values())=={'completed'}
  views.append([(q['id'],q.get('term'),q.get('revision'),q.get('coordinator'),q['phase'],q['state'],q['partial'],(q.get('deliveries')or{}).get('',{}).get('digest')) for q in sorted(plans,key=lambda q:q['id'])])
  saved={}
  for e in allof('saved'):
   if e['tag']!=tag:continue
   assert e['name']not in saved
   h=hashlib.sha256((d/e['file']).read_bytes()).hexdigest()
   assert h==e['hash']
   saved[e['name']]=h
  assert saved==expected,tag
  card=read(d/('project-'+tag+'-ui.json'))['text']
  assert all(k in card for k in saved) and '已完成'in card
  o=read(d/('settled-'+tag+'-map.json'));l=o['labels']
  edges=sorted(tuple(sorted([l[a],l[b]]))for a,b,k in o['pairs'] if k and k.strip() in ('connected','reported'))
  assert len(l)==len(tags) and len(set(edges))==len(edges)
  graphs.append((sorted(l.values()),edges))
  if name=='after':
   assert any('远洋'in t and '暂不可达'in t for t in o['nodes'])and all('远洋'not in edge for edge in edges)
  completed.append(next(x for x in obs if x['tag']==tag and x['op']=='/api/flows' and any(p['id']==row['id'] and row['phase']=='completed'and (row.get('deliveries')or{}).get('',{}).get('digest')==result['digest'] for row in x['data'])))
 assert all(v==views[0]for v in views),name
 assert all(g==graphs[0]for g in graphs),name
 if len(live)>1:
  w,=[x for x in records['witness']if x['id']==p['id']]
  assert w['published']==p['revision'] and w['phase']=='completed'and w['term']==p['term']
 if name!='after':
  messages=states['X']['messages']
  for msg in [x for x in messages if x['role']=='user']:
   assert len([x for x in messages if x.get('reply')==msg['id'] and x['role']=='assistant'])==1
 if name in ('dialogue','interleave'):
  assert first('paused')['id']==p['id']==first('resume')['id']
  assert len(allof('chat'))==2 and all(str(k)in x['answer']for x,k in zip(allof('chat'),[39,41]))
  if name=='interleave':
   assert first('parallel')['stillPaused']and first('parallel')['other']!=p['id']
   assert all(t in next(x for x in plans if not x.get('project'))['answer']for t in ('5','10'))
 if name in ('restart','after'):
  assert len(allof('up'))==(1 if name=='restart' else 0)
  assert p['term']==2 and p['former']!=p['coordinator']
  leader,=[x for x in records['plans']if x.get('term')==2]
  leaders=leader['events'][:3]
  assert any('未重发'in x for x in leaders)
 times=[dt(e) for e in completed]
 runs[name]=dict(live=live,model=cli['model'],effort=cli['effort'],build=cli['sha256'],edges=graphs[0][1],nodes=graphs[0][0],calls=sum(x.get('calls',0)for x in usage.values()),usage=usage,task=p['id'],goal=first('submit')['text'],term=p.get('term'),steps=len(p['steps']),digest=result['digest'],files=len(saved),downloads=len(live)*len(saved),cases=len(checks['cases']),records=sum(c['records'] for c in checks['cases']),turnMs=[x['ms']for x in allof('chat')],leaders=leaders,syncSample=round((max(times)-min(times)).total_seconds(),3),seconds=round((max(times)-dt(first('submit'))).total_seconds(),2),takeoverSample=round((dt(first('election'))-dt(first('down'))).total_seconds(),3)if leaders else None)
 print(name,'OK',[(k,runs[name][k])for k in ['calls','downloads','cases','records','seconds','syncSample','turnMs','takeoverSample']])
(D/'audit.json').write_text(json.dumps(dict(runs=runs),indent=2,ensure_ascii=False),encoding='utf8')
