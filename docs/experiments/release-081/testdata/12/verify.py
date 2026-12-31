"""Read-only verification of the retained UI observations and local outputs."""
from pathlib import Path
import json,re,hashlib,datetime
root=Path(__file__).resolve().parent
def obj(p):return json.loads(p.read_text('utf-8-sig'))
def logs(p):return [json.loads(s)for s in p.read_text('utf-8-sig').splitlines()if s.strip()]
def digest(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def audit(d):
    events=logs(d/'events.jsonl')
    stats={'binary':events[0], 'sent':[x for x in events if x['event']=='send'], 'finish':[{k:v for k,v in x.items() if k!='reply'} for x in events if x['event']=='finish'], 'toggles':[e for e in events if e['event']=='file-group']}
    token=next((e['token'] for e in events if e['event']=='results'),None)
    if not token:return {'pending':True}
    stats['token']=token
    tags='ABC'
    observed=logs(d/'observations.jsonl')
    flows={k:obj(d/f'after-{k}-flows.json')for k in tags}
    last={k:next(e['data']for e in reversed(observed) if e['tag']==k and e['op']=='/api/state')for k in tags}
    stats['usage']={k:last[k].get('usage') for k in tags}
    stats['wireEvents']=[x for x in events if x['event']=='wire']
    stats['routingPathErrors']=[t for line in obj(d/'tool-audit.json')for t in line['tools']if t['op']in ['gather','handoff']and t['relativePathError']]
    if (d/'process-versions.json').is_file():
        processes=obj(d/'process-versions.json')
        stats['processesMatchBinary']={p['device']for p in processes}==set(tags) and all(p['sha256'].lower()==events[0]['sha256'] for p in processes)
    stats['missingIndexedFiles']={k:[x['path']for x in last[k].get('deliveries',[])or [] if not (d/k/'work'/x['path']).exists()] for k in tags}
    stats['tasks']={}
    for label in ['build','cleanup']:
        task=obj(d/(label+'.json'))['flow']
        id=task['id']
        views={k:[p for p in flows[k]if p['id']==id] for k in tags}
        def stripped(p):
            return {**{k:p.get(k)for k in ['phase','state','term','revision','applied','required','unavailable']}, 'hashes':{j:v['digest']for j,v in (p.get('deliveries') or {}).items()if v.get('digest')}}
        canonical=[stripped(v[0]) for v in views.values() if len(v)==1]
        t=stats['tasks'][label]={'id':id,'singleAndConverged':len(canonical)==3 and all(x==canonical[0]for x in canonical),'canonical':canonical[0], 'terminal':all(x['phase']=='completed' for x in canonical),'localMissing':{k:(v[0].get('localMissing')or{})for k,v in views.items()if v},'replyCountAtA':sum(x.get('role')=='assistant'and x.get('planId')==id for x in last['A']['messages'])}
        t['actors']=[{'step':s['id'],'device':task.get('assignments',{}).get(s['id'],{}).get('name'), 'node':s['node'][-6:],'checks':len((task.get('deliveries')or{}).get(s['id'],{}).get('checks') or [])}for s in task['steps']]
        t['bothWorkersHaveChecks']=set(['云服务器','云电脑'])<={x['device'] for x in t['actors']if x['checks']}
    if (d/'before-cleanup.json').exists():
        before={Path(f):h for f,h in obj(d/'before-cleanup.json').items()}
        stats['baseline']='before-cleanup'
    else:
        before={d/k/'work'/f:h for k,l in obj(d/'observed-build-paths.json').items()for f,h in l.items()}
        stats['baseline']='partial-during-build'
    ans=obj(d/'build.json')['msg']['text']
    targets={}
    for k in 'BC':
        matches=re.findall(r'\\'+k+r'\\work\\(axon-\d+)\\'+token,ans,re.I)
        dirs=list(dict.fromkeys(matches))
        if dirs:targets[k]=d/k/'work'/dirs[0]/token
    stats['targets']={k:{'dir':str(p.relative_to(d)),'removed':not p.exists(),'preFiles':sum(p in f.parents for f in before),'sha256':before.get(p/'index.html')}for k,p in targets.items()}
    stats['nonTargetMissingOrChanged']=[str(f.relative_to(d))for f,h in before.items()if not any(p in f.parents for p in targets.values()) and (not f.is_file() or digest(f)!=h)]
    stats['laptopIdentical']=all(f.is_file()and digest(f)==h for f,h in before.items() if f.is_relative_to(d/'A'))
    stats['retained']={k:[str(f.relative_to(d))for f in (d/k/'work').rglob(token)if f.is_dir()]for k in tags}
    stats['replyMatchesPreHashes']={k:h['sha256'] and h['sha256'].lower()in ans.lower()for k,h in stats['targets'].items()}
    stats['newFiles']={str(f.relative_to(d)):digest(f) for k in tags for f in (d/k/'work').rglob('*') if f.is_file() and f not in before}
    return stats
runs={d.name:audit(d)for d in sorted(root.glob('r[0-9]'))if d.is_dir()}
verified={}
for p in root.glob('*.log'):
    text=p.read_text('utf-8-sig',errors='replace')
    verified[p.name]={'passed':re.findall('^--- PASS: (\\S+)',text,re.M),'failed':re.findall('^--- FAIL: (\\S+)',text,re.M),'packages':re.findall('^ok\\s+.*',text,re.M),'timeout':'test timed out'in text}
report={'generated':datetime.datetime.now().astimezone().isoformat(),'rounds':runs,'logs':verified}
(root/'checks.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),'utf8')
for key,r in runs.items():
    if r.get('pending'):print(key,'pending');continue
    print(key,[(v['singleAndConverged'],v['terminal'],v['bothWorkersHaveChecks'],v['replyCountAtA'])for v in r['tasks'].values()],'targets',[(k,v['dir'],v['removed'])for k,v in r['targets'].items()],'changed',len(r['nonTargetMissingOrChanged']),'A',r['laptopIdentical'],'stale',list(map(len,r['missingIndexedFiles'].values())), 'calls',sum(u['calls']for u in r['usage'].values()))
    print('cleanup',r['tasks']['cleanup']['actors'],'localMissing',r['tasks']['build']['localMissing'])
