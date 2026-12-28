# No administrator access or installed modules needed. Do not touch the machine policy.
$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { return }
$helper = Join-Path $PSScriptRoot 'windows-network.ps1'
$root = Split-Path -Parent $PSScriptRoot
$state = @{ Rules = @(); Requests = 0 }
function Get-NetFirewallRule { $state.Rules }
function Get-NetFirewallApplicationFilter { param($AssociatedNetFirewallRule) $AssociatedNetFirewallRule }
function Get-NetFirewallAddressFilter { param($AssociatedNetFirewallRule) $AssociatedNetFirewallRule }
function Get-NetFirewallPortFilter { param($AssociatedNetFirewallRule) $AssociatedNetFirewallRule }
function Start-Process { $state.Requests++; throw 'simulated denial' }
function New-NetFirewallRule { $state.Requests++; throw 'simulated denial' }
function Remove-NetFirewallRule { throw 'unexpected removal' }
function Invoke-WebRequest { throw 'unexpected download' }
function npm.cmd { throw 'unexpected package install' }
function Assert-RhyaxFailure([scriptblock]$Operation, [string]$Expected) {
    try { & $Operation } catch {
        if ($_.Exception.Message -notmatch $Expected) { throw }
        return
    }
    throw "Expected failure: $Expected"
}

Push-Location $root
try {
    Assert-RhyaxFailure { & .\dev.ps1 -Setup } 'simulated denial'
    if ($state.Requests -ne 1) { throw 'setup must stop on the first rejection' }
    Assert-RhyaxFailure { & .\dev.ps1 -Node auto -MeshListen '192.168.1.20:47832' } 'Missing Rhyaxon'
    Assert-RhyaxFailure { & .\scripts\with-mesh.ps1 multicast } 'Missing Rhyaxon'
    Assert-RhyaxFailure { & .\dev.ps1 -Node auto -MeshListen '0.0.0.0:0' } 'fixed TCP port'
    foreach ($row in @(
        @('Peer','rhyax-mesh.exe','TCP',47832,'LocalSubnet'),
        @('Discovery','rhyax-mesh.exe','UDP',47899,'LocalSubnet'),
        @('MeshTest','mesh-multicast.test.exe','UDP',47900,'127.0.0.1'),
        @('StationTest','rhyax-multicast.test.exe','UDP',47901,'127.0.0.1')
    )) {
        $state.Rules += [pscustomobject]@{
            Name = 'Rhyaxon.P2P.v1.' + $row[0]
            Program = Join-Path $root ".local\$($row[1])"
            Protocol = $row[2]; LocalPort = @($row[3]); RemoteAddress = @($row[4])
            RemotePort = 'Any'; LocalAddress = 'Any'
            Profile = 'Private, Public'; Enabled = 'True'; Direction = 'Inbound'
            Action = 'Allow'; EdgeTraversalPolicy = 'Block'; EnforcementStatus = @('Enforced')
        }
    }
    & $helper -Action Install -Target All
    & $helper -Action Check -Target All
    Assert-RhyaxFailure { & $helper -Action Check -MeshPort 47833 } 'mismatch'
    Assert-RhyaxFailure { & .\scripts\with-mesh.ps1 run -mesh-discovery '239.255.42.99:49000' } 'discovery port'
    Assert-RhyaxFailure { & .\scripts\with-mesh.ps1 run '-mesh-listen=0.0.0.0:47999' } 'mismatch'
    $state.Rules[0].LocalPort = 47833
    & $helper -Action Check -Listen '192.168.1.20:47833'
    $state.Rules[2].RemoteAddress = 'Any'
    Assert-RhyaxFailure { & $helper -Action Check -Target Tests } 'mismatch'
    $state.Rules[0].Program = 'C:\unrelated.exe'
    Assert-RhyaxFailure { & $helper -Action Remove } 'another installation'
    if ($state.Requests -ne 1) { throw 'unexpected repeat elevation' }
    Write-Host 'PASS: setup refusal, launch guards, repeat setup and rule scope checks'
} finally {
    Pop-Location
}
