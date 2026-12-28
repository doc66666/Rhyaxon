"""Windows x64 desktop. No account data is included in the general installer."""
import windows_toolchain as tc
import argparse, base64, hashlib, ipaddress, json, pathlib, os, shutil, subprocess, urllib.request, zipfile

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
if not args.reuse_client:
    run('npm.cmd','run','build')
    run('go','build','-trimpath','-tags=mesh,client','-ldflags=-s -w','-o',package/'rhyaxon-node.exe','./cmd/rhyax')
with zipfile.ZipFile(sdk) as z:
    for src in ['lib_manual/netcoreapp3.0/Microsoft.Web.WebView2.Core.dll','lib_manual/netcoreapp3.0/Microsoft.Web.WebView2.WinForms.dll','runtimes/win-x64/native/WebView2Loader.dll','LICENSE.txt']:
        (package / ('WebView2-LICENSE.txt' if src=='LICENSE.txt' else pathlib.Path(src).name)).write_bytes(z.read(src))
# Regenerate both shell resources even when reusing a compiled web client.
run('node',root/'scripts/windows-icons.mjs',cache)
dotnet = tc.dotnet()


def publish(dest, bundle=None):
    cmd = [dotnet,'publish',root/'desktop/windows/Rhyaxon.csproj','-c','Release','-o',cache/dest,
           '--artifacts-path', cache/('obj-'+dest), '--source', 'https://api.nuget.org/v3/index.json']
    if bundle:
        cmd += ['-p:IsSetup=true', '-p:Bundle='+bundle.name]
    run(*cmd)


publish('publish')
shutil.copyfile(cache/'publish/Rhyaxon.exe',package/'Rhyaxon.exe')
payload=cache/'client.zip'
# Copy from the verified upstream archives, never a developer's active installation.
sources = ['Rhyaxon Windows x64 · bundled tools', 'Go cmd/go for AppContainer: scripts/windows_toolchain.py',
           'MinGit source: https://github.com/git-for-windows/git/tree/v2.56.1.windows.2',
           'Node.js source: https://nodejs.org/dist/v24.24.0/node-v24.24.0.tar.gz']
with zipfile.ZipFile(payload,'w',zipfile.ZIP_DEFLATED,compresslevel=3) as w:
    for name in ['rhyaxon-node.exe','Rhyaxon.exe','WebView2Loader.dll','WebView2-LICENSE.txt']:
        w.write(package/name,name)
    w.write(tc.fetch('WebView2Setup.exe'),'WebView2Setup.exe')
    for name in ['LICENSE.txt','ThirdPartyNotices.txt']:
        w.write(dotnet.parent/name,'Tools/dotnet/'+name)
    for archive, prefix, strip in [(tc.NODE,'node',tc.NODE[:-4]+'/'),(tc.GIT,'git',''),
                                   (tc.PYTHON,'python',''),(tc.GO,'go','go/')]:
        url,digest = tc.URLS[archive]
        sources.extend([url, 'SHA256 '+digest])
        with zipfile.ZipFile(tc.fetch(archive)) as z:
            for item in z.infolist():
                if item.is_dir(): continue
                if not item.filename.startswith(strip):
                    raise ValueError('Invalid root: '+item.filename)
                path=item.filename[len(strip):]
                if path.startswith('/') or '\\' in path or ':' in path or '..' in path.split('/'):
                    raise ValueError('Invalid archive path: '+path)
                data=z.read(item)
                if archive==tc.PYTHON and path.endswith('._pth'):
                    data+=b'\r\nLib/site-packages\r\n'
                w.writestr('Tools/'+prefix+'/'+path,data)
    # Embed importable packages (including licenses), never build packages
    # or resolve dependencies on the end user's computer.
    wheels=json.loads((root/'scripts/windows-wheels.json').read_text('ascii'))
    tc.URLS.update(wheels)
    for wheel, (url,digest) in wheels.items():
        sources.extend([url, 'SHA256 '+digest])
        with zipfile.ZipFile(tc.fetch(wheel)) as z:
            for item in z.infolist():
                path=pathlib.PurePosixPath(item.filename)
                if item.is_dir() or path.parts[0].endswith('.data'):
                    continue
                if path.is_absolute() or '..' in path.parts or ':' in item.filename or '\\' in item.filename:
                    raise ValueError('Unsafe wheel entry '+item.filename)
                w.writestr('Tools/python/Lib/site-packages/'+item.filename,z.read(item))
    w.write(tc.sandbox_go(),'Tools/go/bin/rhyaxon-go.exe')
    w.writestr('Tools/SOURCES.txt','\n'.join(sources)+'\n')
    required={'node/node.exe','node/node_modules/npm/bin/npm-cli.js','node/npm.cmd','git/cmd/git.exe',
              'go/bin/go.exe','go/bin/rhyaxon-go.exe','go/src/os/exec/exec.go','python/python.exe',
              'python/python313.zip','python/python313.dll',
              'python/Lib/site-packages/openpyxl/__init__.py','python/Lib/site-packages/pptx/__init__.py',
              'python/Lib/site-packages/pypdfium2/__init__.py'}
    if not {'Tools/'+v for v in required} <= set(w.namelist()):
        raise ValueError('Incomplete Windows runtime bundle')
    if len(w.namelist())!=len(set(n.casefold() for n in w.namelist())):
        raise ValueError('Ambiguous Windows paths')
    w.writestr('install.manifest','\n'.join(w.namelist()+['team-entry'])+'\n')


def build(name, archive):
    exe=out/name
    # Separate intermediate paths prevent private entry data leaking into a general build.
    dest='installer-'+archive.stem
    publish(dest,archive)
    shutil.copyfile(cache/dest/'Rhyaxon-Setup.exe',exe)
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
