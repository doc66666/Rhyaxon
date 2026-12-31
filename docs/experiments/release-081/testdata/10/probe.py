"""Independent checks against the original UI downloads, without a model or server."""
import hashlib,json,os,subprocess,sys,tempfile,zipfile,itertools
from pathlib import Path
D=Path(__file__).resolve().parent
env={k:os.environ[k] for k in ('PATH','SystemRoot','TEMP','TMP','WINDIR','COMSPEC') if k in os.environ}
def theater():
 for a,b in [(0,0),(1,0),(0,1),(3,2),(9,0),(8,1),(0,10),(9,1),(10,0),(2,9),(12,80),(41,0),(0,90)]:
  yield (a,b),dict(adult=a,student=b,total=46*a+19*b-28*int(a+b>=10))
 for args in [(),(3,),(2,3,4),('x',1),(-1,8),(9,-5),(1.5,3),(2,'')]:yield args,None
def freight():
 for g,zone,level in itertools.product([1,999,1000,1001,1499,1500,1501,2350,4000,4001,26000],['near','far'],['vip','std']):
  steps=max(0,(g-501)//500)
  base,cost=(8,3) if zone=='near' else (15,7)
  extra=cost*steps
  amount=base+((4*extra+2)//5 if level=='vip' else extra)
  yield (g,zone,level),dict(steps=steps,base=base+extra,pay=min(55,amount))
 for args in [(),(2,'near'),(3,'far','vip',7),(0,'near','vip'),('-4','far','vip'),('1.5','near','vip'),(500,'bad','std'),(3,'near','yes')]:yield args,None
def ledger():
 for minutes,member in itertools.product([0,1,10,11,12,13,20,26,27,28,42,43,57,58,72,73,87,88,103,118,119,1439],['vip','std']):
  start=23*60+50
  end=(start+minutes)%1440
  blocks=max(0,(minutes-12+14)//15)
  charge=210*max(0,blocks-2*int(member=='vip'))
  yield ('23:50','%02d:%02d'%divmod(end,60),member),dict(minutes=minutes,units=blocks,cents=min(charge,980))
 for start,end,minutes,units in [('07:01','07:42',41,2),('01:00','00:59',1439,96),('00:00','00:00',0,0),('23:59','00:12',13,1)]:
  for member in ['std','vip']:
   yield (start,end,member),dict(minutes=minutes,units=units,cents=min(980,210*max(0,units-2*int(member=='vip'))))
 for args in [(),('12:00','14:00'),('12:00','14:00','std','x'),('24:00','06:00','vip'),('00:60','05:00','std'),('0:00','01:00','vip'),('10:00','x','vip'),('10:00','11:00','aa')]:yield args,None
def run(case,expectations):
 d=D/case
 z,=[f for f in d.glob('*.zip') if f.name!='checkpoint.zip']
 checks=[]
 with tempfile.TemporaryDirectory() as td,zipfile.ZipFile(z)as src:
  assert src.testzip() is None
  for name in src.namelist():
   p=Path(td)/name
   assert p.resolve().is_relative_to(Path(td).resolve())
   p.parent.mkdir(parents=True,exist_ok=True)
   p.write_bytes(src.read(name))
  for args,exp in expectations:
   p=subprocess.run(['node','--permission','--allow-fs-read='+td,'main.js',*map(str,args)],cwd=td,env=env,capture_output=True,text=True,encoding='utf-8',timeout=10)
   try:out=json.loads(p.stdout)
   except ValueError:out=p.stdout[:250]
   ok=p.returncode==2 if exp==None else p.returncode==0 and len(p.stdout.strip().splitlines())==1 and out==exp and all(type(k)==int for k in out.values())
   checks.append(dict(args=args,expected=exp,output=out,code=p.returncode,ok=ok,stderr=p.stderr[:160]))
 failed=[x for x in checks if not x['ok']]
 (d/'cli-check.json').write_text(json.dumps(dict(zip=z.name,sha256=hashlib.sha256(z.read_bytes()).hexdigest(),checks=checks),indent=2,ensure_ascii=False),'utf8')
 print(case,len(checks),len(failed),failed[:1])
 return not failed
if __name__=='__main__':
 passed=[run(n,theater() if n.startswith('clarify') else ledger() if n.startswith('ledger') else freight())for n in sys.argv[1:]]
 sys.exit(not all(passed))
