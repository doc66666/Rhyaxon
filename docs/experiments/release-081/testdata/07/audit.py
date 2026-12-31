from pathlib import Path
from datetime import datetime
import json,hashlib,csv,io,re,zipfile
D=Path(__file__).resolve().parent
def read(f):return f.read_text('utf-8-sig')
def rows(f):return [json.loads(s) for s in read(f).splitlines()]
def digest(f):return hashlib.sha256(f.read_bytes()).hexdigest()
def time(e):return datetime.fromisoformat(e['at'].replace("Z","+00:00"))
def numbers(s):
 return set(map(int,re.findall(r'(?<!\d)-?\d+',re.sub(r'(?<=\d),(?=\d{3}\b)','',s.replace('−','-')))))
builds={read(f).strip():f.stem.split('.')[0]for f in D.glob('*.exe.sha')}
runs={}
for case in ['ledger','equipment','market','duplex','duplex2','market2','market3','park','equipment2','reselect','receiver','duplex3','design','offline','names','settle']:
 d=D/case
 events=rows(d/'events.jsonl')
 obs=rows(d/'observations.jsonl')
 jobs={o['tag']:o['data']for o in obs if o['op']=='coop.list'}
 flows={o['tag']:o['data']for o in obs if o['op']=='/api/flows'}
 phases={k:[j['phase'] for j in v] for k,v in jobs.items()}
 usage={o['tag']:o['data']['usage'] for o in obs if o['op']=='/api/state' and o['data'].get('usage')}
 pick=lambda name:[e for e in events if e['event']==name]
 down,up=pick('down'),pick('up')
 assert len(down)==len(up)
 posts=[e['op']for e in pick('wire') if e['op'].startswith("coop.")]
 notes=[]
 files=pick('download')
 for e in files:assert digest(d/e['file'])==e['sha']
 elapsed=round((time(events[-1])-time(events[0])).total_seconds(),1)
 classification='合格'
 if case=='duplex':
  assert pick('error') and not pick('decision')
  classification='采集失败'
  notes.append('浏览器测量卡片位置时元素已被重绘，单列并重跑。')
 else:
  assert events[-1]['event']=='end'
  assert not pick('deadline') and not pick('detail-error')
  assert all(e.get('inViewport') is not False for e in pick('card-visible'))
  if case in ['market','market2']:
   assert phases==dict(A=['hung'],B=['stopped'],C=['stopped'])
   classification='产品失败'
   notes.append(jobs['A'][0]['reason'])
  elif case=='names':
   assert [e['title'].splitlines()[1]for e in pick('name')]==['松果','木棉']
   assert phases==dict(A=['hung'],B=['left'])
   notes.append('两侧可见公开名，拒单后没有启动执行。')
   classification='界面核验'
  else:
   for k,ps in phases.items():
    if case=='reselect':
     assert sorted(ps)==dict(A=['done','hung'],B=['left'],C=['done'])[k]
    elif k in ['D','E']:assert not ps
    else:assert ps==['done']*(2 if case.startswith('duplex')else 1),(case,k,ps)
   assert posts.count('coop.start')==(2 if case.startswith('duplex') or case=='reselect' else 1)
   if case.startswith('duplex'):
    details=pick('detail')
    assert len(details)==4
    for e in details:
     body=e['body'].split('查看任务拓扑')[-1]
     assert ({384,270,619} if e['i'] else {25,19,44})<=numbers(body),(e['tag'],body[:120])
    notes.append('两端均核对补货 25 + 19 = 44 本、咖啡收入 619 元。仅检查卡片正文。')
    if case=='duplex3':
     assert all(e['info'][0][0].startswith('我发起') and e['info'][1][0].startswith('对方发起') and all(row[1]>=row[2] for row in e['info'][-2:]) for e in pick('visibility'))
    else:notes.append('旧界面将新消息排在两张卡片前，首条部分超出视口。')
   elif case.startswith('equipment'):
    cli=json.loads(read(d/'cli-check.json'))
    assert len(cli['cases'])==40 and all(c['ok'] and c['want']==c['got'] for c in cli['cases'])
    assert cli['sha']==digest(next(d.glob('download-A*.zip')))
    notes.append('下载 ZIP，在独立进程校验 40 组标准输入与输出，均相符。')
   elif case in ['ledger','receiver','offline','reselect']:
    assert len(files)==2 and len({e['sha']for e in files})==1
    s=read(next(d.glob('download-A-*.csv')))
    rr=[set(x.strip().lstrip('+')for x in row)for row in csv.reader(io.StringIO(s))]
    for expected in [[90,88,-2,-56],[119,123,4,64],[8],[120]]:
     assert any(set(map(str,expected))<=row for row in rr)
    if case in ['ledger','offline']:assert 'Q71' in s
    if case=='reselect':assert jobs['C'][0]['round']==2 and not any(e['tag']=='B' for e in files)
    notes.append('两端同一文件摘要，账面 90 和 119，净差 8 元，绝对差 120 元。')
   else:
    rowscsv=list(csv.reader(io.StringIO(read(next(d.glob("download-A-*.csv"))))))
    md=read(next(d.glob('download-A-*.md')))
    for fields in [{16,3965,2562,126},{4,3822,2352,96},{2416}]:
     assert any(fields<=numbers(' '.join(row)) for row in rowscsv),(case,fields)
     assert fields<=numbers(md),(case,fields,'md')
    notes.append('CSV 与 Markdown 均核对两类库存、销售额、售出成本、报损和净收益 2416 元。')
    if case in ['market3','settle']:
     v=jobs['A'][0].get('versions',[])
     approved={e['sha'] for e in files if e['tag']=='A'}|{f['Hash'] for f in v}
     assert all(e['sha']in approved for e in files)
     if v:notes.append('复核前稿保留在其他版本，摘要与上游交付一致。')
    if case=='park':
     event=pick('after-park')[0]
     assert event['ap'] and event['bp']
    if case=='design':assert down
   for k,plans in flows.items():
    for p in plans:
     if any('已核实重启前' in event for event in p['events']):
      notes.append(k+' 从未执行工具的原步骤接续。')
      assert p['phase']=='completed'
 calls=sum(e.get('calls',0)for e in usage.values())
 runs[case]=dict(build=builds[events[0]['sha256']],classification=classification,seconds=elapsed,operations=posts,phases=phases,notes=notes,calls=calls,usage=usage,downloads=len(files),captures=len(list(d.glob('*.png'))),offline_s=[round((time(y)-time(x)).total_seconds(),1)for x,y in zip(down,up)])
print('runs',len(runs),'calls',sum(v['calls']for v in runs.values()),'ok',sum(v['classification']=='合格' for v in runs.values()))
audit=dict(runs=runs)
(D/'audit.json').write_text(json.dumps(audit,ensure_ascii=False,indent=1),'utf8')
