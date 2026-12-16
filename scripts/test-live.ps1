# Explicitly opt in to billable calls. Uses an isolated state file per suite.
[CmdletBinding()]
param(
    [switch]$Live,
    [ValidateSet('batch','memory','steer','versions','resident','vision','project','recovery','soak','changes')]
    [string[]]$Suite = @('batch','memory','steer','versions','resident','vision','project','recovery','soak','changes')
)
$ErrorActionPreference = 'Stop'
if (-not $Live) { throw 'Pass -Live to make billable DeepSeek requests.' }
$previousPath = $env:Path
$previousKey = $env:DEEPSEEK_API_KEY
$secret = $null
$failed = @()
Push-Location -LiteralPath (Split-Path -Path $PSScriptRoot -Parent)
try {
    $cache = Join-Path $env:LOCALAPPDATA 'Rhyaxon'
    $portable = Join-Path $cache 'toolchains\go1.27.5\go\bin'
    if (Test-Path -LiteralPath "$portable\go.exe") { $env:Path = "$portable;$env:Path" }
    if ([int](node -p 'parseInt(process.versions.node)') -lt 22) { throw 'Node.js 22+ is required.' }
    New-Item -ItemType Directory -Force -Path '.local\api-lab' | Out-Null
    go build -o .local\api-lab\rhyax-test.exe ./cmd/rhyax
    if ($LASTEXITCODE -ne 0) { throw 'Rhyax build failed.' }
    if (-not $previousKey) {
        $secret = Get-Content -LiteralPath "$cache\deepseek.dpapi" -Encoding Ascii | ConvertTo-SecureString
        $env:DEEPSEEK_API_KEY = [Net.NetworkCredential]::new('', $secret).Password.Trim()
    }
    foreach ($name in $Suite) {
        node scripts/live-eval.mjs --live $name.ToLowerInvariant()
        if ($LASTEXITCODE -ne 0) { $failed += $name }
    }
    if ($failed.Count) { throw "Failed suites: $($failed -join ', '). See .local/api-lab/*/report.json" }
} finally {
    $env:DEEPSEEK_API_KEY = $previousKey
    $env:Path = $previousPath
    if ($secret) { $secret.Dispose() }
    Pop-Location
}
