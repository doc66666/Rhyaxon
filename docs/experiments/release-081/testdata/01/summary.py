from pathlib import Path
from collections import Counter
import re,json
b=Path(__file__).parent
names=(b/'tests.txt').read_text(encoding='utf-8-sig').splitlines()
state=dict.fromkeys(names,'pending')
for d in sorted(b.glob('suite*')):
 if not d.is_dir():continue
 for f in sorted(d.glob('*.txt')):
  text=f.read_text(encoding='utf-8-sig',errors='replace')
  for v,name in re.findall(r'^(=== RUN|--- PASS:|--- SKIP:|--- FAIL:)\s+(Test\w+)(?:\s|$)',text,re.M):
   state[name]={'=== RUN':'running','--- PASS:':'pass','--- SKIP:':'skip','--- FAIL:':'fail'}[v]
print(Counter(state.values()))
for k in ['running','fail']:print(k,','.join(x for x in names if state[x]==k)[:420])
(b/'go-results.json').write_text(json.dumps(state,indent=2),encoding='utf8')
