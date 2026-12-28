[CmdletBinding()]
param(
    [string]$Binary,
    [string]$Lighthouse,
    [string]$Output
)
$ErrorActionPreference = 'Stop'
if (!$Binary) { $Binary = Join-Path $PSScriptRoot '..\.local\clients\windows-amd64\rhyaxon.exe' }
if (!$Lighthouse) { $Lighthouse = Join-Path $PSScriptRoot '..\.local\tonight-server\lighthouse.json' }
if (!$Output) { $Output = Join-Path $PSScriptRoot '..\.local\tonight\Rhyaxon-Windows-x64.zip' }
Add-Type -AssemblyName System.IO.Compression.FileSystem
$binaryFile = (Get-Item -LiteralPath $Binary).FullName
$lightFile = (Get-Item -LiteralPath $Lighthouse).FullName
$zipFile = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Output)
if ([IO.Path]::GetExtension($zipFile) -ne '.zip') { throw 'The output file must end in .zip.' }
if ([IO.Path]::GetExtension($binaryFile) -ne '.exe') { throw 'Expected a packaged Windows client.' }

# Only export the three lightAccess fields. Do not archive the parent folder,
# local profiles, any server identity, user configuration, model key or SSH file.
try {
    $raw = [IO.File]::ReadAllText($lightFile) | ConvertFrom-Json
    $fields = @($raw.PSObject.Properties.Name)
    if ($fields.Count -ne 3 -or $fields -cnotcontains 'address' -or $fields -cnotcontains 'access' -or $fields -cnotcontains 'publicKey') { throw 'fields' }
    if ($raw.address -notmatch '^([0-9]{1,3}\.){3}[0-9]{1,3}:[1-9][0-9]{0,4}$') { throw 'endpoint' }
    $ip, $port = $raw.address.Split(':')
    if (![Net.IPAddress]::Parse($ip) -or [int]$port -gt 65535) { throw 'endpoint' }
    $light = [ordered]@{address=$raw.address}
    foreach ($k in 'publicKey','access') {
        $bytes = [Convert]::FromBase64String($raw.$k)
        if ($bytes.Length -ne 32) { throw 'length' }
        $light[$k] = [Convert]::ToBase64String($bytes)
    }
} catch { throw 'Invalid lighthouse access file. Use only a client enrollment lighthouse.json.' }

function Write-LabEntry($Archive, [string]$Name, [string]$Text, [bool]$Bom) {
    $writer = [IO.StreamWriter]::new($Archive.CreateEntry($Name).Open(), [Text.UTF8Encoding]::new($Bom))
    try { $writer.Write(($Text.TrimStart([char]0xfeff) -replace '\r?\n', "`r`n") + "`r`n") }
    finally { $writer.Dispose() }
}
$dir = [IO.Path]::GetDirectoryName($zipFile)
[void][IO.Directory]::CreateDirectory($dir)
$temp = Join-Path $dir ([IO.Path]::GetRandomFileName())
try {
    $zip = [IO.Compression.ZipFile]::Open($temp,'Create')
    try {
        [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip, $binaryFile, 'rhyaxon.exe')
        Write-LabEntry $zip 'lighthouse.json' ($light | ConvertTo-Json -Compress) $false
        Write-LabEntry $zip 'Start.cmd' ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'windows-lab.cmd'))) $false
        Write-LabEntry $zip 'Start.ps1' ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'windows-lab.ps1'))) $true
        Write-LabEntry $zip 'INTERNAL-ONLY.txt' ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'windows-lab.txt'))) $true
    } finally { $zip.Dispose() }
    if ([IO.File]::Exists($zipFile)) { [IO.File]::Replace($temp,$zipFile,[NullString]::Value) }
    else { [IO.File]::Move($temp,$zipFile) }
} finally {
    if ([IO.File]::Exists($temp)) { [IO.File]::Delete($temp) }
}
Write-Warning 'INTERNAL ONLY. Contains a private lighthouse access credential. Do not publish this ZIP.'
Get-FileHash -LiteralPath $zipFile -Algorithm SHA256
