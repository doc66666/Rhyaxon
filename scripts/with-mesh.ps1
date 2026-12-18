# Exercise the exact reviewed P2 PR without changing either Git branch.
param([ValidateSet('test','build','vet','run')][string]$Action='build')
$ErrorActionPreference='Stop'
Push-Location (Join-Path $PSScriptRoot '..')
try {
  $argsGo=@('-tags=mesh')
  if (!(Test-Path 'internal/mesh/node.go')) {
    New-Item -ItemType Directory -Path 'internal/mesh' -Force | Out-Null
    $root=(Get-Location).Path
    $ref='7148bea0050dbc79f007f165bacce30a445aea11'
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
  if ($Action -in @('test','vet')) {go $Action @argsGo ./internal/mesh/... ./internal/bridge/... ./cmd/rhyax/...}
  else {
    npm.cmd run build
    if ($LASTEXITCODE) {throw 'UI build failed'}
    if ($Action -eq 'build') {go build @argsGo -o .local/rhyax-mesh.exe ./cmd/rhyax}
    else {go run @argsGo ./cmd/rhyax @args}
  }
  if ($LASTEXITCODE) {throw "mesh $Action failed"}
} finally {Pop-Location}
