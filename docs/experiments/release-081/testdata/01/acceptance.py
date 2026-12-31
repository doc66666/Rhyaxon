"""Read-only summary of the saved runs. No service or model access."""
from pathlib import Path
from collections import Counter
import json,re,hashlib
b=Path(__file__).parent
rd=lambda k:json.loads((b/k).read_text(encoding="utf-8-sig"))
events=lambda case:[json.loads(line) for line in (b/case/'events.jsonl').read_text(encoding="utf-8-sig").splitlines()]
ui=lambda case:rd(case+'-ui.json')['text']
tot=rd('results.json')['display']
notes={}
notes['ui']={key:sum(d[key] for d in tot.values()) for key in ('views','http','js')}
notes['http']=dict(Counter(str(e['status'])+' '+e['path'] for key in tot for e in events(key) if e['event']=='http-error'))
for k in tot:
 assert len(list((b/k).glob('*.png')))==tot[k]['views']
assert all(not tot[k]['rawIDs'] and not tot[k]['badPaths'] for k in ('current','finalview','double','steady','effect','decline','delegated','joint'))
s=ui('single/final-S')
assert '青屿c772a6' in s and all(str(n) in s for n in [37*19,1010+830,235,250])
rs={e['label']:e for e in events('joint') if e['event']=='terminal'}
assert len(rs)==3 and all(e['status']=='done' for e in rs.values())
size=107+92+81-23-12-14+6
multi=23+12+14-2*6
assert all(str(t) in rs['simple']['answer'] for t in [size,size-multi,multi])
notes['attendance']=[size,size-multi,multi]
notes['purchase']=[]
for upper in (1000,120):
 q,r=max((q,1000000-26000-q*(7020 if q>=100 else 7800)) for q in range(upper+1) if 1000000-26000-q*(7020 if q>=100 else 7800)>=70000)
 notes['purchase'].append([q,r])
 assert str(q) in rs['joint']['answer'] and f'{r/100:.2f}' in rs['joint']['answer'].replace(',','')
assert '交接单 12-31.txt' in ui('joint/messages-B')
assert '6C27' not in ui('joint/messages-B') and 'ZQ-728' not in ui('joint/messages-C')
assert '1,661.82' in ui('chain/conversation-N1') and '146' in ui('chain/conversation-N1')
g=rd('audit-results.json')['topology']
notes['graphs']={k:sum(d[k] for d in g.values()) for k in ('views','fullEdgeAgreement')}
notes['tests']=dict(Counter(rd('go-results.json').values()))
assert set(notes['tests'])=={'pass','skip'}
notes['build']=hashlib.sha256((b/'iteration-current.exe').read_bytes()).hexdigest()
assert notes['build']==events('current')[0]['sha256']
for k in ['single','delegated','joint','chain','double','hub','steady','crash2','effect','current']:
 assert events(k)[-1]['event']=='end',k
print(notes)
(b/'checked.json').write_text(json.dumps(notes,ensure_ascii=False,indent=2),encoding='utf8')
