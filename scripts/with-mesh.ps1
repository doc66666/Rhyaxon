# Build the mesh client and run local or native discovery checks.
param([ValidateSet('test','build','vet','run','multicast','setup')][string]$Action='build')
$ErrorActionPreference='Stop'
Push-Location (Join-Path $PSScriptRoot '..')
try {
  $argsGo=@('-tags=mesh')
  if ($Action -eq 'run' -and $env:OS -eq 'Windows_NT') {
    $network=@{}
    for ($i=0; $i -lt $args.Count; $i++) {
      if ($args[$i] -match '^--?mesh-(listen|discovery)(?:=(.*))?$') {
        $key=$Matches[1]
        $network[$key]=if ($Matches.ContainsKey(2)) {$Matches[2]} else {$i++; $args[$i]}
      }
    }
    & "$PSScriptRoot\windows-network.ps1" -Action Check @network
  }
  if (!(Test-Path 'internal/mesh/node.go')) {
    New-Item -ItemType Directory -Path 'internal/mesh' -Force | Out-Null
    $root=(Get-Location).Path
    $ref='12c56ca3bedaffab606443fcea5db12ffb6444b7'
    $snapshot=Join-Path $root ".local/mesh-$($ref.Substring(0,7))"
    New-Item -ItemType Directory -Path $snapshot -Force | Out-Null
    $path=Join-Path $snapshot 'snapshot.tar'
    git archive "--output=$path" $ref internal/mesh
    if ($LASTEXITCODE) {throw "Run git fetch origin character2 first"}
    tar -xf $path -C $snapshot
    if ($LASTEXITCODE) {throw 'mesh archive could not be extracted'}
    $map=@{}
    foreach ($file in Get-ChildItem "$snapshot/internal/mesh" -Filter '*.go') {
      $map[(Join-Path $root "internal/mesh/$($file.Name)")]=$file.FullName
    }
    $overlay=Join-Path $snapshot 'overlay.json'
    $json=@{Replace=$map}|ConvertTo-Json -Depth 3
    [IO.File]::WriteAllText($overlay,$json,[Text.UTF8Encoding]::new($false))
    $argsGo+="-overlay=$overlay"
  }
  if ($Action -in @('multicast','setup')) {
    # Native multicast uses a wildcard UDP listener. Never launch it from
    # a changing go-build path or inherit this opt-in in the next suite.
    if ($env:OS -eq 'Windows_NT') {
      if ($Action -eq 'setup') {
        & "$PSScriptRoot\windows-network.ps1" -Action Install -Target All
      } else {
        & "$PSScriptRoot\windows-network.ps1" -Action Check -Target Tests
      }
    }
    $previousMulticast=$env:RHYAX_TEST_MULTICAST
    try {
      New-Item -ItemType Directory -Force -Path '.local' | Out-Null
      foreach ($target in @('internal/mesh','cmd/rhyax')) {
        $binary=Join-Path $PWD ('.local/'+(Split-Path -Leaf $target)+'-multicast.test.exe')
        go test -c @argsGo -o $binary "./$target"
        if ($LASTEXITCODE) {throw "build failed for $target"}
        if ($Action -eq 'setup') {continue}
        $env:RHYAX_TEST_MULTICAST='1'
        & $binary '-test.run=^Test(StationDiscoveryAfterPortChange|LANDiscoveryUpdatesOnlyPairedPeersAndReconnectAfterRestart)$' '-test.v'
        if ($LASTEXITCODE) {throw "multicast test failed for $target"}
      }
    } finally { $env:RHYAX_TEST_MULTICAST=$previousMulticast }
  }
  elseif ($Action -in @('test','vet')) {go $Action @argsGo ./internal/mesh/... ./internal/bridge/... ./cmd/rhyax/...}
  else {
    npm.cmd run build
    if ($LASTEXITCODE) {throw 'UI build failed'}
    go build @argsGo -o .local/rhyax-mesh.exe ./cmd/rhyax
    if ($LASTEXITCODE) {throw 'Mesh build failed'}
    if ($Action -eq 'run') {& .\.local\rhyax-mesh.exe @args}
  }
  if ($LASTEXITCODE) {throw "mesh $Action failed"}
} finally {Pop-Location}
