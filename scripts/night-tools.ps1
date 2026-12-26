# Assemble optional portable Windows x64 developer tools. No installer or PATH changes.
[CmdletBinding()]
param([switch]$Offline)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem
$repo = Split-Path -Parent $PSScriptRoot
$cache = (New-Item -ItemType Directory -Force -Path (Join-Path $repo '.local/night-tools')).FullName
$dest = (New-Item -ItemType Directory -Force -Path (Join-Path $repo '.local/tonight')).FullName
$result = Join-Path $dest 'Tools-Windows-x64.zip'
$node = 'node-v24.24.0-win-x64.zip'
$git = 'MinGit-2.56.1.2-64-bit.zip'
$packages = @(
    @{
        file = $node
        url = "https://nodejs.org/dist/v24.24.0/$node"
        source = 'https://nodejs.org/dist/v24.24.0/SHASUMS256.txt'
        code = 'https://nodejs.org/dist/v24.24.0/node-v24.24.0.tar.gz'
        sha = '97cde0e6f2bfc44422cdb37ea507ca06f257b8bd70852ee532d44684e46561fc'
        folder = 'node'
        strip = 'node-v24.24.0-win-x64/'
    },
    @{
        file = $git
        url = "https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/$git"
        source = 'https://github.com/git-for-windows/git/releases/tag/v2.56.1.windows.2'
        code = 'https://github.com/git-for-windows/git/tree/v2.56.1.windows.2'
        sha = 'e9a9cad9be796c049d2bf709aadb728d85615011675b8e0c67548bda66f30d28'
        folder = 'git'
        strip = ''
    }
)

function Assert-NightArchive([string]$Path, [string]$Expected) {
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash
    if ($actual -ne $Expected) { throw "SHA256 mismatch at $Path (observed $actual). No package published." }
}

foreach ($pkg in $packages) {
    $file = Join-Path $cache $pkg.file
    if (-not (Test-Path -LiteralPath $file -PathType Leaf)) {
        if ($Offline) { throw "Missing verified archive for offline build: $file" }
        $incoming = Join-Path $cache ([guid]::NewGuid().ToString('N') + '.partial')
        try {
            Invoke-WebRequest -UseBasicParsing -Uri $pkg.url -OutFile $incoming -TimeoutSec 180
            Assert-NightArchive $incoming $pkg.sha
            [IO.File]::Copy($incoming, $file, $false)
        } catch {
            throw "Could not obtain $($pkg.url) - $($_.Exception.Message)"
        } finally {
            if (Test-Path -LiteralPath $incoming) { Remove-Item -LiteralPath $incoming }
        }
    }
    Assert-NightArchive $file $pkg.sha
    Write-Output "Verified $($pkg.file)"
}

# Transfer every original file, including third-party notices and npm.
# Repack in memory per stream to avoid deep temporary extraction paths.
$draft = Join-Path $cache ([guid]::NewGuid().ToString('N') + '.zip')
try {
    $out = [IO.Compression.ZipFile]::Open($draft, [IO.Compression.ZipArchiveMode]::Create)
    try {
        $sources = @('Rhyaxon optional Windows x64 tools', 'Extract Tools beside Start.ps1. No installation is needed.',
            'Original licenses: node/LICENSE and git/LICENSE.txt. Other notices remain in their original subdirectories.')
        foreach ($pkg in $packages) {
            $sources += @('', $pkg.file, $pkg.url, "SHA256 $($pkg.sha)", "Checksums $($pkg.source)", "Upstream $($pkg.code)")
            $inputZip = [IO.Compression.ZipFile]::OpenRead((Join-Path $cache $pkg.file))
            try {
                foreach ($entry in $inputZip.Entries) {
                    if (-not $entry.FullName.StartsWith($pkg.strip, [StringComparison]::Ordinal)) { throw "Unexpected archive root" }
                    $name = $entry.FullName.Substring($pkg.strip.Length)
                    if (-not $name) { continue }
                    if ($name -match '(^/|\\|:|(^|/)\.\.(/|$))') { throw "Unsafe package path $name" }
                    $copy = $out.CreateEntry("Tools/$($pkg.folder)/$name")
                    $copy.LastWriteTime = $entry.LastWriteTime
                    if (-not $entry.Name) { continue }
                    $source = $entry.Open()
                    $target = $copy.Open()
                    try { $source.CopyTo($target) }
                    finally { $target.Dispose(); $source.Dispose() }
                }
            } finally { $inputZip.Dispose() }
        }
        $info = $out.CreateEntry('Tools/SOURCES.txt')
        $info.LastWriteTime = $copy.LastWriteTime
        $writer = [IO.StreamWriter]::new($info.Open())
        try { $writer.WriteLine(($sources -join [Environment]::NewLine)) }
        finally { $writer.Dispose() }
    } finally { $out.Dispose() }
    $verify = [IO.Compression.ZipFile]::OpenRead($draft)
    try {
        foreach ($name in 'node/node.exe','node/npm.cmd','node/node_modules/npm/bin/npm-cli.js','node/LICENSE','git/cmd/git.exe','git/LICENSE.txt','SOURCES.txt') {
            if ($verify.GetEntry("Tools/$name").Length -lt 1) { throw "Missing $name" }
        }
    } finally { $verify.Dispose() }
    [IO.File]::Copy($draft, $result, $true)
    Get-FileHash -LiteralPath $result -Algorithm SHA256
} finally {
    if (Test-Path -LiteralPath $draft) { Remove-Item -LiteralPath $draft }
}
