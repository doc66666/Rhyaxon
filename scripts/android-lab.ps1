[CmdletBinding()]
param(
    [ValidateSet('Install','Check','Inspect','Close','Screenshot','Record')]
    [string]$Action = 'Check',
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9_-]{0,126}$')][string]$Serial,
    [ValidateRange(1,30)][int]$Minutes = 10,
    [ValidateRange(1,30)][int]$Seconds = 8,
    [ValidateRange(1,65535)][int]$Port,
    [switch]$ConfirmSafeScreen
)

$ErrorActionPreference = 'Stop'
$lab = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\.local\android-lab'))
$adb = Join-Path $lab 'platform-tools\adb.exe'

function Install-LabAndroidTools {
    # Google SDK repository2-3.xml, stable channel 0. Pinned here so updates
    # require reviewing the version and the official archive before execution.
    $name = 'platform-tools_r37.0.3-win.zip'
    $expected = '89D108360A3BF2924D3BEA837239EDACCC22FD6FF5BEFD3787C4348A9FE4F09D'
    [void][IO.Directory]::CreateDirectory($lab)
    $zip = Join-Path $lab $name
    if (!(Test-Path -LiteralPath $zip -PathType Leaf)) {
        $temp = Join-Path $lab ([IO.Path]::GetRandomFileName())
        try {
            Invoke-WebRequest -UseBasicParsing -Uri "https://dl.google.com/android/repository/$name" -OutFile $temp -TimeoutSec 120
            if ((Get-FileHash -LiteralPath $temp -Algorithm SHA256).Hash -ne $expected) { throw 'Google 平台工具下载校验失败。' }
            [IO.File]::Move($temp,$zip)
        } finally { if ([IO.File]::Exists($temp)) { [IO.File]::Delete($temp) } }
    }
    if ((Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash -ne $expected) { throw '现有平台工具压缩包校验失败。' }
    if (!(Test-Path -LiteralPath $adb -PathType Leaf)) {
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        [IO.Compression.ZipFile]::ExtractToDirectory($zip,$lab)
    }
}

function Invoke-LabAndroidBridge([string[]]$Command) {
    $result = & $adb @Command
    if ($LASTEXITCODE -ne 0) { throw "ADB 操作未完成，退出码 $LASTEXITCODE。请检查 USB 连接与授权。" }
    return $result
}

function Get-LabAndroidDevice {
    foreach ($line in (Invoke-LabAndroidBridge @('devices','-l'))) {
        if ($line -notmatch '^(?<id>[a-z0-9][a-z0-9_-]*)\s+(?<state>device|offline|unauthorized|recovery|bootloader)\b') { continue }
        $id = $Matches.id
        $state = $Matches.state
        # Exclude emulators, TCP addresses and mDNS wireless-device aliases.
        if ($id -like 'emulator-*') { continue }
        $model = if ($line -match '\bmodel:([^ ]+)') { $Matches[1] } else { '-' }
        $note = switch ($state) {
            device { 'USB 调试已授权' }
            offline { '暂离，请重新连接数据线' }
            unauthorized { '请解锁手机，核对后允许本机调试' }
            default { '请先正常启动系统' }
        }
        [pscustomobject]@{Serial=$id; Model=$model; State=$state; Note=$note}
    }
}

function Close-LabAndroidInspector([string]$DeviceId,[int]$LocalPort) {
    # Never clear foreign forwards or restart the user's ADB server.
    $entries = @(Invoke-LabAndroidBridge @('forward','--list'))
    if ($entries -ccontains "$DeviceId tcp:$LocalPort localabstract:chrome_devtools_remote") {
        [void](Invoke-LabAndroidBridge @('-s',$DeviceId,'forward','--remove',"tcp:$LocalPort"))
        Write-Host "本次调试已关闭，端口 $LocalPort。"
    } else { Write-Host '所选设备没有匹配的 Chrome 调试转发。' }
}

function Start-LabAndroidInspector([string]$DeviceId, [int]$Lifetime) {
    $number = (Invoke-LabAndroidBridge @('-s',$DeviceId,'forward','--no-rebind','tcp:0','localabstract:chrome_devtools_remote'))
    if ("$number" -notmatch '^\d+$' -or [int]$number -lt 1 -or [int]$number -gt 65535) { throw '未能分配本机调试端口。' }
    try {
        $listeners = @([Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() | Where-Object { $_.Port -eq $number })
        if (!$listeners.Count -or @($listeners | Where-Object { ![Net.IPAddress]::IsLoopback($_.Address) }).Count) {
            throw '调试端口未限制在回环地址，现已停止。'
        }
        # Do not enumerate page URLs, open a tab or print CDP WebSocket URLs.
        $http = [Net.HttpWebRequest]::Create("http://127.0.0.1:$number/json/version")
        $http.Proxy = $null
        $http.AllowAutoRedirect = $false
        $http.Timeout = 5000
        $http.ReadWriteTimeout = 5000
        try {
            $reply = $http.GetResponse()
            try {
                $reader = [IO.StreamReader]::new($reply.GetResponseStream())
                try { $info = $reader.ReadToEnd() | ConvertFrom-Json } finally { $reader.Dispose() }
            } finally { $reply.Dispose() }
            if ($info.Browser -notmatch '^Chrome/[0-9.]+$') { throw 'invalid browser' }
        } catch { throw '无法连接所选手机上的 Chrome，请在手机上打开 Chrome 后再试。' }
        Write-Host "已连接 $($info.Browser)。电脑 Chrome 打开 chrome://inspect/#devices ，在 Configure 中添加 127.0.0.1:$number。"
        Write-Host "调试端口可访问该浏览器的页面，请勿分享。按 Ctrl+C 提前结束，最长 $Lifetime 分钟。"
        $end = [DateTime]::UtcNow.AddMinutes($Lifetime)
        while ([DateTime]::UtcNow -lt $end) {
            Start-Sleep -Seconds 2
            if (!([Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners().Port -contains [int]$number)) { break }
        }
    } finally { Close-LabAndroidInspector $DeviceId $number }
}

function Save-LabAndroidEvidence([string]$DeviceId, [string]$Kind, [int]$Duration) {
    if (!$ConfirmSafeScreen) { throw '采集前请确认画面不含配对码、密钥、私人对话或通知，再加 -ConfirmSafeScreen。' }
    $folder = Join-Path $lab 'evidence'
    [void][IO.Directory]::CreateDirectory($folder)
    $suffix = if ($Kind -eq 'Screenshot') { 'png' } else { 'mp4' }
    $stem = 'rhyaxon-' + [DateTime]::UtcNow.ToString('yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N')
    $name = "$stem.$suffix"
    $remote = "/data/local/tmp/$name"
    $local = Join-Path $folder $name
    $partial = Join-Path $folder "$name.part"
    $capture = if ($Kind -eq 'Screenshot') {
        @('screencap','-p',$remote)
    } else {
        @('screenrecord','--time-limit',"$Duration",'--bit-rate','4000000',$remote)
    }
    Push-Location -LiteralPath $folder
    try {
        # ADB pull avoids PowerShell 5.1 converting native binary output to text.
        [void](Invoke-LabAndroidBridge (@('-s',$DeviceId,'shell') + $capture))
        [void](Invoke-LabAndroidBridge @('-s',$DeviceId,'pull',$remote,"$name.part"))
        $stream = [IO.File]::OpenRead($partial)
        try {
            $header = New-Object byte[] 8
            $n = $stream.Read($header,0,8)
            $valid = if ($suffix -eq 'png') { [BitConverter]::ToString($header) -eq '89-50-4E-47-0D-0A-1A-0A' }
                     else { [Text.Encoding]::ASCII.GetString($header,4,4) -eq 'ftyp' }
            if ($n -ne 8 -or !$valid) { throw '文件头检查失败，未保存本次采集。' }
        } finally { $stream.Dispose() }
        [IO.File]::Move($partial,$local)
        Get-FileHash -LiteralPath $local -Algorithm SHA256
    } finally {
        Pop-Location
        if ([IO.File]::Exists($partial)) { [IO.File]::Delete($partial) }
        try { [void](Invoke-LabAndroidBridge @('-s',$DeviceId,'shell','rm','-f',$remote)) }
        catch { Write-Warning "手机临时文件未确认清除，重新连接后请检查 $remote" }
    }
}

if ($Action -eq 'Install') { Install-LabAndroidTools }
if (!(Test-Path -LiteralPath $adb -PathType Leaf)) { throw '请先运行 .\scripts\android-lab.ps1 -Action Install。' }
$knownFiles = @{
    'adb.exe'          = 'BAE5CE98846B19CAA74A34900850CAA8B21D01976932B2AD83BAEB5DE5651AEE'
    'AdbWinApi.dll'    = 'ED20ABFB8B423029A2278D3947C1A1235774AFD1B0E0E08405591E6F1D237A49'
    'AdbWinUsbApi.dll' = 'AC658211AC7991CE581F4F2EFFF86358ABDCA8EB1BC0F38D7686CBF4215F7C1F'
}
foreach ($file in $knownFiles.Keys) {
    $path = Join-Path $lab "platform-tools\$file"
    if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ne $knownFiles[$file]) {
        throw 'ADB 文件校验失败，拒绝执行。请检查本地平台工具。'
    }
}
if ($Action -ne 'Install') {
    $listeners = [Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners()
    if (@($listeners | Where-Object { $_.Port -eq 5037 -and ![Net.IPAddress]::IsLoopback($_.Address) }).Count) {
        throw '现有 ADB 服务允许外部访问。请先确认本机调试环境。'
    }
}
$prior = @{}
# Current PowerShell can bind $null as an empty string. ADB treats an empty
# ADB_SERVER_SOCKET as an explicit (invalid) server address.
function Set-LabProcessSetting([string]$Name, $Value) {
    if ($null -eq $Value) {
        [Environment]::SetEnvironmentVariable($Name,[NullString]::Value)
    } else {
        [Environment]::SetEnvironmentVariable($Name,$Value)
    }
}
# Restrict defaults to this process. Never request a wireless debugging
# session, redirect a phone network port or alter the machine's PATH.
$settings = @{
    ADB_SERVER_SOCKET=$null; ANDROID_ADB_SERVER_ADDRESS=$null; ANDROID_ADB_SERVER_PORT=$null; ADB_VENDOR_KEYS=$null
    ANDROID_SERIAL=$null; ADB_TRACE=$null; ADB_MDNS='0'; ADB_MDNS_AUTO_CONNECT='0'
    TEMP=$lab; TMP=$lab
}
try {
    foreach ($k in $settings.Keys) {
        $prior[$k] = [Environment]::GetEnvironmentVariable($k)
        Set-LabProcessSetting $k $settings[$k]
    }
    if ($Action -eq 'Install') {
        Invoke-LabAndroidBridge @('version') | Select-Object -First 2
        return
    }
    if ($Action -eq 'Close') {
        if (!$Port -or !$Serial) { throw '需要原设备的 -Serial 和 -Port。' }
        Close-LabAndroidInspector $Serial $Port
        return
    }
    if ($Action -ne 'Check' -and !$Serial) { throw '必须使用 -Serial 明确指定 USB 设备。' }
    if ($Action -in 'Record','Screenshot' -and !$ConfirmSafeScreen) { throw '需先核对屏幕内容并显式指定 -ConfirmSafeScreen。' }
    $devices = @(Get-LabAndroidDevice)
    if ($Action -eq 'Check') {
        if ($devices.Count) { $devices }
        else { Write-Host '未找到 USB 调试设备。请使用数据线直连，解锁手机并检查 USB 调试。' }
        return
    }
    $target = @($devices | Where-Object { $_.Serial -ceq $Serial })
    if ($target.Count -ne 1 -or $target[0].State -ne 'device') { throw '所选手机未连接或未授权，请先运行 Check。' }
    if ($Action -eq 'Inspect') { Start-LabAndroidInspector $Serial $Minutes }
    else { Save-LabAndroidEvidence $Serial $Action $Seconds }
} finally {
    foreach ($k in $prior.Keys) { Set-LabProcessSetting $k $prior[$k] }
}
