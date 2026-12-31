"""Use the same compiled client test executable, no credentials or live model tests."""
from pathlib import Path
import subprocess,os,sys,json,concurrent.futures,math,re,time
D=Path(__file__).resolve().parent
exe=D/'rhyax.test.exe'
cwd=Path.cwd()/'cmd/rhyax'
env={k:v for k,v in os.environ.items() if not any(s in k.lower() for s in ('api_key','secret','token','live_model','gpt_key'))}
env['GOMAXPROCS']='3'
def attempt(tag,tests):
 pat='^('+'|'.join(tests)+')$'
 (D/(tag+'-suite.txt')).write_text(pat,'utf8')
 with (D/(tag+'.log')).open('wb')as out:
  proc=subprocess.run([exe,'-test.v','-test.count=1','-test.timeout=40m','-test.run',pat],cwd=cwd,env=env,stdout=out,stderr=subprocess.STDOUT)
 print(tag,len(tests),proc.returncode,flush=True)
 return proc.returncode
if __name__=='__main__':
 names=[n for n in subprocess.check_output([exe,'-test.list=^Test'],cwd=cwd,env=env,encoding='utf8').splitlines()if n.startswith('Test')]
 (D/'manifest-suite.txt').write_text('\n'.join(names),'utf8')
 if len(sys.argv)>1: sys.exit(attempt(sys.argv[1],sys.argv[2:]))

 tests=[n for n in names if re.match(r"Test(Coop|Contact|Chat|Delegat|TextBlock|Project.*Recover|Plan.*Restar|Plan.*Resum|Swarm.*Restar|Swarm.*Recover)",n) and n!="TestContactDesktopFixture"]
 groups=[[],[],[],[]]
 load=[0.0]*4
 last={name:float(duration)for name,duration in re.findall(r"^--- PASS: (\w+) \(([\d.]+)s\)",(D/'subnets-1.log').read_text("utf-8"),re.M)}
 for n in sorted(tests,key=lambda n:-last.get(n,3)):
  i=load.index(min(load));groups[i].append(n);load[i]+=last.get(n,3)
 with concurrent.futures.ThreadPoolExecutor(max_workers=len(groups))as pool:
  results=list(pool.map(lambda i:attempt("final-"+str(i),groups[i]),range(len(groups))))
 sys.exit(int(any(results)))
