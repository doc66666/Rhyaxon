"""Stand-alone comparison with the same regular site server, after the task ends."""
from pathlib import Path
import os,sys,tempfile,json,subprocess,shutil,zipfile,hashlib
D=Path(__file__).resolve().parent
d=D/'archive'
for n,want in [('candidate-01','be6b8175705c'),('candidate-02','01cda8537477'),('delivery-2-project','77cf0858eb33')]:
 pack=d/(n+'.zip')
 with zipfile.ZipFile(pack) as a:
  j=json.dumps({k:a.read(k).decode()for k in a.namelist()},sort_keys=True,ensure_ascii=False,separators=(',',':'))
  for c in '<>&\u2028\u2029':j=j.replace(c,'\\u%04x'%ord(c))
  assert hashlib.sha256(j.encode()).hexdigest().startswith(want)
 with tempfile.TemporaryDirectory()as t:
  clean={k:v for k,v in os.environ.items()if k.upper()in ('COMSPEC','SYSTEMROOT','WINDIR','PATHEXT','PROGRAMFILES','PROGRAMFILES(X86)')}
  clean.update(TMP=t,TEMP=t,TMPDIR=t)
  serve=subprocess.Popen([D/'verify-views.exe',pack],env=clean,stdin=subprocess.PIPE,stdout=subprocess.PIPE,text=True)
  try:
   url=serve.stdout.readline().strip()
   assert url.startswith("http://127.0.0.1:")
   with zipfile.ZipFile(pack)as a:
    assert all((Path(t)/k).resolve().is_relative_to(Path(t))for k in a.namelist())
    a.extractall(t)
   result=subprocess.run([shutil.which('node'),'--permission','--allow-fs-read='+t,'--test','--experimental-test-isolation=none','--test-reporter=tap'],env={**clean,'SHELF_URL':url},cwd=t,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,timeout=35)
   (D/('http-'+n+'.log')).write_bytes(result.stdout.replace(t.encode(),b'<temp>'))
   result.check_returncode()
   subprocess.run([shutil.which('node'),D/'readers.mjs',url,d,n],env={**clean,'LAB_PW':os.environ['LAB_PW']},check=True,timeout=55)
  finally:
   serve.stdin.close()
   serve.wait(timeout=6)
