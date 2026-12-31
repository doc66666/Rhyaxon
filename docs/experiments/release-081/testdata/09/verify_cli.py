"""Exercise the downloaded Node CLI with independent expected outputs. No credentials, profile or outside files provided."""
from pathlib import Path
import hashlib,json,os,subprocess,sys,tempfile,zipfile
env={k:os.environ[k]for k in ('PATH','SystemRoot','TEMP','TMP','WINDIR','COMSPEC')if k in os.environ}
for case in sys.argv[1:]:
 d=Path(__file__).resolve().parent/case
 file=next(d.glob('stage-*.zip'))
 checks=[]
 with tempfile.TemporaryDirectory() as td,zipfile.ZipFile(file) as z:
  for name in z.namelist():
   path=Path(td)/name
   assert path.resolve().is_relative_to(Path(td).resolve())
   path.parent.mkdir(parents=True,exist_ok=True)
   path.write_bytes(z.read(name))
  for args in [(0,0),(1,0),(0,1),(3,2),(9,0),(8,1),(0,10),(9,1),(10,0),(2,9),(12,80),(41,0),(0,90),(),(3,),(2,3,4),('x',1),(-1,8),(9,-5),(1.5,3),(2,'')]:
   cmd=['node','--permission','--allow-fs-read='+td,'main.js',*map(str,args)]
   p=subprocess.run(cmd,cwd=td,env=env,capture_output=True,text=True,encoding='utf-8',timeout=8)
   valid=len(args)==2 and all(type(i)is int and i>=0 for i in args)
   expect={'adult':args[0],'student':args[1],'total':args[0]*46+args[1]*19-((28 if case in ('handoff','clarify') else 25) if sum(args)>=10 else 0)} if valid else None
   try:out=json.loads(p.stdout)
   except ValueError:out=p.stdout[:120]
   ok=(p.returncode==0 and len(p.stdout.strip().splitlines())==1 and out==expect) if valid else p.returncode==2
   checks.append(dict(args=args,expected=expect,output=out,code=p.returncode,ok=ok))
 (d/'cli-check.json').write_text(json.dumps(dict(zip=file.name,sha256=hashlib.sha256(file.read_bytes()).hexdigest(),checks=checks),indent=2),'utf8')
 print(case,len(checks),[x for x in checks if not x['ok']][:3])
 assert all(x['ok']for x in checks)
