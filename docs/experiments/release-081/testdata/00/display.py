from pathlib import Path
from collections import Counter
import re,json,hashlib
base=Path(__file__).parent
read=lambda f:json.loads(f.read_text(encoding='utf-8-sig'))
lines=lambda f:[json.loads(t) for t in f.read_text(encoding='utf-8-sig').splitlines() if t.strip()]
batches=['solo1','pair1','cross1','cross2','mesh1','mesh2','cross3','cards1','star1','fault1']
graphs=read(base/'graphs.json')
totals=Counter()
summary={}
for name in batches:
 d=base/name
 log=lines(d/'events.jsonl')
 ui=sorted(d.glob('*-ui.json'))
 image=list(d.glob('*.png'))
 http=Counter((str(e.get('status'))+' '+str(e.get('path'))) for e in log if e['event']=='http-error')
 ids={x.name:len(re.findall(r'u-[a-f0-9]{32}',read(x)['text'])) for x in ui if re.search(r'u-[a-f0-9]{32}',read(x)['text'])}
 errs=[r['event']+' '+r.get('label','')+' '+r.get('error','').split('\n')[0][:120] for r in log if r['event'] in ('caught','error','exception','js-error','timeout')]
 views=[g for g in graphs if g['test']==name]
 good=sum(g['edgeMatch'] and g['localEdgeMatch'] for g in views)
 c=dict(screens=len(image),snapshots=len(ui),views=len(views),matched=good,jsErrors=sum(r['event']=='js-error' for r in log),httpErrors=sum(http.values()),rawIdScreens=len(ids))
 totals.update(c)
 assert len(image)==len(ui) and all(x.with_name(x.stem[:-3]+'.png').is_file() for x in ui)
 assert log[0]['sha256']=='f47abde5aa43d4e1090adf39eca2767d3424cad1899e2c31074298008ffeed6d'
 summary[name]=dict(**c,start=log[0]['at'],finish=log[-1]['at'],errors=errs,http=dict(http),internalIds=ids)
 print(name,len(ui),ids,errs)
data=read(base/'star1/answer-T1.json')
folder=data['flows']['plans'][0]['deliveries']['独立清点']['folder']
text=read(base/'star1/answer-T1-ui.json')['text']
spoken=re.search(r'交付文件：(.+?boxes.csv)',text)[1]
assert '\\T0\\' in spoken and '\\T1\\' in folder and folder not in text
foldercheck={'chat':spoken,'manifest':folder+'\\boxes.csv','sameLocation':False}
raw=read(base/'fault1/final-R.json')
plan=raw['flows']['plans'][0]
assert raw['network']['peers'][0]['route']=='direct' and raw['network']['peers'][0]['connected']
assert plan['phase']=='blocked' and plan['state']['装箱配载优化']=='uncertain'
assert sum(e.endswith(' 接手') for e in plan['events'])==1
assert not any(p.name in ('pack.js','best.json') for p in (base/'fault1').glob('*/work/**/*'))
output=dict(totals=totals,sets=summary,pathCheck=foldercheck,restart=dict(phase=plan['phase'],state=plan['state'],route='direct',events=plan['events'],receivedFiles=[]))
(base/'display.json').write_text(json.dumps(output,ensure_ascii=False,indent=2),encoding='utf8')
print(dict(totals))
