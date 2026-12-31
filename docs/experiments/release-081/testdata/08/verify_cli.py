"""Black-box checks of the CLI in both downloaded archives, isolated from task profiles."""
from pathlib import Path
from hashlib import sha256
import zipfile, tempfile, json, os, subprocess, sys
D=Path(__file__).resolve().parent/'shop'
e={k:os.environ[k] for k in ('PATH','SystemRoot','TEMP','TMP','WINDIR','COMSPEC') if k in os.environ}
checks=[]
for revision in ['original','revised']:
    f=next(D.glob(revision+'-*.zip'))
    with zipfile.ZipFile(f) as z, tempfile.TemporaryDirectory() as tmp:
        for path in ('main.js','quote.js'):
            (Path(tmp)/path).write_bytes(z.read(path))
        for n in [0,1,3,4,5,6,12,275,10000]:
            p=subprocess.run(['node','--permission','--allow-fs-read='+tmp,'main.js',str(n)],cwd=tmp,env=e,capture_output=True,text=True,timeout=8)
            off=2*n if n>=5 and revision=='revised' else 0
            want=dict(books=n,total=18*n-off)
            if revision=='revised':want['saved']=off
            got=json.loads(p.stdout)
            ok=p.returncode==0 and len(p.stdout.strip().splitlines())==1 and want==got
            checks.append(dict(zip=f.name,sha256=sha256(f.read_bytes()).hexdigest(),units=n,expected=want,actual=got,ok=ok))
(D/'cli-check.json').write_text(json.dumps(checks,ensure_ascii=False,indent=2),'utf8')
assert all(x['ok'] for x in checks)
print('CLI PASS',len(checks))
