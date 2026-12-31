from pathlib import Path
import re,json,hashlib,collections,datetime
D=Path(__file__).resolve().parent
def lines(p):return [json.loads(s) for s in p.read_text(encoding='utf-8-sig').splitlines()] if p.is_file() else []
def save(p,obj):p.write_text(json.dumps(obj,indent=2,ensure_ascii=False),encoding='utf-8')
def millis(a,b):return round((datetime.datetime.fromisoformat(b)-datetime.datetime.fromisoformat(a)).total_seconds()*1000)
def digest(p):return hashlib.sha256(p.read_bytes()).hexdigest()
# The filtered archive contains a local export of the fields required
# for the audit. Raw station identities and model credentials stay on disk.
summary=D/'node-evidence.json'
node_data=json.loads(summary.read_text('utf-8')) if summary.exists() else {}
manifest={}
for infile in sorted(D.glob('*/events.jsonl')):
 b=infile.parent
 name=b.name
 ev=lines(infile)
 ob=lines(b/'observations.jsonl')
 def find(k):return [i for i in ev if i['event']==k]
 def wire(k):return [i for i in find('wire') if i['op']==k]
 def last(op,tag):return next((j['data'] for j in ob[::-1] if j['op']==op and j['tag']==tag),[])
 c=collections.Counter((i['tag'],i['yes']) for i in find('decision'))
 w=collections.Counter((i['tag'],i['op']=='coop.accept') for i in wire('coop.accept')+wire('coop.decline'))
 assert c==w,(b,c,w)
 assert not (wire('coop.trust')+wire('resumePlan')+wire('pausePlan'))
 checked=collections.Counter(x['tag']for x in find('card-visible'))
 assert checked==collections.Counter(x['tag']for x in find('decision'))
 assert all([not x.get('Role') and not x.get('Preference')for a in wire('coop.start')for x in a['collab']['Parties']])
 assert all(i['op']in {'register','model','create','join','finish','status','renew'} for i in find('configuration'))
 assert not find('js-error')+find('http-error')+find('capture-error')
 for x in find('decision'):
  assert (b/(x['label']+'-'+x['tag']+'.png')).exists()
  assert any(y['label']==x['label']and y['tag']==x['tag']and y['at']<x['at'] for y in find('card-visible'))
 info={'build':ev[0],'end':ev[-1]['event'],'errors':find('error'),'decisions':find('decision'),'cards':find('card-visible'),'checkpoints':find('at1250')+find('reopen')+find('checkpoint'),'accept':len(wire('coop.accept')),'decline':len(wire('coop.decline')),'config':dict(collections.Counter(i['op'] for i in find('configuration'))),'maps':{},'coop':{},'flows':{},'devices':{},'downloads':{},'screens':len(list(b.glob('*.png')))}
 assert info['build']['model']=='gpt-6.2-sol' and info['build']['effort']=='high'
 for node in find('ready'):
  tag=node['tag']
  path=b/tag/'state.json'
  if path.exists():
   state=json.loads(path.read_text(encoding='utf-8-sig'))
   desk=b/tag/'state.json.network/owner-desk.json'
   leader=json.loads(desk.read_text(encoding='utf-8-sig'))['Choice']['node'][-6:] if desk.is_file() else ''
   node_data[name+'/'+tag]=[state["model"],state["effort"],leader]
  model,effort,leader=node_data[name+'/'+tag]
  assert model==info['build']['model'] and effort=='high'
  info['devices'][tag]=[node['draft']['name'],node['via'],model,effort,leader]
  info['coop'][tag]=[{'id':v['id'],'phase':v['phase'],'parties':v['parties'],'reports':[r['state']for r in v['reports']]} for v in last('coop.list',tag)]
  info['flows'][tag]=[{'id':v.get('id'),'phase':v['phase'],'history':v.get('events')} for v in last('/api/flows',tag)]
 for p in b.glob('*-map.json'):
  g=json.loads(p.read_text('utf-8'))
  kinds=collections.Counter(k.strip()for k,*_ in g['edges'] if k)
  info['maps'][p.name]={'nodes':len(g['nodes']),'edges':sum(kinds.values()),'kinds':dict(kinds)}
 for p in b.glob('download-*'):
  info['downloads'][p.name]=digest(p)
 for k,tag in [('chat','X'),('submit','A')]:
  if find(k):
   info['input']=find(k)[0]
   t=find(k)[0]['at']
   r=next((i['at']for i in ob if i['tag']==tag and i['op']==('coop.list' if k=='submit' else '/api/flows') and any(v.get('phase')in ['completed','done']for v in i['data'])),None)
   if not r and name.startswith('solo')and find('answer'):r=find('answer')[-1]['at']
   if r:info['observed_ms']=millis(t,r)
 if name.startswith(('tree','star','chain'))and name!='chain0':
  assert any('851' in i['result']for i in find('answer'))
  info['parallel_ms']=millis(find('chat')[1]['at'],next(i['at']for i in find('answer')if '851' in i['result']))
  observed=[k for k,v in info['flows'].items() if v and v[0]['phase']=='completed']
  info['nonconverged']=sorted(set(info['devices'])-set(observed))
  if name=='tree4':assert info['nonconverged']==['F','G']
  elif name!='chain1' and ev[-1]['event']=='end':assert not info['nonconverged'],name
 if name=='chain5':
  assert info['errors'] and not info['downloads'] and all(v[0]['phase']=='blocked'for v in info['flows'].values())
  assert '平台下载' in str(info['flows']['X'][0]['history'])
  info['blocked_ms']=millis(find('chat')[0]['at'],next(i['at']for i in ob if i['tag']=='X' and i['op']=='/api/flows'and i['data']and i['data'][0]['phase']=='blocked'))
 if name in ['tree4','chain3','chain5','chain8','star1']:
  print(name,collections.Counter((e['nodes'],e['edges'])for e in info['maps'].values()))
 if name in ['before','direct3','join1','joint4','joint7','code2','stacked6','stacked8']and ev[-1]['event']=='end':
  assert sum(v['phase']=='done' for v in info['coop']['A'])==1
  assert sum(v['phase']=='done' for v in info['coop']['B'])==1
 if name in ('stacked6','stacked8'):
  assert [v['yes']for v in info['decisions']]==[False,True]
  assert sorted(v['phase'] for v in info['coop']['B'])==['done','left']
  assert sorted(v['phase'] for v in info['coop']['A'])==['done','hung']
  assert len(info['downloads'])==1
 if name=='chain8'and ev[-1]['event']=='end':
  assert len(info['devices'])==4 and len(info['downloads'])>=2
  assert len(set(v[0]['id']for v in info['flows'].values()))==1
  assert all(v[0]['phase']=='completed'for v in info['flows'].values())
  assert len(info['maps'])==8
  assert info['input']['text']==manifest['chain5']['input']['text']
  assert not info['errors']
 if name=='tree7'and ev[-1]['event']=='end':
  assert len(set(q[-1]for q in info['devices'].values()))==1
  assert len(set(info['flows'][tag][0]['id'] for tag in info['devices']))==1
  assert len(info['maps'])==14 and all(m['nodes']==7 and m['edges']==11 for m in info['maps'].values())
  completions={k:next(i['at']for i in ob if i['tag']==k and i['op']=='/api/flows' and i['data']and i['data'][0]['phase']=='completed')for k in info['devices']}
  info['spread_ms']=millis(min(completions.values()),max(completions.values()))
  print('completion spread',info['spread_ms'])
 if name=='search4':assert find('filtered-restored')
 manifest[name]=info
 print(name,info['end'],info.get('observed_ms','-'),info.get('parallel_ms','-'),info['accept'],info['decline'],len([a for a in info['cards']if a['inViewport']]),info['screens'])
save(D/'audit.json',manifest)
save(summary,node_data)
print('TOTAL', {k:sum(v[k]for v in manifest.values())for k in ['accept','decline','screens']})
