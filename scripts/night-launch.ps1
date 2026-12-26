# Single operator entry point. Runs on the participant's PC only.
[CmdletBinding()]
param([ValidateRange(1,65535)][int]$Port=47831,[switch]$Check,[switch]$NoBrowser,[switch]$OpenDesk)
$ErrorActionPreference='Stop'
$base="http://127.0.0.1:$Port"
trap {
    if($_.Exception -is [Management.Automation.RuntimeException]){Write-Host $_.Exception.Message}
    else{Write-Host '无法完成操作。请检查联测包是否完整，或返回原工作台查看状态。'}
    exit 1
}
$restartDenied='无法重启原客户端。请用原来启动它的账户在空闲时退出，再从本人桌面打开。仅配置模型时可直接在原工作台「本机设置 → 模型与 API」操作（新版）。无需删除配对。'
function Get-RestartTarget {
    if(!$book -and $action -ne 'Exit'){throw '请先完成入网。'}
    if($book){
        $state=Read-LocalPage '/api/state' | ConvertFrom-Json
        $flow=Read-LocalPage '/api/flows' | ConvertFrom-Json
        $ended='completed','cancelled','done','failed','stopped','expired','rejected','declined'
        $busy=@(@($flow.flows)+@($flow.plans) | Where-Object {$_ -and $_.phase -notin $ended})
        $tasks=@($state.tasks | Where-Object {$_ -and $_.status -notin $ended})
        if(!$flow -or !$state -or $flow.node -cne $book.node -or $busy.Count -or $tasks.Count -or ($state.model -and $state.model -notmatch '本机无模型' -and $flow.resources.slots -lt 2)){throw '当前有任务或暂时无法核对空闲状态，保留原客户端。'}
    }
    try {
        $listener=@(Get-NetTCPConnection -State Listen -LocalAddress '127.0.0.1' -LocalPort $Port)
        if($listener.Count -ne 1){throw $restartDenied}
        $old=Get-Process -Id $listener[0].OwningProcess
        if(!$old.Path){throw $restartDenied}
        $alternate=(!$book -and $action -eq 'Exit' -and $role -in 'C','D' -and $old.Path -eq (Join-Path $env:LOCALAPPDATA "Rhyaxon\Tonight\Lab\$role\classmate\Bin\rhyaxon.exe"))
        if($old.Path -ne $exe -and !$alternate){throw $restartDenied}
        $process=Get-CimInstance Win32_Process -Filter "ProcessId=$($old.Id)"
        $owner=Invoke-CimMethod -InputObject $process -MethodName GetOwnerSid
        if($owner.ReturnValue -ne 0 -or $owner.Sid -ne [Security.Principal.WindowsIdentity]::GetCurrent().User.Value){throw $restartDenied}
        # Open the verified Process handle before reading any provider credentials.
        if(!$old.Handle -or $old.HasExited){throw $restartDenied}
        return $old
    } catch {throw $restartDenied}
}
function Read-Desk([string]$Op) {
    $w=New-Object Net.WebClient
    try {
        $w.Proxy=$null
        $w.Encoding=[Text.Encoding]::UTF8
        $w.Headers['Content-Type']='application/json'
        return ($w.UploadString("$base/api/station",'POST',(@{op=$Op}|ConvertTo-Json -Compress))|ConvertFrom-Json)
    } finally {$w.Dispose()}
}
function Read-LocalPage([string]$Path) {
    $w=New-Object Net.WebClient
    try {$w.Proxy=$null; $w.Encoding=[Text.Encoding]::UTF8; return $w.DownloadString($base+$Path)}
    catch {return ''}
    finally {$w.Dispose()}
}
function Open-Workbench {
    Write-Host "工作台已启动  $base/"
    if($NoBrowser){return}
    try {
        $info=[Diagnostics.ProcessStartInfo]::new()
        $info.FileName="$base/"
        $info.UseShellExecute=$true
        [void][Diagnostics.Process]::Start($info)
    } catch {throw "请在本机浏览器打开 $base/"}
}
function Get-Partners([string]$Folder) {
    $f=Join-Path $Folder 'state.json.network\peers.json'
    if(Test-Path -LiteralPath $f){
        $p=Get-Content -LiteralPath $f -Raw -Encoding UTF8|ConvertFrom-Json
        $p.peers | Where-Object {$_.audience -eq 'own-device'} | ForEach-Object {$_.node}
    }
}
function Select-Recipient($Book,[string[]]$Saved) {
    $trusted=@($Book.peers|Where-Object { $Saved -ccontains $_.node })
    if($trusted.Count -eq 1){return $trusted[0].node}
    $leader=@($trusted|Where-Object {$_.node -ceq $Book.choice.node})
    if($leader.Count -eq 1){return $leader[0].node}
    return ''
}
function Set-ModelRoute([uri]$Endpoint) {
    # Windows PowerShell uses WinINET. Go's default HTTP transport reads
    # HTTPS_PROXY instead. Bridge only this launcher's child environment.
    $route=$null
    if($env:HTTPS_PROXY) {
        $route=$env:HTTPS_PROXY
        if($route -notmatch '^[a-z0-9+.-]+://'){$route='http://'+$route}
    } else {
        $system=[Net.WebRequest]::GetSystemWebProxy()
        if($system -and !$system.IsBypassed($Endpoint)){
            $picked=$system.GetProxy($Endpoint)
            if($picked -and $picked -ne $Endpoint){$route=$picked.AbsoluteUri}
        }
    }
    if(!$route){Write-Host '模型连接 · 直连';return}
    $u=$null
    if(![Uri]::TryCreate($route,[UriKind]::Absolute,[ref]$u) -or $u.Scheme -ne 'http' -or $u.UserInfo -or $u.Query -or $u.Fragment -or $u.AbsolutePath -ne '/'){
        throw '当前代理无法由 Windows 启动器核验。请在本机配置常规 HTTP 系统代理。'
    }
    $env:HTTPS_PROXY=$u.GetLeftPart([UriPartial]::Authority)
    Write-Host '模型连接 · 已采用本机代理设置，不更改系统设置。'
}
function Test-ProviderAccess {
    # Only the two built-in providers. Never send a key to an inferred URL.
    if($env:RHYAX_BASE_URL -ceq 'https://api.deepseek.com'){$uri='https://api.deepseek.com/models'}
    elseif($env:RHYAX_BASE_URL -ceq 'https://api.openai.com/v1'){$uri='https://api.openai.com/v1/models/gpt-6.2-sol'}
    else{return}
    Set-ModelRoute ([uri]$uri)
    $request=[Net.HttpWebRequest]::CreateHttp($uri)
    $request.Timeout=8500
    $request.ReadWriteTimeout=8500
    $request.AllowAutoRedirect=$false
    $request.Proxy=$null
    if($env:HTTPS_PROXY){
        $request.Proxy=[Net.WebProxy]::new($env:HTTPS_PROXY)
    }
    $request.Headers['Authorization']="Bearer $env:RHYAX_API_KEY"
    try {
        $result=$request.GetResponse()
        try {
            if([int]$result.StatusCode -ne 200){throw '无法连接模型目录'}
            $reader=[IO.StreamReader]::new($result.GetResponseStream())
            try {$info=$reader.ReadToEnd()|ConvertFrom-Json} finally {$reader.Dispose()}
            if($env:RHYAX_API -eq 'responses' -and $info.id -cne $env:RHYAX_MODEL){throw '模型不匹配'}
            if($env:RHYAX_API -ne 'responses' -and !$info.data){throw '模型目录异常'}
            Write-Host "$env:RHYAX_MODEL · 模型接口可达，已验证密钥，未调用推理。"
        } finally {$result.Dispose()}
    } catch {
        $err=$_.Exception
        while($err.InnerException -and !($err -is [Net.WebException])){$err=$err.InnerException}
        $code=[int]$err.Response.StatusCode
        if($err.Response){$err.Response.Dispose()}
        if($code -eq 401){throw '模型密钥未通过验证（401）。请核对密钥。原客户端仍保留。'}
        if($code -in 403,404){throw "模型或接口没有访问权限（$code）。请检查项目授权和模型名称。原客户端仍保留。"}
        if($code){throw "模型接口返回 HTTP $code。原客户端仍保留。"}
        $why=if($err -is [Net.WebException]){$err.Status}else{'InvalidResponse'}
        throw "无法核实 $($request.Address.Host)（$why）。检查本机网络或 Windows 代理设置后重试。原客户端仍保留。"
    }
}
function Get-Provider([string]$Choice) {
    if(!$Choice -and $env:RHYAX_BASE_URL -and $env:RHYAX_MODEL){return 'Environment'}
    $ds=Join-Path $env:LOCALAPPDATA 'Rhyaxon\deepseek.dpapi'
    $oa=Join-Path $env:LOCALAPPDATA 'Rhyaxon\openai.dpapi'
    $hasDS=$env:DEEPSEEK_API_KEY -or (Test-Path -LiteralPath $ds)
    $hasOA=$env:OPENAI_API_KEY -or (Test-Path -LiteralPath $oa)
    if($Choice){$pick=$Choice}
    elseif($hasDS -and !$hasOA){$pick='D'}
    elseif($hasOA -and !$hasDS){$pick='G'}
    else{$pick=(Read-Host '本机模型 D DeepSeek Flash / G GPT-6.2 Sol，回车取消').Trim()}
    if($pick -eq 'D'){
        $env:RHYAX_BASE_URL='https://api.deepseek.com'
        $env:RHYAX_MODEL='deepseek-flash'
        $env:RHYAX_API=$null
        $env:RHYAX_API_KEY=$env:DEEPSEEK_API_KEY
        $file=$ds
    } elseif($pick -eq 'G'){
        $env:RHYAX_BASE_URL='https://api.openai.com/v1'
        $env:RHYAX_MODEL='gpt-6.2-sol'
        $env:RHYAX_API='responses'
        $env:RHYAX_EFFORT='high'
        $env:RHYAX_API_KEY=$env:OPENAI_API_KEY
        $file=$oa
    } else {throw '已取消，原客户端保持不变。'}
    $env:RHYAX_WORKER_MODEL=$env:RHYAX_MODEL
    if(!$env:RHYAX_API_KEY){
        $secret=$null
        try {
            if(Test-Path -LiteralPath $file){$secret=Get-Content -LiteralPath $file -Encoding Ascii | ConvertTo-SecureString}
            else {$secret=Read-Host "$env:RHYAX_MODEL 本机 API Key（仅本次进程，不写入磁盘）" -AsSecureString}
            if(!$secret -or !$secret.Length){throw '未配置模型，已取消。'}
            $env:RHYAX_API_KEY=[Net.NetworkCredential]::new('', $secret).Password.Trim()
        } finally {if($secret){$secret.Dispose()}}
    }
    if(!$env:RHYAX_API_KEY){throw '未配置密钥，已取消。'}
    Test-ProviderAccess
    return 'Environment'
}
$page=Read-LocalPage '/'
# Opening a running workbench never upgrades it or asks to manage its process.
if($OpenDesk -and !$Check -and $page -and ($page.Contains('<title>Rhyaxon · 潮生</title>') -or $page.Contains('<title>连接我的设备 · 潮生</title>'))){
    Open-Workbench
    return
}
if(!(Test-Path -LiteralPath (Join-Path $PSScriptRoot 'Lab\role.txt') -PathType Leaf)){
    throw '找不到入网包。请将更新包解压到原来的客户端目录，让 Lab 文件夹和启动入口在同一层。'
}
$role=(Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Lab\role.txt') -Raw -Encoding UTF8).Trim()
if($role -cnotmatch '^[ABCD]$'){throw '请将启动器解压到本机联测包内，与 Lab 同一层。'}
$slot=Join-Path $env:LOCALAPPDATA "Rhyaxon\Tonight\Lab\$role\campus"
$folder=$slot
$scene='campus'
$core='Start.ps1'
if($role -eq 'B' -and (Test-Path -LiteralPath (Join-Path $slot 'Team-B\state.json.network\identity.json'))){
    $folder=Join-Path $slot 'Team-B'
    if(!(Select-String -LiteralPath (Join-Path $PSScriptRoot $core) -SimpleMatch 'Team-B' -Quiet)){
        if(!(Test-Path -LiteralPath (Join-Path $PSScriptRoot 'Team.ps1'))){throw '检测到 B 的独立档案，请保留 Team.ps1。没有切换旧档案。'}
        $core='Team.ps1'
    }
}
$exe=Join-Path $slot 'Bin\rhyaxon.exe'
$incoming=Join-Path $PSScriptRoot 'rhyaxon.exe'
if(!(Test-Path -LiteralPath $incoming)){throw '请完整解压到现有客户端目录。'}
$saved=@(Get-Partners $folder)
$book=$null
$review=$null
$target=''
if ($page -and !$page.Contains('id="join"')){
    $book=Read-Desk 'desk.index'
    $review=Read-Desk 'profile.review'
    if($review.resources.material -ceq "night-peers-$($role.ToLowerInvariant()).r1"){
        $scene='peers'
        if($role -in 'C','D'){
            $slot=Join-Path $env:LOCALAPPDATA "Rhyaxon\Tonight\Lab\$role\classmate"
            $folder=$slot
            $exe=Join-Path $slot 'Bin\rhyaxon.exe'
        }
    } elseif($review.resources.material -ceq "night-campus-$($role.ToLowerInvariant()).r1"){
        $target=Select-Recipient $book $saved
    } else {throw '当前端口运行着其他设备的客户端，请先结束原场次。'}
} elseif($saved.Count -eq 1){$target=$saved[0]}
$short=if($target){$target.Substring($target.Length-8)}else{''}
$upgrade=(Test-Path -LiteralPath $exe) -and ((Get-FileHash -LiteralPath $exe).Hash -ne (Get-FileHash -LiteralPath $incoming).Hash)
Write-Host "潮生 · $role    $(if($folder -ne $slot){'独立联测档案'}else{'联测档案'})"
if($book){Write-Host "当前设备 $($book.node.Substring([Math]::Max(0,$book.node.Length-8))) · $scene · 工作台已配对 $(@($book.peers | Where-Object {$_.node}).Count) 台"}
if($Check){Write-Host "已配对 $($saved.Count) 台，协作目标 $short，需更新 $upgrade";return}
if($upgrade){Write-Host '发现新版本，回车更新空闲客户端。授权使用当前工作台，不会触发升级。'}
$actions=@{'1'='Swarm';'2'='Plan';'3'='Project';'S'='Probe';'M'='Model';'P'='Peers';'X'='Exit';'G'='OpenAI'}
if(!$OpenDesk){
Write-Host '回车 打开工作台    M 启用模型    P 同学答疑场次    X 停止空闲客户端'
if($book -and $page.Contains('id="checkProject"')){Write-Host 'S 工程自检（不授权、不调用模型、不重启）'}
Write-Host 'G 检查并重连 OpenAI（仅重启空闲客户端，保留配对，不授权任务）'
if($role -ne 'A' -and $scene -eq 'campus' -and ($target -or $book)){
    if($target){Write-Host "已匹配协作目标 $short，请核对是否为 A。"}
    else{Write-Host '无法自动确定主机。选中协作方式后，请输入 A 的短码。'}
    Write-Host '只给已配对设备一次授权，15 分钟内接单。使用本机模型可能产生费用。'
    Write-Host '1 蜂群查资料    2 计划协作（含本轮讲义与协作读取）    3 工程协作（允许沙箱执行和文件传输）'
}
$pick=(Read-Host '请选择').Trim()
}else{$pick=''}
if($pick -and !$actions.ContainsKey($pick)){throw '未识别的选项。'}
$action=if($pick){$actions[$pick]}else{'Open'}
if($action -eq 'Probe'){
    if(!$book -or !$page.Contains('id="checkProject"')){throw '请先打开新版工作台并完成入网，再做工程自检。'}
    & (Join-Path $PSScriptRoot 'Local.ps1') -Port $Port -Action Probe
    if(!$NoBrowser){[void](Read-Host '回车关闭')}
    return
}
$grant=$action -in 'Plan','Project','Swarm'
if($grant){
    if($role -eq 'A'){throw '本机是组织者 A，接单授权请在 B、C、D 的联测包中操作。'}
    if($scene -ne 'campus'){throw '当前为同学答疑场次。先用 X 退出空闲客户端，按回车返回第一场。'}
    if(!$target){
        if(!$book){throw '请先打开工作台，检查本机档案和已有设备。'}
        $candidates=@($book.peers | Where-Object {$_.node})
        if(!$candidates.Count){throw '当前工作台没有已配对的自有设备。先核对设备短码和本机档案，不要删除旧配对。'}
        $short=(Read-Host '输入已核对的 A 的 8 位短码，留空取消').Trim().ToLowerInvariant()
        if($short -cnotmatch '^[a-f0-9]{8}$'){throw '已取消，未授权。'}
        $selected=@($candidates | Where-Object {$_.node.EndsWith($short)})
        if($selected.Count -ne 1){throw '当前工作台找不到唯一匹配此短码的自有设备，未授权。请核对当前设备身份。'}
        $target=$selected[0].node
    }
}
if($action -eq 'Peers'){
    if($page -and $scene -ne 'peers'){throw '请先用 X 停止原场次，再选 P。'}
    $scene='peers'
}
$activeModel=$false
if($book){
    $state=Read-LocalPage '/api/state' | ConvertFrom-Json
    $activeModel=!!$state.model -and $state.model -notmatch '本机无模型'
}
$needModel=$action -in 'Model','OpenAI'
$restart=$page -and (($upgrade -and !$grant) -or ($needModel -and !$activeModel) -or $action -in 'Exit','OpenAI')
if($action -eq 'Exit' -and !$page){return}
if(!$page -or $restart){
    if($action -ne 'Exit' -and !(Test-Path -LiteralPath (Join-Path $PSScriptRoot 'lighthouse.json') -PathType Leaf)){throw '缺少 lighthouse.json，请把本机的入网包解压到启动入口这一层。'}
    if($restart){$old=Get-RestartTarget}
    $mode=if($action -eq 'OpenAI'){Get-Provider 'G'}elseif($needModel -and $action -ne 'Exit'){Get-Provider}else{'Network'}
    [void][IO.Directory]::CreateDirectory($slot)
    try {
        if($restart){
            # Model selection can take minutes. Do not interrupt a task or a new listener.
            if($needModel){
                $current=Get-RestartTarget
                if($old.HasExited -or $old.Id -ne $current.Id -or $old.StartTime -ne $current.StartTime){throw '运行中的客户端已变化，请重新打开工作台。'}
            }
            try {Stop-Process -InputObject $old -ErrorAction Stop}
            catch {throw $restartDenied}
            if(!$old.WaitForExit(5000)){throw '客户端尚未退出。'}
            if($action -eq 'Exit'){return}
        }
        $env:OPENAI_API_KEY=$null
        $env:DEEPSEEK_API_KEY=$null
        $server=Start-Process -WindowStyle Hidden -FilePath (Join-Path $PSHOME 'powershell.exe') -WorkingDirectory $PSScriptRoot -ArgumentList @('-NoLogo','-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',".\$core",'-Scene',$scene,'-Mode',$mode,'-Port',"$Port") -PassThru -RedirectStandardOutput (Join-Path $slot 'Launch.log') -RedirectStandardError (Join-Path $slot 'Launch-error.log')
        $page=''
        for($i=0;$i -lt 70;$i++){
            Start-Sleep -Milliseconds 300
            if($server.HasExited){throw "启动失败，详情见 $slot\Launch-error.log"}
            $page=Read-LocalPage '/'
            if($page){break}
        }
        if(!$page){throw '启动超时，未自动重试。'}
    } finally {$env:RHYAX_API_KEY=$null}
}
if(!$page.Contains('id="join"')){
    $after=Read-Desk 'desk.index'
    if($book -and $book.node -cne $after.node){throw '身份变化，未授权。'}
    & (Join-Path $PSScriptRoot 'Local.ps1') -Port $Port -Action Profile
    if($grant){
        $confirmed=@($after.peers | Where-Object {$_.node -and $_.node.EndsWith($short)})
        if($confirmed.Count -ne 1 -or $confirmed[0].node -cne $target){throw '接收者已变化，未授权。'}
        $checkModel=Read-Desk 'profile.review'
        if(!$checkModel.resources.slots){throw '请先在本机设置 → 模型与 API 中应用配置，并确认本机空闲。未授权。'}
        & (Join-Path $PSScriptRoot 'Local.ps1') -Port $Port -Action $action -Recipient $short
    }
}
Open-Workbench
