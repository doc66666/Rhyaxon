from pathlib import Path
import json,hashlib,subprocess,collections,csv,io,itertools,re
base=Path(__file__).parent
read=lambda f:json.loads((base/f).read_text(encoding='utf-8-sig'))
lines=lambda f:[json.loads(t) for t in (base/f).read_text(encoding='utf-8-sig').splitlines() if t.strip()]
sha=lambda f:hashlib.sha256(f.read_bytes()).hexdigest()
save=lambda f,obj:(base/f).write_text(json.dumps(obj,ensure_ascii=False,indent=2),encoding='utf8')
names=['solo1','pair1','cross1','cross2','mesh1','mesh2','cross3','cards1','star1','fault1']
allmaps=[]
for test in ['mesh1','mesh2','star1']:
 events=lines(test+'/events.jsonl')
 ids={x['id']:x['tag'] for x in events if x['event']=='online'}
 nameset={x['name']:x['tag'] for x in events if x['event']=='online'}
 byalias={}
 def edge(a,b):return '-'.join(sorted([a,b]))
 def match(v,tag):
    if not v['id']:return tag
    if v['id'] in ids:return ids[v['id']]
    name=v['text'].splitlines()[0].split(' · ')[0]
    if name=='复核站':
        if '经 编制台' in v['title']:byalias[v['id']]='N4'
        if '经 复核站' in v['title']:byalias[v['id']]='N5'
        return byalias.get(v['id'],'?')
    return nameset.get(name,'?')
 for f in sorted((base/test).glob('*-map.json')):
    label,tag,_=f.stem.split('-')
    data=read(f)
    lookup={v['id']:match(v,tag) for v in data['vertices']}
    observed=[]
    for l in data['edges']:
        if not l['type']: continue
        d=l['data']
        if 'peer' in d:pair=edge(tag,lookup[d['peer']])
        else:pair=edge(lookup[d['from']],lookup[d['to']])
        observed.append(pair)
        assert l['shape'] and 'NaN' not in l['shape']
    actual=read(f.with_name(label+'-'+tag+'.json'))
    peers=[ids[p['node']] for p in (actual['network'].get('peers') or []) if p.get('connected')]
    leader=ids.get(actual['flows']['desk']['choice']['node'])
    if tag.startswith('N'):
        expected=['N1-N2','N2-N3','N3-N4','N4-N5']
        if label!='chain':expected+=['N2-N6','N2-N7']
        if label.startswith('lost'):expected=['N4-N5'] if tag in ['N4','N5'] else ['N1-N2','N2-N6','N2-N7']
    else:expected=[] if label=='isolated' else ['T0-T'+str(i) for i in range(1,10)]
    allmaps.append(dict(test=test,label=label,tag=tag,nodes=sorted(lookup.values()),edges=sorted(observed),expected=sorted(expected),edgeMatch=sorted(observed)==sorted(expected),direct=sorted(peers),leader=leader,localEdgeMatch=sorted(edge(tag,p) for p in peers)==sorted(n for n in observed if tag in n.split('-'))))
save('graphs.json',allmaps)
for key in sorted({(x['test'],x['label']) for x in allmaps}):
 group=[r for r in allmaps if (r['test'],r['label'])==key]
 print(*key,len(group),'nodes',sorted(set(len(x['nodes']) for x in group)),'edges',sorted(set(len(x['edges']) for x in group)),'expected matches',sum(x['edgeMatch'] for x in group),'local match',sum(x['localEdgeMatch'] for x in group),'leaders',collections.Counter(x['leader'] for x in group))
result={}
for case,src in [('single','J/state.json.network/deliveries/*/part-1.js'),('multi','L1/work/axon-*/calc.cjs')]:
    p=next((base/'cross3').glob(src))
    cp=subprocess.run(['node',p.name],cwd=p.parent,stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=8,check=True)
    data=json.loads(cp.stdout)
    assert data==dict(total=410,byPerson={'甲':120,'乙':290})
    assert data==read(p.with_name('part-2.json' if case=='single' else 'totals.json'))
    rows=lines('cross3/'+case+'.jsonl')[-1]['jobs']
    q=rows[0];folder=base/'cross3/J/state.json.network/deliveries'/q['Spec']['ID']
    files=sorted(x.name for x in folder.iterdir() if x.is_file())
    assert files==sorted(y['Name'] for y in q['Files'])
    for f in q['Files']:assert sha(folder/f['Name'])==f['Hash']
    result[case]=dict(stage=q['Phase'],originFiles=files,ranSeparately=p.name,output=data,workerChild=rows[1]['Child'])
    if case=='multi':
        for f in ['calc.cjs','totals.json']:
            assert sha(next((base/'cross3/L2/work').glob('axon-*/'+f)))==sha(p.with_name(f))
            assert not list((base/'cross3/J').rglob(f))
paths=[next((base/'star1'/tag/'work').glob('axon-*/boxes.csv')) for tag in ['T1','T0','T9']]
assert len(set(sha(f) for f in paths))==1
actual=list(csv.reader(io.StringIO(paths[0].read_text(encoding='utf-8-sig'))))
assert actual[1:]==[['00','C'],['01','A;C'],['03','A;B'],['04','B;C'],['09','A;B'],['10','C'],['11','A']]
result['boxes']=dict(sha256=sha(paths[0]),bins=7,duplicates=4)
orders=[('A',6,16),('B',4,12),('C',2,9),('D',5,14),('E',3,11),('F',1,3)]
rows=[(''.join(a[0] for a in row),sum(a[1] for a in row),sum(a[2] for a in row)) for s in range(7) for row in itertools.combinations(orders,s)]
best=max(r[2] for r in rows if r[1]<=12)
result['knapsackExpected']=[r for r in rows if r[2]==best and r[1]<=12]
result['inProcessTests']=read('independent.json')
save('checked.json',result)
print(result)
