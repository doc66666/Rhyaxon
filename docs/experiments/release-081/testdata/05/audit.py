"""Pure offline audit. Readonly observations, receipts and UI downloads."""
from pathlib import Path
import collections,json,hashlib,re
from datetime import datetime
D=Path(__file__).resolve().parent
def read(f):return json.loads(f.read_text('utf-8-sig'))
def stream(f):return [json.loads(s)for s in f.read_text('utf-8-sig').splitlines()]
def sha(b):return hashlib.sha256(b).hexdigest()
def ms(s):return datetime.fromisoformat(s.replace("Z","+00:00")).timestamp()
def audit(d):
 ev=stream(d/'events.jsonl');obs=stream(d/'observations.jsonl')
 def find(event):return next((e for e in ev if e['event']==event),{})
 def at(e):return ms(e['at'])
 down=find('down');up=find('up');cut=find('interrupt');start=find('submit')
 victim=down.get("tag");tags=sorted(e['tag']for e in ev if e['event']=='ready')
 online=[k for k in tags if up or k!=victim]
 names={e['draft']['name']:e['tag'] for e in ev if e['event']=='ready'}
 ids={u:names.get(n,n) for m in sorted(d.glob('baseline-*-map.json'))for u,n in read(m)['labels'].items() if u}
 rec=read(d/'records.json');links=read(d/'routes.json')
 def seconds(e):return round(at(e)-at(down),3) if e and down else None
 flows=[x for x in obs if x['op']=='/api/flows'and x['data']]
 final={x['tag']:x['data'][0]for x in flows if x['tag']in online}
 proj=next(iter(final.values()),{})
 old=next((p for p in rec['plans']if p['term']==1),{})
 current=next((p for p in rec['plans']if p['term']==2),{})
 leader2=next((e for e in flows if e['data'][0].get('term')==2),{})
 original=next((x['data'][0]for x in flows if x['data'][0].get('term')==1),{})
 presented={x['tag']:x['data'] for x in obs if x['op']=='/api/state'}
 counts=collections.Counter()
 for x in obs:
  if x['op']=='/api/state':
   u=x['data'].get('usage')or{}
   for k in ['calls','tokens','reported']:counts[x['tag'],k]=max(counts[x['tag'],k],u.get(k,0))
 chats={k:[m.get('role')for m in v.get('messages')or[]]for k,v in presented.items()}
 wire=[e.get('op')for e in ev if e['event']=='wire']
 messages=presented.get(start['tag'],{}).get('messages')or[]
 states={k:v.get('phase')for k,v in final.items()}
 saved=collections.defaultdict(dict);errors=[]
 def require(test,msg):
  if not test:errors.append(msg)
 def step(x):return (x.get('term'),x.get('coordinator'))
 for e in ev:
  if e['event']=='saved':
   require(sha((d/e['file']).read_bytes())==e['hash'],'file hash')
   key=e['name'];require(key not in saved[e['tag']],'duplicate file')
   saved[e['tag']][key]=e['hash']
 paths=(proj.get('deliveries')or{}).get('',{})
 pathsToHashes=read(d/'checks.json')if (d/'checks.json').is_file()else {}
 expected=pathsToHashes.get('sha256',{})
 cases=pathsToHashes.get('cases',[])
 require(all(e['op'] in ('register','model','create','join','finish','renew')and(e['op']=='model' or at(e)<at(start)) for e in ev if e['event']=='configuration'),'configuration scope')
 require(wire==['plan'] and ev[-1]['event']=='end','user actions')
 require(set(rec['models'])==set(tags)and all(m['model']==m['workerModel']==ev[0]['model']and m['effort']=='high'for m in rec['models'].values()),'model mismatch')
 require(len([e for e in ev if e['event']=='submit'])==1,'submit count')
 require(victim and ids.get(original.get('coordinator'))==victim and cut and 0<len(cut['partial'])<len(proj['steps']),'coordinator interrupted while running')
 require(len({p['id']for x in flows for p in x['data']})==1 and all(len(x['data'])==1 for x in flows),'duplicate plan')
 require(set(online)==set(final) and all(v=='completed'for v in states.values()),'completion')
 require(leader2 and proj.get('term')==2 and proj.get('former')==original.get('coordinator') and proj['coordinator']==proj['home']!=proj['former'],'successor')
 require(len(rec['witness'])==1 and rec['witness'][0]['published']==proj.get('revision')==1 and rec['witness'][0]['term']==2 and rec['witness'][0]['tag']==ids.get(proj.get('coordinator')) and not rec['witness'][0]['moving'],'publication')
 require(len([p for p in rec['plans'] if p['phase']=='completed'])==1,'one coordinator completion')
 if start['tag'] not in online:
  require(len(messages)==1 and messages[0]['text']==start['text'],'offline request')
 else:require(len(messages)==2 and messages[0]['text']==start['text'] and messages[1]['role']=='assistant'and bool(messages[1]['text']),'submitter conversation')
 for k in ('answer','id','steps','state','applied','partial','required','coordinator','term','revision','checks','updated','round'):
  require(len({json.dumps(v.get(k),sort_keys=True)for v in final.values()})==1,'disagreement '+k)
 require(proj.get('applied')==proj.get('required') and all(x=='completed'for x in proj.get('state',{}).values()),'all steps')
 require(bool(paths)and set(expected)==set(paths.get('files',[]))and all({Path(n).name:h for n,h in expected.items()}==saved.get(tag) for tag in online),'downloads')
 require(all((v.get('deliveries')or{}).get('',{}).get('digest')==paths.get('digest')for v in final.values()),'digest mismatch')
 require(bool(cases)and all(x['pass'] and x['exit']==0 and isinstance(x['actual'],dict) and all(x['actual'].get(k)==val for k,val in x['expected'].items())for x in cases),'acceptance')
 require(bool(current)and bool(old)and len(old['files'])==len(old['partial'])and len(current['files'])==len(proj['steps'])and all(old['files'][k]==current.get('files',{}).get(k)for k in old.get('files',{})),'checkpoint coverage or content')
 paths2={k:x['route'] for k,v in links.items() for x in v if x['id']==proj.get('id')and x['phase']=='completed'}
 out=collections.defaultdict(set)
 phases={}
 rollback=[];done={};after=[];seen=set()
 for e in flows:
  p=e['data'][0];tag=e['tag'];term=p.get('term')or 0
  if term:out[term].add(p['coordinator'])
  if term<phases.get(tag,0):rollback.append([tag,e['at']])
  phases[tag]=term
  if down and tag==victim and at(e)>at(down):after.append([term,p['phase'],e['at']])
  if p['phase']=='completed'and tag in online:done.setdefault(tag,seconds(e))
  if p['phase']=='completed':seen.add((p['id'],term,p.get('revision'),(p.get('deliveries')or{}).get('',{}).get('digest')))
 require(not rollback and all(len(z)==1 for z in out.values()),'rollback / fork')
 require(len(seen)==1 and bool(paths.get('digest')),'one result')
 if up and current:require(bool(after)and all(t==2 for t,_,_ in after),'rejoined leader saw stale term')
 usage=[(at(x),x['data']['usage']['calls']) for x in obs if x['op']=='/api/state'and x['tag']==victim]
 extra=None
 if up and usage and usage[-1][1]>0:
  before=max([n for t,n in usage if t<at(down)]or[0])
  extra=usage[-1][1]-before
  require(extra==0,'extra local calls after return')
 history=current.get('events',[])
 inherited=[s.split(' · ')[0]for s in history if '未重发' in s]
 requeue=[s for s in history if '重新排队' in s]
 dispatch=[s for s in history if '准备派发' in s]
 conflict=[k for k in old.get('partial',[])+inherited if any(s.startswith(k+' ')for s in dispatch)]
 require(not conflict,'replayed committed step')
 require(set(saved)==set(online) and len(expected)==len({Path(n).name for n in expected}),'complete file coverage')
 topo={}
 for phase in ['baseline','active','back','settled']:
  maps=sorted(d.glob(phase+'-*-map.json'))
  if not maps:continue
  peers={m.stem.split('-')[1]for m in maps};edges=set()
  for m in maps:
   name=m.stem.split('-')[1]
   for a,b,status in read(m)['pairs']:
    if status!='connected':continue
    u,v=ids.get(a,name),ids.get(b,name)
    if u!=v and u in peers and v in peers:edges.add(''.join(sorted([u,v])))
  topo[phase]=dict(devices=len(peers),observed=sorted(edges),completeGraph=len(peers)*(len(peers)-1)//2)
 passed=[int(t)for x in proj.get('checks',[])for t in re.findall(r'# pass (\d+)',x)]
 return dict(postReturnCalls=extra,submitterOnline=start["tag"] in online,passAll=not errors,exceptions=errors,scenario=start['scenario'],input=start['text'],build=ev[0],wire=wire,calls={k:sum(counts[t,k] for t in tags) for k in ['calls','tokens','reported']},start=start['at'],outage=down.get('at'),nodes=len(tags),creator=start['tag'],cut=len(cut.get('partial',[])),steps=len(proj.get('steps',[])),old=victim,successor=ids.get(proj.get('coordinator')),firstNewTerm=seconds(leader2),rejoin=seconds(up),oldFirst=after[:1],oldTerms=sorted(set(p[0]for p in after)),elapsed=seconds(ev[-1]),firstCompleteByTag=done,states=states,turns=chats,publication=rec['witness'],checkpoints=old.get('partial',[]),inFlight=old.get('pending',[]),inherited=inherited,requeued=requeue,conflict=conflict,rollback=rollback,results=len(seen),routes=paths2,topology=topo,files=len(expected),digest=paths.get('digest'),saved=sum(map(len,saved.values())),testPass=passed,vectors=len(cases),passed=sum(v['pass']for v in cases))
runs={}
for d in sorted(D.iterdir()):
 if d.is_dir() and (d/'records.json').exists():
  v=runs[d.name]=audit(d)
  print(d.name,v['passAll'],v['exceptions'],v['firstNewTerm'],v['rejoin'],max(v['firstCompleteByTag'].values(),default=None),v['saved'],len(v['topology'].get('settled',{}).get('observed',[])),v['calls']['calls'])
(D/'audit.json').write_text(json.dumps(dict(runs=runs),ensure_ascii=False,indent=2,sort_keys=True),encoding='utf8')
