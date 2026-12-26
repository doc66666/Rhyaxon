# Runs next to an unpacked role kit. Only talks to this PC's desktop API.
[CmdletBinding()]
param(
    [ValidateRange(1,65535)][int]$Port=47831,
    [ValidateSet('Ask','Check','Profile','Probe','Swarm','Plan','Project')][string]$Action='Ask',
    [string]$Recipient
)
$ErrorActionPreference='Stop'
$base="http://127.0.0.1:$Port"
function Invoke-NightStation([string]$Operation,[hashtable]$Data=@{}) {
    $Data.op=$Operation
    $wc=New-Object Net.WebClient
    try {
        $wc.Proxy=$null
        $wc.Encoding=[Text.Encoding]::UTF8
        $wc.Headers['Content-Type']='application/json'
        $json=ConvertTo-Json -InputObject $Data -Depth 12 -Compress
        $out=$wc.UploadString("$base/api/station","POST",$json)
        return ($out|ConvertFrom-Json)
    } catch {
        $response=$_.Exception.GetBaseException().Response
        if(!$response){throw '未收到本机工作台的响应，请确认客户端仍在运行。'}
        $message=''
        try {
            if([int]$response.StatusCode -eq 400 -and $response.ContentType -like 'text/plain*'){
                $reader=[IO.StreamReader]::new($response.GetResponseStream(),[Text.Encoding]::UTF8)
                try {$message=$reader.ReadLine()} finally {$reader.Dispose()}
            }
        } finally {$response.Dispose()}
        if($message -and $message.Length -le 200 -and $message -match '^(工程沙箱不可用。|工程工具未就绪。|步骤或回执已变化，|没有有效授权$|对方离线或结果未知，|请先启用设备网络$|当前端不支持此操作$)'){
            throw $message
        }
        throw '工作台未完成操作，请在「设备与共享」检查当前授权。旧版客户端请先更新。'
    } finally {$wc.Dispose()}
}
if($Action -eq 'Probe'){
    if((Invoke-NightStation 'project.check') -ne $true){throw '未能确认自检结果。'}
    Write-Host '档案含工程工具，沙箱启动成功。未授权，也未调用模型。'
    return
}
$role=(Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Lab\role.txt') -Raw).Trim()
$review=Invoke-NightStation 'profile.review'
$index=Invoke-NightStation 'desk.index'
$stage=$null
foreach($s in 'campus','peers'){
    $p=Get-Content -LiteralPath (Join-Path $PSScriptRoot "Lab\$s\profile.json") -Encoding UTF8 -Raw | ConvertFrom-Json
    if($p.material -ceq $review.resources.material) { $profile=$p; $stage=$s; break }
}
if (!$stage -or $role -cnotmatch '^[A-D]$'){throw '当前设备与此角色包不符，请用同一目录下的场景入口启动。'}
$short=$index.node.Substring($index.node.Length-8)
Write-Host "本机 $role · $stage · 设备短码 $short · 当前档案版本 $($review.draft.version)"
Write-Host "本机资料 $($profile.material) · 扫描工具 $($review.found -join ', ')"
if ($Action -eq 'Check') {return}
if ($Action -eq 'Ask'){
    Write-Host '1  确认初始档案，不额外授权'
    if ($stage -eq 'campus' -and $role -ne 'A') {
        Write-Host '2  给 A 一次蜂群授权，含本轮教学资料'
        Write-Host '3  给 A 一次计划授权，含本轮教学资料'
        Write-Host '4  给 A 一次工程授权，不含讲义'
    }
    $Action=switch(Read-Host '输入序号，回车退出'){
        '1' {'Profile'} '2' {'Swarm'} '3' {'Plan'} '4' {'Project'} default {'Check'}
    }
    if($Action -eq 'Check'){return}
}
if ($Action -eq 'Profile'){
    if ($review.draft.version -ne 0) {Write-Host '已有档案已保留。更改分工请在工作台手动编辑。';return}
    $tools=@($review.found | Where-Object { $_ -in 'git','node','python','go','java' })
    $draft=@{version=0;name=$profile.name;role=$profile.role;description=$profile.description;tags=@($profile.tags);tools=$tools}
    Write-Host "$($profile.name) · $($profile.description)"
    [void](Invoke-NightStation 'profile.save' @{payload=@{draft=$draft;scan=$review.scan}})
    Write-Host '已在本机保存联调档案，未开启代操作或自动接单。'
    return
}
if ($stage -ne 'campus' -or $role -eq 'A' -or !$review.draft.version) {throw '仅同一子网中已确认档案的 B、C、D 能给 A 授权。'}
if (!$Recipient){
    Write-Host '只给已核对的 A 授权，15 分钟内可发起一次该类协作。任务及交付会交给参与设备与模型处理，可能产生推理费用。'
    if ($Action -eq 'Project') {Write-Host '工程授权允许在沙箱中编写、执行代码和传递依赖文件。'}
    else {Write-Host '包括本机该轮合成讲义、协作设备间按需读取结果。'}
    $Recipient=Read-Host '输入 A 电脑的 8 位短码确认，留空取消'
}
if ($Recipient -notmatch '^[a-f0-9]{8}$') {throw '已取消，未更改授权。'}
$targets=@($index.peers|Where-Object { $_.node -and $_.node.EndsWith($Recipient.ToLowerInvariant()) })
if($targets.Count -ne 1) {throw '找不到唯一的自有设备。请先确认 A 的短码和配对状态。'}
$argsForGrant=@{peer=$targets[0].node;devices=@()}
if($Action -ne 'Project'){$argsForGrant.material=$profile.material}
if($Action -eq 'Plan'){$argsForGrant.peerReads=$true}
[void](Invoke-NightStation "allow$Action" $argsForGrant)
Write-Host "本机已给设备 $Recipient 一次 $Action 授权。重启或过期需重新授权。"
