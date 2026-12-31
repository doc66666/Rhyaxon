"""Run only on inspected local UI downloads, in an empty directory. No API calls."""
import random,sys,os,subprocess,shutil,tempfile,hashlib,json
from pathlib import Path
D=Path(__file__).resolve().parent
node=shutil.which('node')
def generate(rail,library):
 if library:
  yield []
  yield [dict(id=str(i),op=o,book=b,user=u,day=t)for i,(o,b,u,t)in enumerate([('borrow','a','u',0),('borrow','b','u',1),('borrow','c','u',1),('return','b','u',0),('return','a','v',1),('return','a','u',7),('return','b','u',9),('borrow','c','u',7),('return','c','u',46)])]
  for seed in range(16):
   r=random.Random(133700+seed);seq=[]
   for i in range(160):
    ident=str(i if r.random()>.14 else r.randrange(i+1))
    seq.append(dict(id=ident,op=r.choice(['borrow','return','return','unknown']),book='b'+str(r.randrange(8)),user='u'+str(r.randrange(3)),day=i+r.randrange(12)))
   yield seq
  return
 yield []
 if rail:
  yield [dict(id='a',op='buy',n=5,**{'from':'A','to':'C'}),dict(id='b',op='buy',n=1,**{'from':'B','to':'D'}),dict(id='b',op='refund',order='a'),dict(id='c',op='refund',order='a'),dict(id='d',op='refund',order='a'),dict(id='e',op='buy',n=4,**{'from':'B','to':'D'})]
 else:
  yield [dict(id=str(i),op=op,box='aa',at=t)for i,(op,t)in enumerate([('put',31),('get',30),('put',32),('get',62),('get',62)])]
  yield [dict(id=str(i),op=['put','get'][i%2],box='b',at=t) for i,t in enumerate(sum(([0,t]for t in (0,29,30,31,44,45,46,89,90,91,10000)),[]))]
 for seed in range(16):
  r=random.Random(123100+seed)
  seq=[]
  for i in range(128):
   key='id'+str(i if r.random()>.12 else r.randint(0,i))
   if rail:
    a,b=r.sample('ABCD',2)
    if r.random()<.8:a,b=sorted((a,b))
    if i>0 and r.random()<.38:seq.append(dict(id=key,op='refund',order='id'+str(r.randrange(i))))
    else:seq.append({'id':key,'op':'buy','from':a,'to':b,'n':r.randint(1,6)})
   else:seq.append(dict(id=key,op=r.choice(['get','put']),box='b'+str(r.randrange(8)),at=i*6+r.randint(0,30)))
  yield seq
def expected(events,rail,library):
 seen=set();active={};reject=income=count=0;left=[5]*3
 for v in events:
  i=v['id']
  if i in seen:continue
  seen.add(i)
  if library:
   b,u,t=v['book'],v['user'],v['day']
   if v['op']=='borrow' and b not in active and sum(x==u for x,_ in active.values())<2: active[b]=(u,t)
   elif v['op']=='return'and b in active and active[b][0]==u and t>=active[b][1]:
    count+=1;income+=max(0,min(20,(t-active.pop(b)[1]-7)*2))
   else: reject+=1
  elif rail:
   if v['op']=='refund':
    pair=active.pop(v['order'],None)
    if not pair:reject+=1;continue
    route,n=pair;n=-n
   else:
    route=range('ABCD'.index(v['from']),'ABCD'.index(v['to']));n=v['n']
    if not route or any(left[t]<n for t in route):reject+=1;continue
    active[i]=route,n
   for t in route:left[t]-=n;income+=12*n
  else:
   b=v['box'];t=v['at']
   if v['op']=='put':
    if b in active:reject+=1
    else:active[b]=t
   elif b not in active or active[b]>t:reject+=1
   else:
    delta=t-active.pop(b);count+=1;income+=min(10,2*max(0,(delta-16)//15))
 if library:return dict(open=len(active),returned=count,fee=income,rejected=reject)
 if rail:return dict(left=left,net=income,rejected=reject)
 return dict(open=len(active),picked=count,fee=income,rejected=reject)
def verify(name):
 d=D/name
 events=[json.loads(l)for l in (d/'events.jsonl').read_text(encoding='utf8').splitlines()]
 obs=[json.loads(l)for l in (d/'observations.jsonl').read_text(encoding='utf8').splitlines()]
 p=next(f for x in reversed(obs) if x['op']=='/api/flows' for f in x['data'] if f.get('project') and f['phase']=='completed')
 rail='票务' in p['goal'];library='图书馆' in p['goal']
 files=p['deliveries']['']['files']
 saved=[x for x in events if x['event']=='saved'and x['tag']==('G' if any(e.get('tag')=='G' for e in events)else 'X')]
 check={'sha256':{},'cases':[]}
 with tempfile.TemporaryDirectory() as tmp:
  for path in files:
   f=Path(tmp)/path
   assert f.resolve().is_relative_to(Path(tmp)) and f.name==path.split('/')[-1]
   rec,=[x for x in saved if x['name']==f.name]
   b=(d/rec['file']).read_bytes()
   assert hashlib.sha256(b).hexdigest()==rec['hash']
   check['sha256'][path]=rec['hash']
   f.parent.mkdir(parents=True,exist_ok=True)
   f.write_bytes(b)
  def launch(case):
   proc=subprocess.run([node,'--permission','--allow-fs-read=.', 'main.js'],input=json.dumps(case)+'\n',cwd=tmp,capture_output=True,timeout=12,encoding='utf8',env={k:os.environ[k] for k in ['SystemRoot','WINDIR','TEMP','TMP'] if k in os.environ})
   try:out=json.loads(proc.stdout)
   except ValueError:out=proc.stdout
   exp=expected(case,rail,library)
   return {'input':case,'records':len(case),'expected':exp,'actual':out,'exit':proc.returncode,'stderr':proc.stderr[:200],'pass':proc.returncode==0 and len(proc.stdout.strip().splitlines())==1 and isinstance(out,dict) and all(out.get(k)==v for k,v in exp.items())}
  check['cases']=[launch(x)for x in generate(rail,library)]
 (d/'checks.json').write_text(json.dumps(check,indent=2,ensure_ascii=False),encoding='utf8')
 print(name,sum(x['pass']for x in check['cases']),len(check['cases']))
 assert all(x['pass']for x in check['cases'])
for arg in sys.argv[1:]:verify(arg)
