from pathlib import Path
import json,hashlib,collections
root=Path(__file__).parent
load=lambda f:json.loads(f.read_text(encoding="utf-8-sig"))
def stats(test):
 folder=root/test
 events=[json.loads(s) for s in (folder/"events.jsonl").read_text(encoding="utf-8-sig").splitlines()]
 ids={e['id']:e['tag'] for e in events if e['event']=='online'}
 tags=ids.copy()
 for k,v in ids.items():tags["via-"+hashlib.sha256(("rhyaxon/topology/v1/"+k).encode()).hexdigest()[:24]]=v
 stages=collections.defaultdict(list)
 for f in sorted(folder.glob("*-map.json")):
    label,tag,_=f.stem.split("-")
    data=load(f)
    other=f.with_name(f"{label}-{tag}.json")
    if not other.exists():continue
    state=load(other)
    edge=lambda a,b:'-'.join(sorted([a,b]))
    edges=[];near=[];bad=[]
    for e in data['edges']:
        if not e["type"]: continue
        d=e["data"]
        if "peer" in d:
            link=edge(tag,tags[d['peer']])
            if e["type"].strip()=="connected": near.append(link)
        else:link=edge(tags[d["from"]],tags[d["to"]])
        edges.append(link)
        if not e['shape'] or 'NaN' in e['shape']:bad.append(link)
    real=sorted(edge(tag,ids[x["node"]]) for x in state["network"].get("peers") or [] if x.get("connected"))
    stages[label].append(dict(tag=tag,nodes=sorted(tags.get(v['id'],tag) for v in data['vertices']),local=sorted(near),connected=real,bad=bad,edges=sorted(edges),default=ids.get(state["flows"]["desk"]["choice"]["node"])))
 for name, views in stages.items():
    allnodes={v['tag'] for v in views}
    actual=set(e for v in views for e in v['connected'])
    reached={views[0]['tag']}
    for _ in views:
        for e in actual:
            if reached.intersection(e.split('-')):reached.update(e.split('-'))
    print(test,name,len(views),'connected',len(actual),'size',len(reached),'visible',sum(set(v['nodes'])>=allnodes for v in views),'same',sum(set(v['edges'])==actual for v in views),'local',sum(v['local']==v['connected'] for v in views),'bad',sum(len(v['bad']) for v in views))
    for v in views:v['missing']=sorted(actual-set(v['edges']));v['extra']=sorted(set(v['edges'])-actual)
 return stages
(root/'graphs.json').write_text(json.dumps({case:stats(case) for case in ['star1','chain','hub','ring','double','steady'] if (root/case/'events.jsonl').exists()},ensure_ascii=False,indent=2),encoding='utf-8')
