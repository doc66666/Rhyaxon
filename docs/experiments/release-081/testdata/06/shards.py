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
 done=set()
 for l in (D/'suite.jsonl').read_text('utf8',errors='replace').splitlines():
  try:o=json.loads(l)
  except:continue
  if o.get('Package','').endswith('/cmd/rhyax')and o.get('Action')in('pass','skip'):done.add(o.get('Test'))
 todo=[n for n in names if n not in done or n.startswith(('TestDesk','TestService','TestProject','TestPlanChat','TestPlanContinue','TestTaskDesk'))]
 print('total',len(names),'new',len(todo),flush=True)
 with concurrent.futures.ThreadPoolExecutor(max_workers=4)as pool:
  jobs=[pool.submit(attempt,'shard'+str(i),todo[i::4])for i in range(4)]
  sys.exit(max(j.result()for j in jobs))
