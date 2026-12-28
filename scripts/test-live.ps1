# Explicitly opt in to billable calls. Uses an isolated state file per suite.
[CmdletBinding()]
param(
    [switch]$Live,
    [ValidateSet('basket','mesh','rail')][string]$Simple,
    [ValidateSet('low','high','max')][string]$Effort,
    [ValidateSet('OpenAI','DeepSeek')][string]$CompareProvider,
    [string]$ContinueStrict,
    [switch]$Mesh,
    [switch]$Basket,
    [switch]$Library,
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
if (-not $Live) { throw 'Pass -Live to make billable model requests.' }
$previousPath = $env:Path
$previousKey = $env:DEEPSEEK_API_KEY
$previousOpenAI = $env:OPENAI_API_KEY
$previousCompare = $env:RHYAX_SIMPLE_COMPARE
$previousStrictCompare = $env:RHYAX_STRICT_COMPARE
$previousStrictCheckpoint = $env:RHYAX_STRICT_CHECKPOINT
if ($ContinueStrict -and (-not $CompareProvider -or -not $Basket)) { throw 'Use -ContinueStrict with -Basket -CompareProvider.' }
if ($CompareProvider -and ((-not $Simple -and -not $Basket) -or ($Simple -and $Basket) -or $CacheProbe -or $Library -or $ColdChain -or $ColdFaults -or $RailReplay -or $ResumePaused -or ($Effort -and $Effort -ne 'low'))) {
    throw 'Use -CompareProvider with either -Simple <project> or -Basket for the guarded strict parallel pair. Comparison effort is fixed at low.'
}
$previousCold = $env:RHYAX_COLD_LIVE
$previousMesh = $env:RHYAX_MESH_TRIAL
$previousScenario = $env:RHYAX_MESH_SCENARIO
$previousSimple = $env:RHYAX_SIMPLE_TRIAL
$previousSimpleScenario = $env:RHYAX_SIMPLE_SCENARIO
$previousEffort = $env:RHYAX_EFFORT
if ($Effort -and -not $Simple) { throw '-Effort requires -Simple.' }
if ($Library -and $Basket) { throw 'Select one project scenario.' }
if ($Basket -or $Library) { $Mesh = $true }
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
    if (-not ($Simple -or $RailReplay -or $ResumePaused -or $ColdChain -or $ColdFaults -or $Mesh -or $CacheProbe)) {
        go build -o ".local\api-lab\$binary" ./cmd/rhyax
        if ($LASTEXITCODE -ne 0) { throw 'Rhyax build failed.' }
    }
    $env:RHYAX_SIMPLE_COMPARE = $null
    $env:RHYAX_STRICT_COMPARE = $null
    $env:RHYAX_STRICT_CHECKPOINT = $null
    $env:OPENAI_API_KEY = $null
    if ($CompareProvider -eq 'OpenAI') {
        $env:DEEPSEEK_API_KEY = $null
        if ($previousOpenAI) {
            $env:OPENAI_API_KEY = $previousOpenAI
        } else {
            $keyPath = Join-Path $cache 'openai.dpapi'
            if (-not (Test-Path -LiteralPath $keyPath)) { throw 'Run configure-openai.ps1 to save the OpenAI test key first.' }
            $secret = Get-Content -LiteralPath $keyPath -Encoding Ascii | ConvertTo-SecureString
            $env:OPENAI_API_KEY = [Net.NetworkCredential]::new('', $secret).Password.Trim()
        }
    } elseif (-not $previousKey) {
        $secret = Get-Content -LiteralPath "$cache\deepseek.dpapi" -Encoding Ascii | ConvertTo-SecureString
        $env:DEEPSEEK_API_KEY = [Net.NetworkCredential]::new('', $secret).Password.Trim()
    }
    if ($Simple) {
        $tag = "simple-$Simple"
        if ($CompareProvider) {
            $env:RHYAX_SIMPLE_COMPARE = $CompareProvider.ToLowerInvariant()
            $tag = "compare-$CompareProvider-$Simple"
        }
        if ($Effort) { $env:RHYAX_EFFORT = $Effort }
        $env:RHYAX_SIMPLE_SCENARIO = $Simple.ToLowerInvariant()
        $env:RHYAX_SIMPLE_TRIAL = (New-Item -ItemType Directory -Path ".local\api-lab\$tag-$PID-$(Get-Date -Format 'yyyyMMdd-HHmmss')").FullName
        Write-Output "Simple results in $env:RHYAX_SIMPLE_TRIAL"
        go test ./internal/rhyax '-run=^TestLiveSimple$' -count=1 -v -timeout=60m
        if ($LASTEXITCODE -ne 0) { throw 'Simple trial incomplete. See the trial report.' }
        return
    }
    if ($CacheProbe) {
        $env:RHYAX_CACHE_PROBE = (Resolve-Path -LiteralPath $CacheProbe).Path
        go test ./internal/rhyax '-run=^TestLivePrefixProbe$' -count=1 -v -timeout=3m
        if ($LASTEXITCODE -ne 0) { throw 'Cache probe failed.' }
        return
    }
    if ($Mesh) {
        $env:RHYAX_MESH_SCENARIO = if ($Basket) { 'basket' } elseif ($Library) { 'library' } else { 'mesh' }
        $tag = 'mesh'
        $testName = 'TestLiveMesh'
        if ($CompareProvider) {
            $env:RHYAX_STRICT_COMPARE = $CompareProvider.ToLowerInvariant()
            if ($ContinueStrict) {
                $checkpoint = Get-Item -LiteralPath $ContinueStrict
                if ($checkpoint.Parent.FullName -ne (Resolve-Path -LiteralPath '.local/api-lab').Path -or $checkpoint.Name -notlike "strict-$CompareProvider-basket-*") { throw 'Expected a previous local task of the same provider.' }
                $env:RHYAX_STRICT_CHECKPOINT = $checkpoint.FullName
            }
            $testName = 'TestLiveStrictPair'
            $tag = "strict-$CompareProvider-basket"
        }
        $env:RHYAX_MESH_TRIAL = (New-Item -ItemType Directory -Path ".local\api-lab\$tag-$PID-$(Get-Date -Format 'yyyyMMdd-HHmmss')").FullName
        Write-Output "Mesh results in $env:RHYAX_MESH_TRIAL"
        go test ./internal/rhyax ("-run=^" + $testName + '$') -count=1 -v -timeout=60m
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
        $env:RHYAX_REPLAY_OUT = (New-Item -ItemType Directory -Path ".local\api-lab\resume-$PID-$([guid]::NewGuid().ToString('N').Substring(0,8))").FullName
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
    $env:OPENAI_API_KEY = $previousOpenAI
    $env:RHYAX_SIMPLE_COMPARE = $previousCompare
    $env:RHYAX_STRICT_COMPARE = $previousStrictCompare
    $env:RHYAX_STRICT_CHECKPOINT = $previousStrictCheckpoint
    $env:RHYAX_COLD_LIVE = $previousCold
    $env:RHYAX_MESH_TRIAL = $previousMesh
    $env:RHYAX_MESH_SCENARIO = $previousScenario
    $env:RHYAX_SIMPLE_TRIAL = $previousSimple
    $env:RHYAX_SIMPLE_SCENARIO = $previousSimpleScenario
    $env:RHYAX_EFFORT = $previousEffort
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
