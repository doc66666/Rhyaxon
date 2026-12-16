# The encrypted value is bound to the current Windows account and machine.
[CmdletBinding()]
param([switch]$Remove)
$ErrorActionPreference = 'Stop'
$dir = Join-Path $env:LOCALAPPDATA 'Rhyaxon'
$file = Join-Path $dir 'deepseek.dpapi'
if ($Remove) {
    if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
    Write-Host 'Saved key removed. Restart Rhyax to clear its in-memory copy.'
    return
}
$secret = Read-Host 'DeepSeek API key (input hidden, stored with Windows DPAPI)' -AsSecureString
try {
    if ($secret.Length -lt 12) { throw 'Empty or incomplete key. No changes made.' }
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
    ConvertFrom-SecureString -SecureString $secret | Set-Content -LiteralPath $file -Encoding Ascii
} finally {
    $secret.Dispose()
}
Write-Host 'Saved for this Windows user. Run .\dev.ps1 -DeepSeek to enable it.'
