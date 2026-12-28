# Only this helper may elevate. Never run the build, the client or tests as admin.
[CmdletBinding()]
param(
    [ValidateSet('Check','Install','Remove')][string]$Action = 'Check',
    [ValidateSet('Client','Tests','All')][string]$Target = 'Client',
    [ValidateRange(1,65535)][int]$MeshPort = 47832,
    [string]$Listen = '',
    [string]$Discovery = ''
)
$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Windows Defender Firewall is required.' }
if ($Listen -and $Listen -notmatch '^(127\.0\.0\.1|localhost|\[::1\]):\d+$') {
    if ($Listen -notmatch ':(\d{1,5})$' -or [int]$Matches[1] -lt 1 -or [int]$Matches[1] -gt 65535) {
        throw 'A network listener requires a fixed TCP port. Example: -MeshListen 192.168.1.20:47832'
    }
    $MeshPort = [int]$Matches[1]
}
if ($Discovery -and $Discovery -notmatch ':47899$') {
    throw 'Use the installed discovery port, e.g. -mesh-discovery 239.255.42.99:47899.'
}
$bin = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\.local'))
function New-RhyaxRuleSpec($id, $exe, $protocol, $port, $source) {
    @{
        Name = "Rhyaxon.P2P.v1.$id"
        DisplayName = "Rhyaxon - $id"
        Program = Join-Path $bin $exe
        Profile = @('Private','Public')
        Direction = 'Inbound'
        Action = 'Allow'
        Enabled = 'True'
        EdgeTraversalPolicy = 'Block'
        Protocol = $protocol
        LocalPort = $port
        RemoteAddress = $source
    }
}
$specs = @(
    if ($Target -ne 'Tests') {
        New-RhyaxRuleSpec 'Peer' 'rhyax-mesh.exe' 'TCP' $MeshPort 'LocalSubnet'
        New-RhyaxRuleSpec 'Discovery' 'rhyax-mesh.exe' 'UDP' 47899 'LocalSubnet'
    }
    if ($Target -ne 'Client') {
        New-RhyaxRuleSpec 'MeshTest' 'mesh-multicast.test.exe' 'UDP' 47900 '127.0.0.1'
        New-RhyaxRuleSpec 'StationTest' 'rhyax-multicast.test.exe' 'UDP' 47901 '127.0.0.1'
    }
)

function Get-RhyaxMissingRules {
    $rules = @(Get-NetFirewallRule -PolicyStore ActiveStore -Name 'Rhyaxon.P2P.v1.*' -ErrorAction Stop)
    foreach ($spec in $specs) {
        $matchesByName = @($rules | Where-Object { $_.Name -eq $spec.Name })
        if (!$matchesByName.Count) { $spec; continue }
        if ($matchesByName.Count -ne 1) { throw "Ambiguous firewall rule: $($spec.Name)" }
        $rule = $matchesByName[0]
        $app = Get-NetFirewallApplicationFilter -AssociatedNetFirewallRule $rule
        if ($app.Program -ne $spec.Program) { throw "Rule belongs to another installation: $($spec.Name)" }
        if ($Action -eq 'Remove') { continue }
        $ports = Get-NetFirewallPortFilter -AssociatedNetFirewallRule $rule
        $addresses = Get-NetFirewallAddressFilter -AssociatedNetFirewallRule $rule
        if ($rule.Enabled -ne 'True' -or $rule.Action -ne 'Allow' -or $rule.Direction -ne 'Inbound' -or
            $rule.EdgeTraversalPolicy -ne 'Block' -or [string]$rule.Profile -ne 'Private, Public' -or
            $ports.Protocol -ne $spec.Protocol -or ($ports.LocalPort -join ',') -ne [string]$spec.LocalPort -or
            ($addresses.RemoteAddress -join ',') -ne $spec.RemoteAddress -or
            ($addresses.LocalAddress -join ',') -ne 'Any' -or ($ports.RemotePort -join ',') -ne 'Any' -or
            ($rule.EnforcementStatus -join ',') -match 'LocalFirewallRulesDisallowed|DisabledObject|ApplicationResolutionEmpty') {
            throw "Firewall rule mismatch: $($spec.Name). Remove the old Rhyaxon rules and run setup again."
        }
    }
}

$missing = @(Get-RhyaxMissingRules)
if ($Action -eq 'Check') {
    if ($missing.Count) { throw "Missing Rhyaxon network permission ($Target). Run setup before starting." }
    return
}
if ($Action -eq 'Remove') {
    $missingNames = @($missing | ForEach-Object { $_.Name })
    $changes = @($specs | Where-Object { $_.Name -notin $missingNames })
} else {
    $changes = $missing
}
if (!$changes.Count) { return }

$principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Host "Windows approval required to $Action Rhyaxon network rules ($Target)."
    foreach ($spec in $changes) { Write-Host "$($spec.Program) $($spec.Protocol)/$($spec.LocalPort) from $($spec.RemoteAddress)" }
    $shell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
    $arguments = "-NoProfile -NonInteractive -File ""$PSCommandPath"" -Action $Action -Target $Target -MeshPort $MeshPort"
    try {
        $child = Start-Process -FilePath $shell -ArgumentList $arguments -Verb RunAs -WindowStyle Hidden -Wait -PassThru
    } catch {
        throw "Network permission not granted. Setup stopped. $($_.Exception.Message)"
    }
    if ($child.ExitCode -ne 0) { throw "Firewall $Action failed. Setup stopped. Check Windows firewall policy." }
    $remaining = @(Get-RhyaxMissingRules).Count
    if (($Action -eq 'Install' -and $remaining) -or ($Action -eq 'Remove' -and $remaining -ne $specs.Count)) {
        throw "Firewall $Action could not be verified."
    }
    return
}

if ($Action -eq 'Remove') {
    foreach ($spec in $changes) { Remove-NetFirewallRule -PolicyStore PersistentStore -Name $spec.Name -ErrorAction Stop }
    return
}
$added = @()
try {
    foreach ($spec in $changes) {
        New-NetFirewallRule -PolicyStore PersistentStore @spec -ErrorAction Stop | Out-Null
        $added += $spec.Name
    }
    if (@(Get-RhyaxMissingRules).Count) { throw 'Installed permissions are not active.' }
} catch {
    foreach ($name in $added) { Remove-NetFirewallRule -PolicyStore PersistentStore -Name $name -ErrorAction Continue }
    throw
}
