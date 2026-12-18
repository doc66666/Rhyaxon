# Explicitly opt in to billable calls. Uses an isolated state file per suite.
[CmdletBinding()]
param(
    [switch]$Live,
    [switch]$Mesh,
    [switch]$Basket,
    [string]$CacheProbe,
    [switch]$ColdChain,
    [string]$ColdFaults,
    [switch]$Mixed,
    [switch]$Blind,
    [ValidateRange(1,3)][int]$Repeat = 1,
    [string]$RailReplay,
    [string]$ResumePaused,
    [ValidateSet('batch','memory','steer','versions','resident','vision','project','recovery','soak','changes','relay','develop','ledger','amend','autoproject','autochat','team','teamnatural','teamwork','teamgo','sandbox','rail','raillate')]
    [string[]]$Suite = @('batch','memory','steer','versions','resident','vision','project','recovery','soak','changes')
)
$ErrorActionPreference = 'Stop'
if (-not $Live) { throw 'Pass -Live to make billable DeepSeek requests.' }
$previousPath = $env:Path
$previousKey = $env:DEEPSEEK_API_KEY
$previousCold = $env:RHYAX_COLD_LIVE
$previousMesh = $env:RHYAX_MESH_TRIAL
$previousScenario = $env:RHYAX_MESH_SCENARIO
if ($Basket) { $Mesh = $true }
$previousProbe = $env:RHYAX_CACHE_PROBE
$previousRoot = $env:RHYAX_COLD_ROOT
$previousVariant = $env:RHYAX_COLD_VARIANT
if (($Mixed -or $Blind) -and -not $ColdFaults) { throw 'Use -Mixed or -Blind with -ColdFaults <trial directory>.' }
if ($Mixed -and $Blind) { throw 'Select one variant.' }
$previousReplay = $env:RHYAX_LIVE_REPLAY
$previousReplayDir = $env:RHYAX_REPLAY_DIR
$previousReplayOut = $env:RHYAX_REPLAY_OUT
$secret = $null
$failed = @()
$binary = "rhyax-test-$PID.exe"
Push-Location -LiteralPath (Split-Path -Path $PSScriptRoot -Parent)
try {
    $cache = Join-Path $env:LOCALAPPDATA 'Rhyaxon'
    $portable = Join-Path $cache 'toolchains\go1.27.5\go\bin'
    if (Test-Path -LiteralPath "$portable\go.exe") { $env:Path = "$portable;$env:Path" }
    if ([int](node -p 'parseInt(process.versions.node)') -lt 22) { throw 'Node.js 22+ is required.' }
    New-Item -ItemType Directory -Force -Path '.local\api-lab' | Out-Null
    if (-not ($RailReplay -or $ResumePaused -or $ColdChain -or $ColdFaults -or $Mesh -or $CacheProbe)) {
        go build -o ".local\api-lab\$binary" ./cmd/rhyax
        if ($LASTEXITCODE -ne 0) { throw 'Rhyax build failed.' }
    }
    if (-not $previousKey) {
        $secret = Get-Content -LiteralPath "$cache\deepseek.dpapi" -Encoding Ascii | ConvertTo-SecureString
        $env:DEEPSEEK_API_KEY = [Net.NetworkCredential]::new('', $secret).Password.Trim()
    }
    if ($CacheProbe) {
        $env:RHYAX_CACHE_PROBE = (Resolve-Path -LiteralPath $CacheProbe).Path
        go test ./internal/rhyax '-run=^TestLivePrefixProbe$' -count=1 -v -timeout=3m
        if ($LASTEXITCODE -ne 0) { throw 'Cache probe failed.' }
        return
    }
    if ($Mesh) {
        $env:RHYAX_MESH_SCENARIO = if ($Basket) { 'basket' } else { 'mesh' }
        $env:RHYAX_MESH_TRIAL = (New-Item -ItemType Directory -Path ".local\api-lab\mesh-$PID-$(Get-Date -Format 'HHmmss')").FullName
        Write-Output "Mesh results in $env:RHYAX_MESH_TRIAL"
        go test ./internal/rhyax '-run=^TestLiveMesh$' -count=1 -v -timeout=60m
        if ($LASTEXITCODE -ne 0) { throw 'Mesh trial failed.' }
        return
    }
    if ($ColdChain -or $ColdFaults) {
        $env:RHYAX_COLD_LIVE = '1'
        if ($ColdFaults) {
            $env:RHYAX_COLD_VARIANT = if ($Blind) { 'blind' } elseif ($Mixed) { 'mixed' } else { 'default' }
            $env:RHYAX_COLD_ROOT = (Resolve-Path -LiteralPath $ColdFaults).Path
            $selected = '-run=^TestLiveColdFaults$'
        } else {
            $env:RHYAX_COLD_ROOT = (New-Item -ItemType Directory -Path ".local\api-lab\cold-$PID").FullName
            $selected = '-run=^TestLiveColdChain$'
        }
        Write-Output "Cold chain results in $env:RHYAX_COLD_ROOT"
        go test ./internal/rhyax $selected -count=1 -v -timeout=43m
        if ($LASTEXITCODE -ne 0) { throw 'Cold chain trial failed.' }
        return
    }
    if ($ResumePaused) {
        $env:RHYAX_REPLAY_DIR = (Resolve-Path -LiteralPath $ResumePaused).Path
        $env:RHYAX_REPLAY_OUT = (New-Item -ItemType Directory -Path ".local\api-lab\resume-$PID").FullName
        $env:RHYAX_LIVE_REPLAY = '1'
        Write-Output "Recheck results in $env:RHYAX_REPLAY_OUT"
        go test ./internal/rhyax '-run=^TestLiveRecheckPaused$' -count=1 -v -timeout=43m
        if ($LASTEXITCODE -ne 0) { throw 'Paused release recheck failed.' }
        return
    }
    if ($RailReplay) {
        $env:RHYAX_REPLAY_DIR = (Resolve-Path -LiteralPath $RailReplay).Path
        $env:RHYAX_REPLAY_OUT = (New-Item -ItemType Directory -Path ".local\api-lab\recovery-$PID").FullName
        $env:RHYAX_LIVE_REPLAY = '1'
        Write-Output "Replay results in $env:RHYAX_REPLAY_OUT"
        go test ./internal/rhyax '-run=^TestLiveRailRecovery$' -count=1 -v -parallel=3 -timeout=22m
        if ($LASTEXITCODE -ne 0) { throw 'Rail recovery checks failed.' }
        return
    }
    foreach ($name in $Suite) {
        node scripts/live-eval.mjs --live $name.ToLowerInvariant() $binary $Repeat
        if ($LASTEXITCODE -ne 0) { $failed += $name }
    }
    if ($failed.Count) { throw "Failed suites: $($failed -join ', '). See .local/api-lab/*/report.json" }
} finally {
    $env:DEEPSEEK_API_KEY = $previousKey
    $env:RHYAX_COLD_LIVE = $previousCold
    $env:RHYAX_MESH_TRIAL = $previousMesh
    $env:RHYAX_MESH_SCENARIO = $previousScenario
    $env:RHYAX_CACHE_PROBE = $previousProbe
    $env:RHYAX_COLD_ROOT = $previousRoot
    $env:RHYAX_COLD_VARIANT = $previousVariant
    $env:RHYAX_LIVE_REPLAY = $previousReplay
    $env:RHYAX_REPLAY_DIR = $previousReplayDir
    $env:RHYAX_REPLAY_OUT = $previousReplayOut
    $env:Path = $previousPath
    if ($secret) { $secret.Dispose() }
    Remove-Item -LiteralPath ".local\api-lab\$binary" -ErrorAction SilentlyContinue
    Pop-Location
}
