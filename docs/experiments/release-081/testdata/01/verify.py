"""Re-run synthetic test deliverables in throwaway copies, without calling a model."""
import tempfile, pathlib, json, itertools, csv, hashlib, subprocess, shutil, collections, re, os
root=pathlib.Path(__file__).parent
read=lambda p:json.loads(p.read_text(encoding="utf-8-sig"))
sha=lambda p:hashlib.sha256(p.read_bytes()).hexdigest()
out={}
def one(batch,name):
 files=list((root/batch).rglob(name))
 assert len(files)==1,files
 return files[0]
def run(src,files,args,output=None):
 with tempfile.TemporaryDirectory() as tmp:
  for f in files:shutil.copy(src/f,tmp)
  env={k:v for k,v in os.environ.items() if k.upper() in ['TEMP','TMP','SYSTEMROOT','PATH','COMSPEC','WINDIR']}
  r=subprocess.run(['node']+args,cwd=tmp,capture_output=True,timeout=15,env=env)
  assert not r.returncode,r.stderr[:300]
  text=r.stdout.decode('utf8','replace')
  if output:return read(pathlib.Path(tmp)/output) if (pathlib.Path(tmp)/output).exists() else json.loads(text)
  return text
fee=one("single/S/work","fee.cjs")
f=run(fee.parent,["fee.cjs","fee.test.cjs"],["--test"])
out['feeTests']=f.splitlines()[-8:]
out['feeProbe']=run(fee.parent,["fee.cjs"],["-e",'''const f=require('./fee.cjs'),a=require('node:assert/strict');for(let i=0;i<=1440;i++)a.equal(f(i),Math.min(600,Math.ceil(Math.max(0,i-30)/15)*125));for(let v of [-1,'4',1.2,NaN])a.throws(()=>f(v));console.log('1445 passed')''']).strip()
merge=one("joint/A/work","merge.js")
out['mergedTests']=run(merge.parent,["merge.js","merge.test.js"],["--test"]).splitlines()[-8:]
out['mergeProbe']=run(merge.parent,["merge.js"],["-e",'''const {merge}=require('./merge.js'),a=require('node:assert/strict');let intervals=[];for(let i=-2;i<=3;i++)for(let j=i;j<=3;j++)intervals.push([i,j]);let count=0;for(const x of intervals)for(const y of intervals)for(const z of intervals){const t=[x,y,z],copy=structuredClone(t);let covered=new Set(t.flatMap(([i,j])=>Array.from({length:2*(j-i)+1},(_,k)=>i+k/2)));let expected=[];for(let p=-2;p<=3;p+=.5)if(covered.has(p)){if(!covered.has(p-.5))expected.push([p,p]);else expected.at(-1)[1]=p}a.deepEqual(merge(t),expected);a.deepEqual(t,copy);count++}a.throws(()=>merge([[4,3]]),RangeError);a.deepEqual(merge([]),[]);console.log(count+' triples, reversed and empty passed')''']).strip()
out['delegations']=[]
for p in sorted((root/'delegated/J/state.json.network/deliveries').glob('*/calc.cjs')):
 peer=next(home for home in ['K','L1'] if (root/'delegated'/home/'state.json.network/deliveries'/p.parent.name).is_dir())
 checks={}
 for name in ["calc.cjs","totals.json"]:
  dest=p.parent/name
  assert sha(dest)==sha(root/'delegated'/peer/'state.json.network/deliveries'/p.parent.name/name)
  assert sha(dest) in {sha(t) for t in (root/'delegated'/peer/'work').rglob(name)}
  checks[name]=sha(dest)
 data=run(p.parent,['calc.cjs'],['calc.cjs'],'totals.json')
 assert data==read(p.with_name('totals.json'))==dict(total=410,byPerson={'甲':120,'乙':290})
 out['delegations'].append(dict(peer=peer,digests=checks,rerun=data))
assert len(out['delegations'])==2
p=one('crash2/R/work','pack.js')
b=run(p.parent,['pack.js'],['pack.js'],'best.json')
assert b==read(p.with_name('best.json'))
possible=[]
for u in itertools.product([0,1],repeat=6):
 w=sum(a*x for a,x in zip([6,4,2,5,3,1],u))
 if w<=12:possible.append((sum(a*x for a,x in zip([16,12,9,14,11,3],u)),''.join(k for k,x in zip('ABCDEF',u) if x)))
assert len(possible)==b['feasibleCount']==42 and max(possible)==(39,'ACEF') and b['maxBenefit']==39
assert [''.join(k['selectedItems']) for k in b['bestCombinations']]==['ACEF']
out['packing']=dict(checked=64,feasible=len(possible),best=max(possible))
p=one('single/S/work','ledger.csv')
with p.open(encoding="utf-8-sig") as f:rows=list(csv.DictReader(f))
totals=collections.Counter()
for r in rows:
 if r['record_type']=='detail':totals[r['store']]+=int(r['net_contribution_fen'])
assert totals=={'甲店':1010,'乙店':830}
out['ledger']=totals
a=read(one("single/S/work","schedule.json"))
toMin=lambda t:60*int(t[:2])+int(t[-2:])
mins=collections.Counter(k for x in a['assignments'] for k in range(toMin(x['start']),toMin(x['end'])))
assert len(mins)==235 and sum(v>1 for v in mins.values())==15 and max(mins)-min(mins)+1-len(mins)==25
out['shift']=dict(minutes=len(mins),overlap=15,gap=25)
boxes=[one('hub/'+x+'/work','boxes.csv') for x in ['T1','T0','T9']]
assert len({sha(p) for p in boxes})==1
with boxes[0].open(encoding='utf-8-sig') as f: rows=list(csv.reader(f))[1:]
assert rows==[['00','C'],['01','A;C'],['03','A;B'],['04','B;C'],['09','A;B'],['10','C'],['11','A']]
out['boxes']={'count':len(rows),'sha256':sha(boxes[0])}
assert str(boxes[0]) in read(root/'path/restored-T1-ui.json')['text']
with one('chain/N1/work','*.csv').open(encoding='utf-8-sig') as f: rows=list(csv.reader(f))[1:4]
assert [r[-1] for r in rows]==['976.23','698.10','-12.51']
out['currency']=rows
out['display']={}
for folder in root.iterdir():
 if not folder.is_dir() or not (folder/"events.jsonl").exists():continue
 pages=list(folder.glob('*-ui.json'))
 if not pages:continue
 stats=collections.Counter(e['event'] for e in map(json.loads,(folder/'events.jsonl').read_text(encoding='utf-8-sig').splitlines()))
 out['display'][folder.name]=dict(views=len(pages),js=stats['js-error'],http=stats['http-error'],rawIDs=[p.name for p in pages if re.search(r'u-[a-f0-9]{32}',read(p)['text'])],badPaths=[p.name for p in pages if re.search(r'[/\\]任务-\d+',read(p)['text'])])
(root/'results.json').write_text(json.dumps(out,ensure_ascii=False,indent=2),encoding='utf-8')
print('All independent checks passed.',sum(d['views'] for d in out["display"].values()),"UI captures")
