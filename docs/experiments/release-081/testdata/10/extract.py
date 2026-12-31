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
  records[tag]=dict(id=initial['ID'],goal=initial['Goal'],phase=j['Phase'],reason=j['Reason'],notes=j.get('Notes'),authors=j.get('NoteBy'),checks=build.get('Checks'),moves=build.get('Moves'),starts=build.get('Starts'),reports=[dict(state=r['State'],version=r.get('Version'),seed=(r.get('Code')or{}).get('Seed'),tree=(r.get('Code')or{}).get('Tree')) for r in j['Reports']])
 save(d/'records.json',records)
 if 'C' in records and records['A']['moves']:
  r=records['B']
  with zipfile.ZipFile(d/'checkpoint.zip','w',compression=zipfile.ZIP_DEFLATED) as z:
   for name,h in sorted(r['reports'][1]['tree'].items()):
    assert not Path(name).is_absolute() and '..' not in Path(name).parts
    content=(d/'B/state.json.network/engineering'/r['id']/h).read_bytes()
    assert hashlib.sha256(content).hexdigest()==h
    z.writestr(zipfile.ZipInfo(name),content)
 scopes=[]
 p=d/'A/state.json.pool.git'
 for h in git(p,'log','--all','--format=%H','--reverse').decode().splitlines():
  items=json.loads(git(p,'show',h+':context.json'))
  if not items or not items[0]['Text'].startswith('需求 · {"acceptance"'):continue
  review=[]
  for item in items:
   s=item['Text']
   if s.startswith('run_command · ') and item.get('Body'):s='run_command · '+item['Body']
   review.append(s)
  scopes.append(dict(commit=h,records=review))
 save(d/'acceptance.json',scopes)
 print(n,len(scopes),records['A']['phase'],len(records['A']['notes']or[]))
