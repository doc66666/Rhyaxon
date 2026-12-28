param(
    [switch]$Setup,
    [switch]$DeepSeek,
    [string]$Workspace = '.',
    [int]$Port = 47831,
    [string]$Node = '',
    [string]$MeshListen = '127.0.0.1:0',
    [string]$StatePath = '.local\state.json',
    [string[]]$MeshLighthouse = @()
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
Set-Location -LiteralPath $PSScriptRoot
if ($MeshLighthouse.Count -and -not $Node) { $Node = 'auto' }
if ($DeepSeek -and $env:RHYAX_BASE_URL) { throw 'Unset RHYAX_BASE_URL before selecting the official DeepSeek service.' }
if ($env:OS -eq 'Windows_NT') {
    $network = '.\scripts\windows-network.ps1'
    # Require consent before any download, package installation or launch.
    if ($Setup) {
        & $network -Action Install -Listen $MeshListen
    } elseif ($MeshListen -notmatch '^(127\.0\.0\.1|localhost|\[::1\]):\d+$' -or !(Test-Path 'node_modules\.bin\tsc.cmd')) {
        & $network -Action Check -Listen $MeshListen
    }
}
$useCloud = $DeepSeek -or $env:DEEPSEEK_API_KEY -or $env:RHYAX_BASE_URL
if (-not $PSBoundParameters.ContainsKey('StatePath') -and ($DeepSeek -or ($env:DEEPSEEK_API_KEY -and -not $env:RHYAX_BASE_URL))) {
    $StatePath = '.local\deepseek.json'
}
$cache = Join-Path $env:LOCALAPPDATA 'Rhyaxon'
$goRoot = Join-Path $cache 'toolchains\go1.27.5'
$llamaRoot = Join-Path $cache 'toolchains\llama-b13364'
$llama = Join-Path $llamaRoot 'llama-server.exe'
$model = Join-Path $cache 'models\qwen2.5-0.5b-instruct-q4_k_m.gguf'

function Save-RhyaxDependency([string]$Url, [string]$Path, [string]$Sha256) {
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $Path) | Out-Null
    if ((Test-Path -LiteralPath $Path) -and (Get-FileHash -LiteralPath $Path).Hash -eq $Sha256) { return }
    Write-Host "Downloading $Url"
    Invoke-WebRequest -Uri $Url -OutFile "$Path.partial" -UseBasicParsing -TimeoutSec 600
    if ((Get-FileHash -LiteralPath "$Path.partial" -Algorithm SHA256).Hash -ne $Sha256) {
        throw "SHA-256 mismatch for $Path"
    }
    Move-Item -LiteralPath "$Path.partial" -Destination $Path -Force
}

function Expand-RhyaxPackage([string]$Url, [string]$Root, [string]$Sha256) {
    $archive = Join-Path $Root 'package.zip'
    Save-RhyaxDependency $Url $archive $Sha256
    tar.exe -xf $archive -C $Root
    if ($LASTEXITCODE -ne 0) { throw "Could not extract $archive" }
    Remove-Item -LiteralPath $archive
}

if ($Setup) {
    if (-not (Get-Command go -ErrorAction SilentlyContinue) -and -not (Test-Path "$goRoot\go\bin\go.exe")) {
        Expand-RhyaxPackage 'https://go.dev/dl/go1.27.5.windows-amd64.zip' $goRoot 'd32fac0b088b92c35df5c230fd5e8a71f3b68c5196c5c53dd349cbcb989e1847'
    }
    if (-not $useCloud) {
        if (-not (Test-Path -LiteralPath $llama)) {
            Expand-RhyaxPackage 'https://github.com/ggml-org/llama.cpp/releases/download/b13364/llama-b13364-bin-win-cpu-x64.zip' $llamaRoot '312da3f8225d9626c19f3acfac6954a5efa2efff5e6cf8c506ae420b2a77e655'
        }
        Save-RhyaxDependency 'https://huggingface.co/Qwen/Qwen2.5-0.5B-Instruct-GGUF/resolve/main/qwen2.5-0.5b-instruct-q4_k_m.gguf' $model '74a4da8c9fdbcd15bd1f6d01d621410d31c6fc00986f5eb687824e7b93d7a9db'
    }
}
if (Test-Path "$goRoot\go\bin\go.exe") { $env:Path = "$goRoot\go\bin;$env:Path" }
if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw 'Run .\dev.ps1 -Setup to install Go.' }
if ($Setup -or -not (Test-Path 'node_modules\.bin\tsc.cmd')) {
    npm.cmd ci --ignore-scripts --no-audit --no-fund
    if ($LASTEXITCODE -ne 0) { throw 'npm ci failed' }
}
$binary = '.\.local\rhyax.exe'
if ($Node -or $env:OS -eq 'Windows_NT') {
    & .\scripts\with-mesh.ps1 build
    $binary = '.\.local\rhyax-mesh.exe'
} else {
    npm.cmd run build
    if ($LASTEXITCODE -ne 0) { throw 'TypeScript build failed' }
    go build -o .local\rhyax.exe ./cmd/rhyax
}
if ($LASTEXITCODE -ne 0) { throw 'Go build failed. Stop any running instance before rebuilding.' }
$flags = @('-port', $Port, '-state', $StatePath)
if ($Node) { $flags += @('-node', $Node, '-mesh-listen', $MeshListen) }
foreach ($accessFile in $MeshLighthouse) {
    $flags += @('-mesh-lighthouse', (Get-Item -LiteralPath $accessFile -ErrorAction Stop).FullName)
}
if ($PSBoundParameters.ContainsKey('Workspace')) { $flags += @('-workspace', $Workspace) }
if (-not $useCloud) {
    if (-not (Test-Path -LiteralPath $llama) -or -not (Test-Path -LiteralPath $model)) {
        throw 'Run .\dev.ps1 -Setup or configure RHYAX_BASE_URL and RHYAX_MODEL.'
    }
    $flags += @('-llama', $llama, '-gguf', $model)
}
if ($DeepSeek -and -not $env:DEEPSEEK_API_KEY) {
    $file = Join-Path $cache 'deepseek.dpapi'
    if (-not (Test-Path -LiteralPath $file)) { & .\configure-deepseek.ps1 }
    $secret = Get-Content -LiteralPath $file -Encoding Ascii | ConvertTo-SecureString
    try {
        $env:DEEPSEEK_API_KEY = [Net.NetworkCredential]::new('', $secret).Password.Trim()
        if (-not $env:DEEPSEEK_API_KEY) { throw 'The saved DeepSeek key is empty.' }
        & $binary @flags
    } finally {
        $secret.Dispose()
        Remove-Item Env:DEEPSEEK_API_KEY -ErrorAction SilentlyContinue
    }
} else {
    & $binary @flags
}
