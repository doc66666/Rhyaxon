"""Offline only. Run when all case processes have exited. No workspace config or credentials in export."""
import hashlib,json,subprocess,sys,zipfile
from pathlib import Path
D=Path(__file__).resolve().parent
def save(file,data):file.write_text(json.dumps(data,ensure_ascii=False,indent=2),'utf8')
def git(d,*args):return subprocess.check_output(['git','--git-dir='+str(d),*args])
for n in sys.argv[1:]:
 d=D/n
 records={}
 for tag in 'ABC':
  f=d/tag/'state.json.network/collaboration.json'
  if not f.exists(): continue
  j,=json.loads(f.read_bytes())['Jobs'].values()
  initial=j['Spec']
  build=j['Build']
  records[tag]=dict(id=initial['ID'],goal=initial['Goal'],phase=j['Phase'],reason=j['Reason'],notes=j.get('Notes'),authors=j.get('NoteBy'),web=build.get("Web"),historicalVisits=build.get("WebHistory"),checks=build.get('Checks'),moves=build.get('Moves'),starts=build.get('Starts'),reports=[dict(state=r['State'],version=r.get('Version'),summary=r.get('Text'),commands=(r.get('Code')or{}).get('Commands'),seed=(r.get('Code')or{}).get('Seed'),tree=(r.get('Code')or{}).get('Tree')) for r in j['Reports']])
 save(d/'records.json',records)
 timeline=[]
 for line in (d/'observations.jsonl').read_text('utf8').splitlines():
  o=json.loads(line)
  if o['tag']!='A' or o['op']!='coop.list' or not o['data']:continue
  item=o['data'][0]
  key=(item['phase'],len(item['notes'] or []),[(r['state'],r['version'],r.get('code')) for r in item['reports']])
  if timeline and timeline[-1]['key']==key:continue
  row={'at':o['at'],'key':key}
  if item['phase']=='review':
   tree={n:h for r in item['reports'] for n,h in (r.get('code')or{}).items()}
   objects={}
   for name,h in tree.items():
    assert not Path(name).is_absolute() and '..' not in Path(name).parts
    for tag in records:
     p=d/tag/'state.json.network/engineering'/item['id']/h
     if p.exists():
      raw=p.read_bytes()
      assert hashlib.sha256(raw).hexdigest()==h
      objects[name]=raw
      break
   if len(objects)==len(tree) and tree:
    row['archive']='candidate-%02d.zip'%(1+sum('archive'in v for v in timeline))
    with zipfile.ZipFile(d/row['archive'],'w')as z:
     for name,content in sorted(objects.items()):z.writestr(zipfile.ZipInfo(name),content)
  timeline.append(row)
 save(d/'versions.json',timeline)
 scopes=[]
 p=d/'A/state.json.pool.git'
 for h in git(p,'log','--all','--format=%H','--reverse').decode().splitlines():
  items=json.loads(git(p,'show',h+':context.json'))
  if not items or not items[0]['Text'].startswith('需求 · {"acceptance"'):continue
  review=[]
  for item in items:
   s=item['Text']
   if s.startswith(('run_command · ','browser_test · ')) and item.get('Body'):s=s.split(' · ')[0]+' · '+item['Body']
   review.append(s)
  scopes.append(dict(commit=h,records=review))
 save(d/'acceptance.json',scopes)
 previews=[]
 for tag in records:
  repo=d/tag/'state.json.pool.git'
  for h in git(repo,'log','--all','--format=%H','--reverse').decode().splitlines():
   items=json.loads(git(repo,'show',h+':context.json'))
   if not items or items[0]['Text'].startswith('需求 · {"acceptance"'):continue
   tests=[item.get('Body') or item['Text']for item in items if item['Text'].startswith('browser_test · ')]
   if tests:previews.append(dict(tag=tag,commit=h,probes=tests))
 save(d/'previews.json',previews)
 print(n,len(scopes),records['A']['phase'],len(records['A']['notes']or[]))
