"""Deduplicate top-level outcomes by package and test. Preserve raw per-run output."""
from pathlib import Path
from collections import Counter
import json,re
D=Path(__file__).resolve().parent
cmd='cmd/rhyax'
results={}
rounds={}
def add(s,p,k,a):
 if not k or '/' in k:return
 full=p+'::'+k
 results[full]=a.lower()
 rounds.setdefault(s,{})[full]=a.lower()
for fn in ('suite','suite-final'):
 for l in (D/(fn+'.jsonl')).read_text(encoding='utf8',errors='replace').splitlines():
  try:o=json.loads(l)
  except:continue
  if o['Action']in('pass','skip','fail'):add(fn,o['Package'].split('Rhyaxon/')[-1],o.get('Test'),o['Action'])
for f in [*sorted(D.glob('shard*.log')),D/'race-recovery-final.log',D/'race-network.log',D/'combined.log',D/'opt-in.log']:
 if not f.is_file():continue
 for status,test in re.findall(r'^--- (PASS|FAIL|SKIP): (Test\S+)',f.read_text('utf8',errors='replace'),re.M):
  add(f.stem,cmd,test,status)
missing=[]
if (D/'current-suite.txt').exists():
 missing=sorted(set((D/'current-suite.txt').read_text('utf8').splitlines())-{k.split('::')[1]for k in results if k.startswith(cmd+'::')})
summary=dict(status=Counter(results.values()),cmd=Counter(a for k,a in results.items() if k.startswith(cmd+'::')),missing=missing,web=len(re.findall(r'^OK ',(D/'web-suite.log').read_text('utf8'),re.M)),skipped=sorted(k for k,v in results.items()if v=='skip'),failures=[k for k,v in results.items()if v=='fail'],rounds=rounds)
(D/'suite-summary.json').write_text(json.dumps(summary,ensure_ascii=False,indent=2),encoding='utf-8')
print({k:v for k,v in summary.items()if k not in ('skipped','rounds')})
print('rounds',{k:len(v)for k,v in rounds.items()})
