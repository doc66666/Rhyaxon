"""Verified inputs for the self-contained Windows release. For the build host only."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import urllib.request
import zipfile

SDK = Path(__file__).resolve().parents[1] / '.local/desktop-build/sdk'
SDK.mkdir(parents=True, exist_ok=True)
GO = 'go1.27.5.windows-amd64.zip'
PYTHON = 'python-3.13.17-embed-amd64.zip'
NODE = 'node-v24.24.0-win-x64.zip'
GIT = 'MinGit-2.56.1.2-64-bit.zip'
URLS = {
    NODE: ('https://nodejs.org/dist/v24.24.0/'+NODE, '97cde0e6f2bfc44422cdb37ea507ca06f257b8bd70852ee532d44684e46561fc'),
    GIT: ('https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/'+GIT, 'e9a9cad9be796c049d2bf709aadb728d85615011675b8e0c67548bda66f30d28'),
    GO: ('https://dl.google.com/go/'+GO, 'd32fac0b088b92c35df5c230fd5e8a71f3b68c5196c5c53dd349cbcb989e1847'),
    PYTHON: ('https://www.python.org/ftp/python/3.13.17/'+PYTHON, '9e35319bffedab8b36ad44d8f377cb4f1733bcec257a0b6d04d94f01486ddb38'),
    'dotnet.zip': ('https://builds.dotnet.microsoft.com/dotnet/Sdk/10.0.405/dotnet-sdk-10.0.405-win-x64.zip',
                   '0f6f74b00a3a610520f722ae54ef00fdd5039df797eae23f42ed705a0d7d156759ca4aedbf888f5039d60d75e9a547e330e03e3f73a567a06c519fb09237c282'),
    'WebView2Setup.exe': ('https://go.microsoft.com/fwlink/p/?LinkId=2124703', None),
}


def verify(path, expected):
    if expected is None:
        # Microsoft services this bootstrapper in place. Verify its Authenticode chain.
        subprocess.run(['powershell.exe', '-NoProfile', '-NonInteractive', '-Command',
                        "$s = Get-AuthenticodeSignature -LiteralPath $env:RH_WEBVIEW; "
                        "if ($s.Status -ne 'Valid' -or $s.SignerCertificate.Subject -notmatch '^CN=Microsoft Corporation,') {exit 1}"],
                       check=True, env={**{k:v for k,v in os.environ.items() if k.upper() != 'PSMODULEPATH'}, 'RH_WEBVIEW': str(path)})
    else:
        digest = hashlib.sha512() if len(expected) == 128 else hashlib.sha256()
        with path.open('rb') as source:
            for buf in iter(lambda: source.read(1 << 20), b''):
                digest.update(buf)
        if digest.hexdigest() != expected:
            raise ValueError('Unexpected checksum: '+str(path))


def fetch(name):
    url, expected = URLS[name]
    previous = SDK.parent.parent/'night-tools'/name
    path = previous if name in (NODE, GIT) and previous.exists() else SDK/name
    if path.exists():
        verify(path, expected)
    else:
        with tempfile.TemporaryDirectory(dir=SDK) as tmp:
            incoming = Path(tmp) / name
            print('Fetching', name, flush=True)
            with urllib.request.urlopen(url, timeout=180) as response, incoming.open('wb') as f:
                shutil.copyfileobj(response, f)
            verify(incoming, expected)
            incoming.replace(path)
    return path


def dotnet():
    root = SDK / 'dotnet'
    archive = fetch('dotnet.zip')
    if not (root / 'sdk/10.0.405/dotnet.dll').exists():
        with zipfile.ZipFile(archive) as z:
            z.extractall(root)
    os.environ.update(DOTNET_ROOT=str(root), DOTNET_CLI_TELEMETRY_OPTOUT='1',
                      DOTNET_NOLOGO='1', NUGET_PACKAGES=str(SDK.parent/'nuget'),
                      DOTNET_CLI_HOME=str(SDK.parent))
    return root/'dotnet.exe'


def sandbox_go():
    # Match internal/sandbox/sdk_windows.go. AppContainer cannot open NUL.
    # Build the alternate cmd/go once, without changing the shipped stock SDK.
    archive = fetch(GO)
    root = SDK / 'go'
    if not (root / 'bin/go.exe').exists():
        with zipfile.ZipFile(archive) as z:
            z.extractall(SDK)
    source = root/'src/os/exec/exec.go'
    with zipfile.ZipFile(archive) as z:
        code = z.read('go/src/os/exec/exec.go').decode()
    substitutions = [('os.Open(os.DevNull)', 'os.CreateTemp("", "in-")'),
                     ('os.OpenFile(os.DevNull, os.O_WRONLY, 0)', 'os.CreateTemp("", "out-")')]
    for old, new in substitutions:
        if old not in code:
            raise ValueError('Check AppContainer overlay against this Go version')
        code = code.replace(old, new)
    target = SDK/'rhyaxon-go.exe'
    with tempfile.TemporaryDirectory(dir=SDK) as td:
        overlay = Path(td)/'exec.go'
        overlay.write_text(code, encoding='utf-8', newline='\n')
        desc = Path(td)/'overlay.json'
        desc.write_text(json.dumps({'Replace': {str(source): str(overlay)}}), encoding='utf-8')
        env = dict(os.environ, GOROOT=str(root), GOENV='off', GOWORK='off', GOFLAGS='',
                   GOTOOLCHAIN='local', GOPROXY='off', CGO_ENABLED='0', GOMAXPROCS='4')
        subprocess.run([root/'bin/go.exe','build','-trimpath','-overlay',desc,
                        '-o',target,'cmd/go'], cwd=td, env=env, check=True)
    return target


if __name__ == '__main__':
    print(sandbox_go())
