"""Post-run check only. Re-run the exact downloaded code in a new temporary directory."""
import os,sys,tempfile,zipfile,subprocess,shutil,hashlib
from pathlib import Path
D=Path(__file__).resolve().parent
z=D/'journal-fixed'/'delivery-2-project.zip'
if hashlib.sha256(z.read_bytes()).hexdigest()!='be5b4ee7525d67361663ced0c106f00436107e04dc72dbb4df3aa8d30cdb3907':raise SystemExit('Review the downloaded artifact first')
with tempfile.TemporaryDirectory() as t:
 dest=Path(t)
 with zipfile.ZipFile(z)as a:
  assert all((dest/n).resolve().is_relative_to(dest)for n in a.namelist())
  a.extractall(t)
 env={k:v for k,v in os.environ.items()if k.upper()in ('SYSTEMROOT','WINDIR','COMSPEC','PATHEXT')}
 env.update(TEMP=t,TMP=t,TMPDIR=t,HOME=t,USERPROFILE=t)
 cmd=[shutil.which('node'),'--permission','--allow-fs-read='+t,'--allow-fs-write='+t,'--allow-worker','--test','--experimental-test-isolation=none','--test-reporter=tap']
 a=subprocess.run(cmd,env=env,cwd=t,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,timeout=60)
 (D/'journal-offline.log').write_bytes(a.stdout.replace(t.encode(),b'<temp>'))
 sys.exit(a.returncode)
