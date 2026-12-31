"""Recompute all verdicts from downloaded files and UI observations only. No network access."""
from pathlib import Path
import zipfile,hashlib,json,csv,re,datetime,io
D=Path(__file__).resolve().parent
def txt(p): return p.read_text('utf-8-sig')
def read(p):return json.loads(txt(p))
def lines(p):return [json.loads(s) for s in txt(p).splitlines() if s.strip()]
def sha(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def sec(s):return datetime.datetime.fromisoformat(s.replace('Z','+00:00')).timestamp()
def single(glob):
 p,=d.glob(glob)
 return p
def rows(glob):return list(csv.reader(io.StringIO(txt(single(glob)))))[1:]
def ui(label):return read(d/(label+'-ui.json'))['text']
def money(glob):return re.sub(r'(?<=\d),(?=\d{3})','',txt(single(glob)))
def contains(s,*words):
 for v in words:assert str(v) in s,(n,v)
def passed(p):
 t=txt(p)
 assert "\nPASS" in t and '--- FAIL' not in t and 'WARNING: DATA RACE' not in t
 return set(re.findall(r'^--- PASS: (Test\w+) ',t,re.M))
go=set();expected=set()
for i in range(4):
 go.update(passed(D/f'final-{i}.log'))
 expected.update(re.findall('Test\\w+',txt(D/f'final-{i}-suite.txt')))
extra=passed(D/'extra.log')
assert expected-go==extra and len(go|extra)==60
suite=dict(go=len(go|extra),supplemental=sorted(extra),race=len(passed(D/'race-final.log')|passed(D/'race-extra.log')),vet=txt(D/'vet.log').strip())
for f in ['station-final','ui-tests']:
 t=txt(D/(f+'.log'));suite[f]=len(re.findall('^OK ',t,re.M))
 assert 'FAIL' not in t
assert suite['race']==14 and suite['ui-tests']==230 and suite['station-final']==31 and 'PASS' in suite['vet']
build={txt(D/(k+'.exe.sha')).strip().lower():k for k in 'habc'}
out={};total=0;tokens=0;downloads=0
for n in 'authors-before authors late correction stage swap handoff clarify redirect pair-names overlap draft-before draft-after pair shared-stage'.split():
 d=D/n
 es=lines(d/'events.jsonl');obs=lines(d/'observations.jsonl')
 wire=[e for e in es if e['event']=='wire'];adds=[e for e in wire if e['op']=='coop.add']
 def ev(k):return [e for e in es if e['event']==k]
 def op(k):return [e for e in wire if e['op']=='coop.'+k]
 def history(tag):return [a['data'] for a in obs if a['tag']==tag and a['op']=='coop.list']
 def one(tag):
  j,=history(tag)[-1]
  return j
 used={o['tag']:o['data']['usage'] for o in obs if o['op']=='/api/state' and o['data'].get('usage')}
 calls=sum(u['calls'] for u in used.values()); nt=sum(u['tokens']for u in used.values())
 total+=calls;tokens+=nt
 for e in ev('download'):assert sha(d/e['file'])==e['sha']
 downloads+=len(ev('download'))
 a=es[0]
 assert a['model']=='gpt-6.2-sol' and a['effort']=='high'
 verdict='incomplete' if n in ('pair','shared-stage') else 'ui' if n.startswith('draft') else 'delivery'
 rec=out[n]=dict(kind=verdict,build=build[a['sha256']],sha256=a['sha256'],start=a['at'],end=es[-1]['at'],calls=calls,tokens=nt,usage=used,screens=len(list(d.glob('*.png'))),actions=[e['tag']+' '+e['op']for e in wire],downloads=[e['file']for e in ev('download')],errors=[e['err'][:230] for e in ev('error')])
 if verdict=='incomplete':
  assert ev('error') and not ev('download')
  continue
 assert es[-1]['event']=='end' and not ev('error') and not ev('js-error') and not ev('http-error'),n
 if verdict=='ui':
  rec['draft']=ev('retention')[0]['text']
  assert rec['draft']==([] if n=='draft-before' else ['未提交的补充，需保留轮椅入口和志愿者联络方式。'])
  assert not adds and not calls
  if n=='draft-after': assert (d/'cleared-A.png').exists() and (d/'returned-A.png').exists()
  continue
 assert calls>0 and rec['downloads']
 if n in ('authors-before','authors','late','correction'):
  before=n=='authors-before'; last=n=='correction'
  count=1 if before else 4 if last else 3
  assert len(adds)==count and len(ev('download'))==3
  rec['editors']=ev('authors')[0]['available']
  assert rec['editors']==[True,not before,not before]
  jobs=[one(t) for t in 'ABC'];j=jobs[0]
  assert all(k['phase']=='done' and k['id']==j['id'] and k['notes']==j['notes'] and k.get('by')==j.get('by') for k in jobs)
  assert len(j['notes'])==count and all(r['version']==count and r['state']=='done' for r in j['reports'])
  if not before:
   assert len({a['request']['ChangeID'] for a in adds})==count and {a['tag'] for a in adds[:3]}==set('ABC')
   assert sorted(j['notes'])==sorted(a['request']['Text']for a in adds)
   assert len(j['by'])==count-1 and len(set(j['by'].values()))==2
   rec['first3_ms']=round(1000*(sec(adds[2]['at'])-sec(adds[0]['at'])))
  rec['changes']=j['notes'];rec['status']=[[r['state'] for r in k['reports']] for k in jobs]
  rec['stale']=[sum(ui('final-'+t).count(w) for t in 'ABC') for w in ['等待同步','按依赖顺序同步']]
  if n in ['late','correction']:
   assert rec['stale'][0]==0 and all(s=='done' for group in rec['status'] for s in group)
  if n=='late':
   assert any(any(r['state']=='done' for r in a['data'][0]['reports']) for a in obs if a['op']=='coop.list' and a['tag']=='A' and a['data'] and a['at']<adds[0]['at'])
  if last:
   assert rec['stale']==[0,0] and op('pause')[0]['at']<adds[0]['at']<adds[3]['at']<op('resume')[0]['at']
   assert j['notes'][-1]==adds[3]['request']['Text']
  price=12 if last else 11; water=2 if before else 3
  assert rows('race-*-报名.csv')==[[f'R{i:02}',str(i+4),str((i+4)*price)] for i in range(1,13)]
  assert rows('race-*-物资.csv')==[[f'R{i:02}',str((i+4)*water),str(i+4)]for i in range(1,13)]
  m=money('race-*.md')
  contains(m,126,126*price,126*water)
  if not before:contains(m,'晨曦-806','北门大厅' if last else '南门小广场')
  rec['summary']=[126,126*price,126*water]
 elif n in ('pair-names','overlap'):
  ids=['青柠714','松鹤362'] if n=='pair-names' else ['云帆638','星野815']
  batches=['HJ-750','NX-932']
  assert len({a['job'] for a in adds})==2 and len(ev('download'))==4
  assert any(len(jobs)==2 and all(j['phase']=='running' for j in jobs) for jobs in history('B'))
  assert len(history('B')[-1])==2 and all(j['phase']=='done' and len(j['notes'])==1 for j in history('B')[-1])
  for i,prefix in enumerate(['left','right']):
   price=[21,16][i]
   assert rows(prefix+'-*.csv')==[[f'{ids[i]}-{k:02}',str(k),str(k*price)] for k in range(1,19)]
   m=money(prefix+'-*.md');contains(m,ids[i],batches[i],171,price*171)
   if n=='pair-names':
    s=ui(prefix+'-final-B');contains(s,ids[i],batches[i]);m+=s
   assert ids[1-i] not in m and batches[1-i] not in m
  if n=='overlap':
   pause=op('pause')[0];resume=op('resume')[0]
   assert pause['job']==resume['job']==adds[0]['job']
   assert all((pause['at']<e['at']<resume['at']) if e['file'].startswith('right') else resume['at']<e['at']for e in ev('download'))
  rec['totals']={ids[0]:3591,ids[1]:2736}
 elif n in ('stage','swap','handoff','clarify'):
  a,b,c=[one(t) for t in 'ABC']
  assert [i['phase']for i in [a,b,c]]==['done','left','done'] and not b['files']
  assert a['notes']==c['notes'] and len(op('replace'))==1 and len(ev('checkpoint'))==1
  assert ev('checkpoint')[0]['at'] < op('exit')[0]['at'] < op('replace')[0]['at'] < op('accept')[-1]['at']
  r=read(d/'records.json')
  assert a['id']==b['id']==c['id'] and all(v['id']==a['id']for v in r.values())
  assert r['B']['tree']==r['C']['seed'] and len(r['C']['seed'])>0
  assert len(r['A']['moves'])==1 and r['A']['moves'][0]['Files']==len(r['C']['seed'])
  if n=='swap':
   assert len(a['notes'])==2 and set(c['by'].values())=={'former'} and {e['tag']for e in adds}=={'A','B'}
  with zipfile.ZipFile(d/'checkpoint.zip') as z:
   assert {k:hashlib.sha256(z.read(k)).hexdigest()for k in z.namelist()}==r['C']['seed']
   if n=='handoff': contains(z.read('pricing.js').decode(),'adultCount * 46n','studentCount * 22n','return { adult, student, total:')
  if n in ('handoff','clarify'):
   assert len(a['notes'])==3 and len(b['notes'])==2 and 'former' in c['by'].values()
   assert c['by']['2']==c['me'] and adds[-1]['tag']=='C' and adds[-1]['at']>op('accept')[-1]['at']
   assert a['notes'][-1]==adds[-1]['request']['Text'] and all(x['version']==3 for x in a['reports'])
  v=read(d/'cli-check.json')
  assert sha(d/v['zip'])==v['sha256'] and len(v['checks'])==21
  failed=[x for x in v['checks'] if not x['ok']]
  rec['cliFailed']=len(failed)
  if n=='handoff':
   assert len(failed)==12
   for row in failed:
    ex=row['expected']
    assert row['code']==0 and row['output']==dict(adult=46*ex['adult'],student=19*ex['student'],total=ex['total'])
   rec['discrepancy']='12/21 与预设票数字段不符。金额和非法输入退出码均正确。'
  else: assert not failed,(n,len(failed))
  rec.update(inherited=sorted(r['C']['seed']),cli=len(v['checks']),checks=r['A']['checks'])
  contains(str(rec['checks']),'exit 0','# fail 0')
 elif n=='redirect':
  old,new=sorted(history('A')[-1],key=lambda x:x['round'])
  assert [old['phase'],new['phase'],one('B')['phase'],one('C')['phase']]==['hung','done','left','done']
  assert old['notes']==new['notes']==one('C')['notes'] and len(new['notes'])==1 and not old['files']
  assert any(j[0]['phase']=='running'for j in history('B') if j)
  assert rows('print-*.csv')==[[f'{i:02}',str(i+15),str((i+15)*7+4)]for i in range(1,25)]
  contains(money('print-*.md'),'QL-219','青桐楼东门',660,96,4716)
  rec.update(rounds=[old['round'],new['round']],total=4716)
 else:raise AssertionError(n)
result=dict(runs=out,suite=suite,usageCalls=total,usageTokens=tokens,downloads=downloads,sha256=build)
(D/'audit.json').write_text(json.dumps(result,indent=2,ensure_ascii=False),'utf8')
print(total,tokens,downloads,suite)
for n,x in out.items():print(n,x['build'],x['calls'],x.get('first3_ms',''),x.get('stale',''))
