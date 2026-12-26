"""Windows x64 desktop. No account data is included in the general installer."""
import argparse, base64, hashlib, io, ipaddress, json, pathlib, os, shutil, struct, subprocess, urllib.request, zipfile

root = pathlib.Path(__file__).resolve().parents[1]
os.chdir(root)
parser = argparse.ArgumentParser()
parser.add_argument('--private-entry', type=pathlib.Path, help='build a second, PRIVATE installer for this lighthouse')
parser.add_argument('--reuse-client', action='store_true')
args = parser.parse_args()
cache = root / '.local/desktop-build'
cache.mkdir(exist_ok=True)
package = cache / 'app'
package.mkdir(exist_ok=True)
out = root / '.local/clients/windows-amd64'
out.mkdir(exist_ok=True, parents=True)
version = '1.0.4443.33'
sdk = cache / ('WebView2.'+version+'.zip')
if not sdk.exists():
    urllib.request.urlretrieve('https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/'+version+'/microsoft.web.webview2.'+version+'.nupkg',sdk)
if hashlib.sha256(sdk.read_bytes()).hexdigest() != 'a570cb0767db31c525040c4f889aa32cedbd71ff92d5fc2e0e98b85f9530d44b':
    raise ValueError('unexpected WebView2 package')
def run(*args):
    subprocess.run([str(s) for s in args],check=True)
tools = root / '.local/tonight/Tools-Windows-x64.zip'
if not tools.is_file():
    run('powershell.exe','-NoProfile','-File',root/'scripts/night-tools.ps1')
if not args.reuse_client:
    run('npm.cmd','run','build')
    run('go','build','-trimpath','-tags=mesh,client','-ldflags=-s -w','-o',package/'rhyaxon-node.exe','./cmd/rhyax')
with zipfile.ZipFile(sdk) as z:
    for src in ['lib/net462/Microsoft.Web.WebView2.Core.dll','lib/net462/Microsoft.Web.WebView2.WinForms.dll','runtimes/win-x64/native/WebView2Loader.dll','LICENSE.txt']:
        (package / ('WebView2-LICENSE.txt' if src=='LICENSE.txt' else pathlib.Path(src).name)).write_bytes(z.read(src))
if not (cache/'brand.ico').exists():
    png=subprocess.check_output(['node','--input-type=module','-e',"""
    import {chromium} from 'playwright-core';import {readFileSync} from 'node:fs'
    const b=await chromium.launch({channel:'chrome',headless:true})
    const p=await b.newPage({viewport:{width:256,height:256}})
    const svg=readFileSync('assets/rhyaxon.svg','utf8')
    await p.setContent('<style>body{margin:0;background:transparent}svg{width:1414px;height:256px;color:#d0e2fa;background:#101b29;border-radius:50px}</style>'+svg)
    process.stdout.write(await p.screenshot({omitBackground:true}));await b.close()
    """])
    (cache/'brand.ico').write_bytes(struct.pack('<HHHBBBBHHII',0,1,1,0,0,0,0,1,32,len(png),22)+png)
signature=cache/'signature.png'
signature.write_bytes(subprocess.check_output(['node','--input-type=module','-e',"""
import {chromium} from 'playwright-core'
import {readFileSync} from 'node:fs'
const b=await chromium.launch({channel:'chrome',headless:true})
const p=await b.newPage({viewport:{width:884,height:160}})
await p.setContent('<style>body{margin:0}svg{display:block;color:#e5ebf4}</style>'+readFileSync('assets/rhyaxon.svg','utf8'))
process.stdout.write(await p.screenshot({omitBackground:true}));await b.close()
"""]))
csc = pathlib.Path(os.environ['WINDIR']) / 'Microsoft.NET/Framework64/v4.0.30319/csc.exe'
def compile_cs(src, target, *flags):
    common=['/win32manifest:'+str(root/'desktop/windows/app.manifest'),root/'desktop/windows/ClientForm.cs']
    if src=='Setup.cs':
        common.append('/resource:'+str(signature)+',signature.png')
    run(csc,'/nologo','/platform:x64','/target:winexe','/codepage:65001','/optimize+','/win32icon:'+str(cache/'brand.ico'),'/out:'+str(target),'/r:System.IO.Compression.dll','/r:System.Web.Extensions.dll',*flags,*common,root/'desktop/windows'/src)
compile_cs('Desktop.cs',package/'Rhyaxon.exe',*['/r:'+str(package/('Microsoft.Web.WebView2.'+v+'.dll')) for v in ('Core','WinForms')])
compile_cs('Setup.cs',package/'Removal.exe')
payload=cache/'client.zip'
with zipfile.ZipFile(payload,'w',zipfile.ZIP_DEFLATED,compresslevel=3) as w:
    for name in ['rhyaxon-node.exe','Rhyaxon.exe','Removal.exe','WebView2Loader.dll','Microsoft.Web.WebView2.Core.dll','Microsoft.Web.WebView2.WinForms.dll','WebView2-LICENSE.txt']:
        w.write(package/name,name)
    with zipfile.ZipFile(tools) as z:
        for item in z.infolist():
            if item.is_dir():continue
            name=item.filename
            if name.startswith('Tools/git/') or name in ['Tools/node/node.exe','Tools/node/LICENSE']:
                w.writestr(name,z.read(item))
    if not {'Tools/node/node.exe','Tools/git/cmd/git.exe'} <= set(w.namelist()):raise ValueError("Incomplete tools")
    w.writestr('install.manifest','\n'.join(w.namelist()+['team-entry'])+'\n')
def build(name, archive):
    exe=out/name
    compile_cs('Setup.cs',exe,'/resource:'+str(archive)+',client.zip')
    digest=hashlib.sha256(exe.read_bytes()).hexdigest()
    exe.with_suffix('.sha256').write_text(digest+'  '+exe.name+'\n',encoding='ascii')
    print(exe.name,exe.stat().st_size,digest)
build('Rhyaxon-Setup-x64.exe',payload)
if args.private_entry:
    value=json.loads(args.private_entry.read_text(encoding='utf-8-sig'))
    if set(value)!={'address','publicKey','access'}:raise ValueError('Invalid client entry')
    ip,port=value['address'].rsplit(':',1)
    if not ipaddress.ip_address(ip) or not 0<int(port)<65536 or any(len(base64.b64decode(value[n],validate=True))!=32 for n in ['access','publicKey']):raise ValueError('Invalid endpoint')
    private=cache/'private.zip'
    shutil.copyfile(payload,private)
    with zipfile.ZipFile(private,'a') as w:
        w.writestr('team-entry',json.dumps(value))
    build('Rhyaxon-Team-PRIVATE-x64.exe',private)
