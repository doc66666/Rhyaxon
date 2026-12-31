"""Reconstruct results from UI observations & downloads. No running client required."""
import json,re,hashlib,zipfile,datetime,sys
from pathlib import Path
D=Path(__file__).resolve().parent
def read(p):return p.read_text('utf-8-sig')
def js(p):return json.loads(read(p))
def sha(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def delta(a,b):return round((datetime.datetime.fromisoformat(b.replace('Z','+00:00'))-datetime.datetime.fromisoformat(a.replace('Z','+00:00'))).total_seconds(),3)
def inspect(n):
 d=D/n
 def lines(k):return list(map(json.loads,read(d/(k+'.jsonl')).splitlines()))
 es=lines('events');obs=lines('observations')
 def events(k):return [e for e in es if e['event']==k]
 def wire(k):return [e for e in events('wire') if e['op']=='coop.'+k]
 b=es[0];assert b['event']=='build' and (es[-1]['event']=='end' or n=='clarify-combo')
 version,=[f.name.split('.')[0]for f in D.glob('*.exe.sha') if read(f).strip().lower()==b['sha256']]
 assert b['effort']=='high' and b['model'].startswith('gpt')
 assert bool(events('error'))==(n=='clarify-combo') and not events('js-error')
 assert not events('capture-error') and not events('http-error')
 assert all(e['op']in ['register','model','create','finish','status','renew','join'] and e['status']==200 for e in events('configuration'))
 assert len(wire('start'))==1
 jobs=js(d/'records.json');a=jobs['A'];notes=a['notes']
 assert len(set(e['via'] for e in events('ready')))==len(events('ready')) and set(jobs)<={e['tag']for e in events('ready')}
 assert len({j['id'] for j in jobs.values()})==1
 assert sorted(notes)==sorted(e['request']['Text']for e in wire('add'))
 assert all(j['notes']==notes and j['phase']==a['phase'] for j in jobs.values() if j['phase']!='left')
 us={o['tag']:o['data']['usage'] for o in obs if o['op']=='/api/state' and o['data'].get('usage')}
 data={k:sum(u.get(k,0) for u in us.values())for k in ('calls','tokens','reported','cacheHit')}
 assert data['calls']>0
 timeline=[(o['at'],j['phase'],len(j['notes'] or []))for o in obs if o['op']=='coop.list'and o['tag']=='A' for j in o['data'] if j['id']==a['id']]
 review=sorted(set(x[2]for x in timeline if x[1]=='review'))
 if n=='clarify-combo':
  assert not events('download') and events('up') and 'privateMessages' in events('error')[0]['err']
  assert not js(d/'acceptance.json')
  data.update(version=version,build=b['sha256'],start=b['at'],duration=delta(b['at'],es[-1]['at']),phase='interrupted',reason=events('error')[0]['err'].splitlines()[0],screens=len(list(d.glob('*.png'))),nodes=len(jobs),notes=notes,review=review,commands=[],authors=[e['tag']for e in wire('add')],checks=0,accepts=[x['tag']for x in wire('accept')],downloads=[])
  return data
 scopes=js(d/'acceptance.json');trace=scopes[-1]['records']
 task=json.loads(trace[0].split(' · ',1)[1]);assert task['acceptance']=={'goal':a['goal'],'changes':notes}
 assert not (set(task)-{'acceptance','files','runtime'})
 commands=[r[len('run_command · '):].splitlines()[0] for r in trace if r.startswith('run_command · ')]
 assert any(' exit 0' in s and s!='node --test exit 0' for s in commands)
 data.update(version=version,build=b['sha256'],start=b['at'],duration=delta(b['at'],es[-1]['at']),phase=a['phase'],reason=a['reason'],screens=len(list(d.glob('*.png'))),nodes=len(jobs),notes=notes,review=review,commands=commands,authors=[e['tag']for e in wire('add')],checks=len(a['checks']),accepts=[x['tag']for x in wire('accept')])
 if events('down'):
  down,=events('down');up,=events('up')
  assert any(down['at']<x['at']<up['at'] for x in wire('add'))
  data['offline']=delta(down['at'],up['at'])
 if wire('replace'):
  assert len(wire('replace'))==len(wire('exit'))==1 and jobs['B']['phase']=='left'
  with zipfile.ZipFile(d/'checkpoint.zip') as z:seed={p:hashlib.sha256(z.read(p)).hexdigest() for p in z.namelist()}
  assert seed and seed==jobs['B']['reports'][1]['tree'] and a['moves'][-1]['Files']==len(seed)
  # A successor can begin another pass after a new amendment. Its last seed
  # belongs to that pass, not the point at which the original author left.
  for tag in ['C','A']:
   rows=[j['reports'][1] for o in obs if o['op']=='coop.list' and o['tag']==tag and o['at']>=wire('exit')[0]['at'] for j in o['data'] if j['id']==a['id'] and j['reports'][1]['state'] in ('running','done') and j['reports'][1].get('code')]
   assert rows and rows[0]['code']==seed,(n,tag,'handoff')
   last=jobs[tag]['reports'][1]['seed']
   assert last==jobs['C']['reports'][1]['seed'] and any(z['code']==last for z in rows),(n,tag,'last pass')
  data['passes']=[x['Version'] for x in jobs['C']['starts'] if x['Slot']==1]
  data['inherited']=sorted(seed)
 if n in ('late','argv'):
  assert review==[1,2] and any(x[1:] == ('review',1) and x[0]<wire('add')[-1]['at'] for x in timeline)
  assert not any(x[1]=='done' and x[2]<2 for x in timeline)
 if n=='clarify-combined':
  assert '减免暂改为 26 元' in js(d/'updated-after-restart-B-ui.json')['text']
  assert len(notes)==4 and data['inherited']
 if n=='argv':
  assert any(x.startswith('node main.js 2350 far vip exit 0')for x in commands)
  assert all('不支持此参数' not in x for x in commands)
 if n=='ledger':
  assert sorted(data['authors'])==['A','B','C']
  data['spread']=delta(wire('add')[0]['at'],wire('add')[-1]['at'])
 downloads=events('download')
 for e in downloads:assert sha(d/e['file'])==e['sha']
 data['downloads']=[x['file'] for x in downloads]
 if a['phase']=='done':
  assert '独立验收 · 通过' in a['checks'][-1] and sum('独立验收 · 通过' in t for t in a['checks'])==1
  assert all(r['state']=='done' and r['version']==len(notes) for r in a['reports'])
  assert len(downloads)==2
  md,=[f for f in data['downloads'] if f.endswith('.md')]
  assert a['checks'][-1] in read(d/md)
  v=js(d/'cli-check.json')
  assert v['zip'] in data['downloads'] and v['sha256']==sha(d/v['zip'])
  with zipfile.ZipFile(d/v['zip'])as z:
   tree={p:hashlib.sha256(z.read(p)).hexdigest()for p in z.namelist()}
   assert len(tree)==len(z.namelist()) and tree=={p:h for r in a['reports']for p,h in r['tree'].items()} and sorted(tree)==sorted(task['files'])
  checks=v['checks']
  assert checks and all(x['ok'] and (x['code']==2 if x['expected'] is None else x['code']==0 and x['expected']==x['output']) for x in checks)
  data.update(files=sorted(tree),cli=len(checks),invalid=sum(x['expected'] is None for x in checks))
 else:
  assert a['phase']=='hung' and not downloads and '成功实测记录'in a['reason'] and any(x.startswith('remove_file ·')for x in trace)
 return data
if __name__=='__main__':
 cases=sys.argv[1:] or ['clarify','outage','clarify-fixed','outage-fixed','late','ledger','argv','clarify-combo','clarify-combined']
 runs={}
 for n in cases:
  print(n,flush=True);runs[n]=inspect(n)
 if sys.argv[1:]:sys.exit()
 tests={}
 for name in ['final-0','final-1','final-2','final-3','race','args','literal']:
  text=read(D/(name+'.log'))
  assert 'PASS' in text and not re.search(r'^--- (FAIL|SKIP):|^FAIL|DATA RACE',text,re.M),name
  tests[name]=re.findall(r'^--- PASS: (Test\w+) ',text,re.M)
  assert tests[name]
 full=sum([tests['final-'+str(i)]for i in range(4)],[])
 assert len(full)==len(set(full)) and 'TestAcceptanceSelfTestFalsePositive'in full
 assert 'OK' in read(D/'vet.log')
 for f in ('ui-tests','station'):tests[f]=re.findall(r'^OK .+',read(D/(f+'.log')),re.M)
 total={k:sum(x.get(k,0) for x in runs.values())for k in ('cli','invalid','calls','tokens','reported','cacheHit','screens')}
 print(len(full),{k:len(v)for k,v in tests.items()},total)
 (D/'audit.json').write_text(json.dumps(dict(runs=runs,tests=tests,total=total),ensure_ascii=False,indent=2),'utf8')
