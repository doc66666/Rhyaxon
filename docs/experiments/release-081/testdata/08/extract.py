"""Read only test output after stopping each process. Persist no identities or tickets."""
from pathlib import Path
import json, hashlib
D=Path(__file__).resolve().parent
for n in ('before-review','review','restart','decline','books','books-fixed','shop','before-draft','drafts','history','history-markup','history-final','before-versions','project-before','project-after'):
 out={}
 for tag in 'ABC':
  folder=D/n/tag
  p=folder/'state.json.network/collaboration.json'
  if not p.exists():continue
  records=json.loads(p.read_bytes())['Jobs']
  jobs=[]
  for j in sorted(records.values(),key=lambda j:j['Spec']['Round']):
   jobs.append(dict(round=j['Spec']['Round'],phase=j['Phase'],goal=j['Spec']['Goal'],inherited=j.get('Inherited')or[],contextCount=len(j.get('Inputs')or[]),files=j.get('Files'),versions=j.get('Versions'),seeds=(j.get('Build') or {}).get('Seeds'),checks=(j.get('Build')or{}).get('Checks')))
  inputs=[dict(name=f.name,sha=hashlib.sha256(f.read_bytes()).hexdigest())for f in (folder/'work').glob('**/input-*/*')if f.is_file()]
  out[tag]=dict(jobs=jobs,inputs=inputs)
 (D/n/'records.json').write_text(json.dumps(out,ensure_ascii=False,indent=2),'utf8')
