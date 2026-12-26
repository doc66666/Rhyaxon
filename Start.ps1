[CmdletBinding()]
param(
    [ValidateSet('Ask','Network','DeepSeek','OpenAI','Environment')][string]$Mode = 'Ask',
    [ValidateSet('campus','peers')][string]$Scene,
    [ValidateRange(1,65535)][int]$Port = 47831
)

$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT' -or -not [Environment]::Is64BitOperatingSystem) { throw '需要 Windows x64。' }
$source = Join-Path $PSScriptRoot 'rhyaxon.exe'
$light = Join-Path $PSScriptRoot 'lighthouse.json'
if (!(Test-Path -LiteralPath $source -PathType Leaf) -or !(Test-Path -LiteralPath $light -PathType Leaf)) {
    throw '请先将整个内部联调包解压到本机。'
}

# Keep a stable application path and a separate per-Windows-user profile.
# State, extension manifests, tools, data and identities never go into the ZIP.
$homeDir = Join-Path $env:LOCALAPPDATA 'Rhyaxon\Tonight'
if ($Scene) {
    $role = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Lab\role.txt') -Raw).Trim()
    if ($role -cnotmatch '^[ABCD]$') { throw '设备角色不正确。' }
    $guide = Join-Path $PSScriptRoot "Lab\$Scene\guides.json"
    if (!(Test-Path -LiteralPath $guide -PathType Leaf)) { throw '教学材料不完整，请重新解压。' }
    # A and B retain their original subnet. C and D use their own fresh identities.
    $slot = if ($Scene -eq 'peers' -and $role -in 'C','D') { 'classmate' } else { 'campus' }
    $homeDir = Join-Path $homeDir "Lab\$role\$slot"
    Write-Host "设备 $role / $Scene  资料与状态目录 $homeDir"
    if ($slot -eq 'classmate') { Write-Host '首次使用请创建独立子网，随后接受甲的跨用户邀请。' }
    foreach ($tool in 'git','node') {
        # The optional verified kit takes precedence over an outdated system Node, only in this launcher.
        $bin = if ($tool -eq 'git') { 'Tools\git\cmd' } else { 'Tools\node' }
        $path = Join-Path $PSScriptRoot $bin
        if (Test-Path -LiteralPath (Join-Path $path "$tool.exe") -PathType Leaf) { $env:PATH = "$path;$env:PATH" }
        if (!(Get-Command "$tool.exe" -ErrorAction SilentlyContinue)) {
            if ($tool -eq 'git') { throw '缺少 Git，上下文仓库不能启动。请解压便携工具包后重开。' }
            Write-Warning '未找到 Node.js。工程开发环节前请补齐便携工具包。'
        }
    }
}
$binDir = Join-Path $homeDir 'Bin'
if ($Scene -and $role -eq 'B' -and (Test-Path -LiteralPath (Join-Path $homeDir 'Team-B\state.json.network\identity.json'))) {
    $homeDir = Join-Path $homeDir 'Team-B'
}
$space = Join-Path $homeDir 'Workspace'
$exe = Join-Path $binDir 'rhyaxon.exe'
$state = Join-Path $homeDir 'state.json'
[void][IO.Directory]::CreateDirectory($binDir)
[void][IO.Directory]::CreateDirectory($space)
if (Get-Process -Name 'rhyaxon' -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe }) {
    throw '联调客户端已在运行。请先回到原窗口，切换模式或升级前请按 Ctrl+C 退出。'
}
if (!(Test-Path -LiteralPath $exe -PathType Leaf) -or (Get-FileHash -LiteralPath $source).Hash -ne (Get-FileHash -LiteralPath $exe).Hash) {
    Copy-Item -LiteralPath $source -Destination $exe -Force
}

Write-Host '潮生 · 内部联调包，内含灯塔接入凭据，请勿公开或转发给非参与者。'
if ($Mode -eq 'Ask') {
    Write-Host '1  打开工作台，可在本机设置中配置模型或沿用加密配置'
    Write-Host '2  DeepSeek'
    Write-Host '3  OpenAI'
    Write-Host '4  使用已配置的 RHYAX_BASE_URL、RHYAX_MODEL 和可选 RHYAX_API_KEY'
    $Mode = switch (Read-Host '选择启动方式，回车默认 1') {
        ''  { 'Network' }
        '1' { 'Network' }
        '2' { 'DeepSeek' }
        '3' { 'OpenAI' }
        '4' { 'Environment' }
        default { throw '请选择 1 到 4。' }
    }
}

$launch = @('-node','auto','-port',"$Port",'-state',$state,'-workspace',$space,
            '-mesh-udp','0.0.0.0:0','-mesh-udp6','[::]:0','-mesh-lighthouse',$light)
if ($Scene) { $launch += @('-guides', $guide) }
$prior = @{}
foreach ($k in 'OPENAI_API_KEY','DEEPSEEK_API_KEY','RHYAX_API_KEY','RHYAX_BASE_URL','RHYAX_MODEL','RHYAX_API','RHYAX_WORKER_MODEL','RHYAX_EFFORT') {
    $prior[$k] = [Environment]::GetEnvironmentVariable($k)
}
try {
    # An inherited key must never be silently forwarded to a different provider.
    foreach ($k in $prior.Keys) {
        if ($Mode -ne 'Environment' -or $k -in 'OPENAI_API_KEY','DEEPSEEK_API_KEY') {
            [Environment]::SetEnvironmentVariable($k,$null)
        }
    }
    if ($Mode -eq 'Network') {
        Write-Host '可在本机设置 → 模型与 API 中配置模型。'
    } elseif ($Mode -eq 'Environment') {
        if (!$env:RHYAX_BASE_URL -or !$env:RHYAX_MODEL) { throw '请先设置 RHYAX_BASE_URL 和 RHYAX_MODEL。' }
    } else {
        if ($Mode -eq 'DeepSeek') {
            $env:RHYAX_BASE_URL = 'https://api.deepseek.com'
            $env:RHYAX_MODEL = (Read-Host 'DeepSeek 模型名称，回车使用 deepseek-flash').Trim()
            if (!$env:RHYAX_MODEL) { $env:RHYAX_MODEL = 'deepseek-flash' }
        } else {
            $env:RHYAX_BASE_URL = 'https://api.openai.com/v1'
            $env:RHYAX_MODEL = (Read-Host '请输入已开通的 OpenAI 模型名称').Trim()
            if (!$env:RHYAX_MODEL) { throw '需要模型名称。' }
            $env:RHYAX_API = 'responses'
        }
        $inputKey = Read-Host "$Mode API Key，仅用于本次进程" -AsSecureString
        try {
            if (!$inputKey.Length) { throw '未输入密钥。' }
            $env:RHYAX_API_KEY = [Net.NetworkCredential]::new('', $inputKey).Password
        } finally { $inputKey.Dispose() }
    }
    Write-Host "待客户端启动成功后，请访问 http://127.0.0.1:$Port/"
    Write-Host '保持此窗口打开，按 Ctrl+C 退出。'
    Push-Location -LiteralPath $homeDir
    try {
        & $exe @launch
        if ($LASTEXITCODE -ne 0) { throw "启动或运行失败，退出码 $LASTEXITCODE。" }
    } finally { Pop-Location }
} finally {
    foreach ($k in $prior.Keys) { [Environment]::SetEnvironmentVariable($k,$prior[$k]) }
    $prior.Clear()
}
