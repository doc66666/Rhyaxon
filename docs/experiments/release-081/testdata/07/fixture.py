import os,subprocess,sys,uuid
from pathlib import Path
D=Path(__file__).resolve().parent
env=dict(os.environ)
p=D/('contact-'+str(uuid.uuid4())+'.json')
env['RHY_CONTACT_FIXTURE']=str(p)
with (D/'desktop.log').open('wb')as f:
 t=subprocess.Popen([D/'rhyax.test.exe','-test.v','-test.run=^TestContactDesktopFixture$'],cwd=Path.cwd()/'cmd/rhyax',env=env,stdout=f,stderr=subprocess.STDOUT)
 r=subprocess.run(['node',D/'fixture.mjs'],env=env,stdout=f,stderr=subprocess.STDOUT)
 rc=t.wait(65)
sys.exit(rc or r.returncode)
