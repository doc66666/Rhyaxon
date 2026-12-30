"""Collect only synthetic fixture records. Never enumerate profile or identity stores."""
import hashlib, json, re, sys
from pathlib import Path, PurePosixPath
from zipfile import ZipFile,ZIP_DEFLATED

def rows(p):
    return [json.loads(x) for x in p.read_text(encoding='utf-8-sig').splitlines() if x.strip()]

def checked_files(run,label):
    for f in json.loads((run/(label+'-files.json')).read_text(encoding='utf8')):
        p=Path(f['path']).resolve(strict=True)
        assert p.is_relative_to((run/'workspace0').resolve())
        assert re.fullmatch(r'[\w .-]+',f['step'])
        name=PurePosixPath(f['name'].replace('\\','/'))
        assert not name.is_absolute() and '..' not in name.parts
        data=p.read_bytes()
        assert len(data)==f['bytes'] and hashlib.sha256(data).hexdigest()==f['sha256']
        yield f, name, data

def record(run,group,out,z):
    timeline=rows(run/'timeline.jsonl')
    assert timeline[-1]['step']=='pass'
    hosts={r['id']:r['name'] for r in timeline if r['step']=='enrolled'}
    assert len(hosts)==3
    def clean(text):
        text=re.sub(r'u-[0-9a-f]{32}/d-([0-9a-f]{32})',lambda x:hosts[x[1][-6:]],text)
        text=re.sub(r'(?i)[a-z]:[\\/]+Users[\\/]+[^\\/ \n"]+', '<profile>',text)
        text=re.sub(r'(?i)[a-z]:[\\/]+[^\r\n"]*?[\\/]desktop-[a-zA-Z0-9]{6}', '<work>',text)
        return text
    lines=[]
    def selected(d,keys):
        return {k:clean(v) if isinstance(v,str) else v for k,v in d.items() if k in keys.split()}
    def write(name,data):
        if type(data)!=bytes:data=json.dumps(data,ensure_ascii=False,indent=2).encode()
        z.writestr(group+'/'+name,data)
    def load(name):
        return json.loads((run/name).read_text(encoding='utf8'))
    for r in timeline:
        item=selected(r,'at step text id mode reason kind checks pages request answer label chars files phase last round state exe node role replyTo name model')
        lines.append(item)
    after=load('after-resume-0.json' if (run/'after-resume-0.json').exists() else 'after-0.json')
    turns=[selected(m,'id text at planRecovered planStamp planPhase planId planMode replyTo role notice failed') for m in after['messages']]
    assert not any(m.get('failed') for m in turns)
    assert len([m for m in turns if m['role']=='user'])==len([r for r in timeline if r['step']=='composer'])
    plans=[]
    for item in lines:
        if item['step']!='reloaded':continue
        label=item['label']
        plan=rows(run/(label+'.jsonl'))[-1]['v']
        assert plan['id']==item['id'] and plan['phase']=='completed'
        pair=[m for m in turns if m.get('planId')==plan['id']]
        assert len(pair)==2 and pair[1]['replyTo']==pair[0]['id'] and pair[1]['text']==clean(plan['answer'])
        assert pair[0]['text']==clean(plan['goal'])
        assert plan['round']==1 and not any('需要修订' in t for t in plan['events'])
        events=[clean(t) for t in plan['events']]
        steps=[]
        for s in plan['steps']:
            match=[e for e in events if e.startswith(s['id']+' ') and e.endswith(' 接手')]
            assert len(match)==1,(s['id'],match)
            assert plan['state'][s['id']]=='completed'
            d=plan.get('deliveries',{}).get(s['id'],{})
            steps.append(dict(id=s['id'],node=clean(s['node']),dependencies=s.get('depends') or [],instruction=clean(s.get('check','')),kind=d.get('kind'),attempts=len(match),digest=d.get('digest'),successfulCommands=[k.partition(' · ')[0] for k in d.get('checks',[])]))
        files=[]
        for f,name,data in checked_files(run,label):
            files.append(selected(f,'name bytes sha256 step'))
            public=data
            if name.suffix in {'.md','.json','.txt','.log'}:
                text=data.decode('utf8')
                public=clean(text).encode('utf8')
                if public!=data:
                    files[-1]['redactedSha256']=hashlib.sha256(public).hexdigest()
                    if name.suffix=='.json':json.loads(public)
            write(label+'/'+f['step']+'/'+str(name),public)
        assert len(files)==item['files']
        plans.append(dict(label=label,id=item['id'],coordinator=clean(plan['coordinator']),steps=steps,events=events,files=files))
    assert len(plans)==3
    report=dict(timeline=lines,conversation=turns,plans=plans)
    write('record.json',report)
    (out/(group+'.json')).write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf8',newline='\n')
    for f in run.glob('*.png'):
        write('screens/'+f.name,f.read_bytes())
    for f in run.glob('check-*'):
        if f.suffix in ('.log','.json'):write(f.name,clean(f.read_text(encoding='utf-8-sig')).encode())
    print(group,len(turns),'messages',sum(len(p['files']) for p in plans),'files')

if __name__=='__main__':
    out=Path('docs/experiments/field-062')
    out.mkdir(parents=True,exist_ok=True)
    with ZipFile(sys.argv[1],'w',compression=ZIP_DEFLATED) as z:
        for group,folder in zip(['orders','blog'],sys.argv[2:]):
            record(Path(folder),group,out,z)
