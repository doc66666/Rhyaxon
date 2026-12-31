from pathlib import Path
import hashlib,tempfile,zipfile,subprocess,sys,json
D=Path(__file__).resolve().parent
with tempfile.TemporaryDirectory() as tmp,zipfile.ZipFile(D/'evidence.zip')as z:
 target=Path(tmp)
 assert all((target/name).resolve().is_relative_to(target)for name in z.namelist())
 z.extractall(tmp)
 lines=(target/'SHA256SUMS').read_text(encoding='utf-8').splitlines()
 for ln in lines:
  digest,path=ln.split("  ",1)
  assert hashlib.sha256((target/path).read_bytes()).hexdigest()==digest
 assert len(lines)+1==len(z.namelist())
 print('SHA256',len(lines),'matched')
 before=json.loads((target/'audit.json').read_text('utf-8'))
 from html.parser import HTMLParser
 class Links(HTMLParser):
  def handle_starttag(self,tag,pairs):
   for k,val in pairs:
    if k in ('href','src') and val and not val.startswith('#'):
     assert (target/val.split('#')[0]).is_file(),val
 Links().feed((target/'index.html').read_text('utf-8'))
 print('PASS offline links')
 for name in ['verify.py','audit.py','summary.py','report.py']:
  p=subprocess.run([sys.executable,'-X','utf8',name]+(list(before['runs']) if name=='verify.py' else []),cwd=tmp,capture_output=True,text=True,encoding='utf-8')
  if p.returncode:
   print(p.stdout[-450:],p.stderr[-590:])
   p.check_returncode()
  print('PASS from archive',name)
 assert before==json.loads((target/'audit.json').read_text('utf-8'))
 assert all((target/name).read_bytes()==(D/name).read_bytes() for name in ['README.md','index.html']+[k+'/checks.json' for k in before['runs']])
 print('PASS same audit summary',len(before["runs"]))
