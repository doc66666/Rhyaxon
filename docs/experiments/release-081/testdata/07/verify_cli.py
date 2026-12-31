import random,sys,subprocess,json,zipfile,tempfile,hashlib,os
from pathlib import Path
D=Path(__file__).resolve().parent/sys.argv[1]
z=next(D.glob("download-A-*.zip"))
temp=tempfile.TemporaryDirectory()
cwd=Path(temp.name)
with zipfile.ZipFile(z) as f:
 for n in f.namelist():
  p=(cwd/n).resolve()
  assert p.is_relative_to(cwd) and p.suffix in ('.js','.cjs','.mjs','.md','.json','.txt')
  p.parent.mkdir(parents=True,exist_ok=True)
  p.write_bytes(f.read(n))
def expected(items):
 stock=12
 seen=set()
 bad=0
 for r in items:
  if r['id'] in seen:continue
  seen.add(r['id'])
  n=r['n']
  next_stock=stock-n if r['op']=='borrow' else stock+n
  if r['op'] not in ('borrow','return') or n<1 or type(n)!=int or not 0<=next_stock<=12:bad+=1
  else:stock=next_stock
 return dict(stock=stock,out=12-stock,rejected=bad)
rng=random.Random(331)
cases=[[],[dict(id='甲',op='borrow',n=12),dict(id='乙',op='return',n=13),dict(id='丙',op='return',n=11)],[dict(id='a',op='borrow',n=14),dict(id='a',op='borrow',n=7)]]
for i in range(37):
 cases.append([dict(id='记录'+str(rng.randrange(i*3+1)),op=rng.choice(['borrow','return','borrow','return','bad']),n=rng.choice([0,-1,0.5,14,12,6,2,3,8,9,1,1,1,1])) for _ in range(i*3+1)])
report=[]
for case in cases:
 inp=json.dumps(case,ensure_ascii=False)
 r=subprocess.run(['node','--permission','--allow-fs-read='+str(cwd),'main.js'],cwd=cwd,input=inp,encoding='utf8',capture_output=True,timeout=7)
 try: got=json.loads(r.stdout)
 except ValueError:got=None
 expected_data=expected(case)
 report.append(dict(input=case,want=expected_data,got=got,stderr=r.stderr,ok=r.returncode==0 and len(r.stdout.strip().splitlines())==1 and got==expected_data))
(D/'cli-check.json').write_text(json.dumps(dict(sha=hashlib.sha256(z.read_bytes()).hexdigest(),cases=report),ensure_ascii=False,indent=1),'utf8')
print(D.name,sum(r['ok'] for r in report),'/',len(report))
for r in report:
 if not r['ok']:print(str(r)[:500]);sys.exit(1)
