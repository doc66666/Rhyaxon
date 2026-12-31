import concurrent.futures,subprocess,pathlib,os,sys,re,json,time
base=pathlib.Path(__file__).parent
binary=base/'iteration.test.exe'
tests=(base/'tests.txt').read_text(encoding='utf-8-sig').splitlines()
names=[t for t in tests if re.fullmatch('Test[A-Za-z0-9_]+',t)]
assert len(names)==len(tests)
groups=[names[k:k+5] for k in range(0,len(names),5)]
def run(i):
 f=base/'suite'/f'{i:03}.txt'
 with f.open('wb') as o:
  result=subprocess.run([str(binary),'-test.v','-test.timeout=12m','-test.run=^('+'|'.join(groups[i])+')$'],stdout=o,stderr=subprocess.STDOUT,env=dict(os.environ,GOMAXPROCS='4'))
 print(i,result.returncode,flush=True)
 return result.returncode
(base/'suite').mkdir(exist_ok=True)
queue=sorted(range(len(groups)),key=lambda i: (0 if any(name.startswith('TestProjectDiscovery') for name in groups[i]) else 1 if any(re.match('Test(.*Swarm|.*Project|Dock|Coop|.*Mesh|Sparse|Plan|.*Failover|.*Recovery)',name) for name in groups[i]) else 2,i))
with concurrent.futures.ThreadPoolExecutor(max_workers=5) as pool:
 status=list(pool.map(run,queue))
sys.exit(int(any(status)))
