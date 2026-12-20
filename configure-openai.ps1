# Only for the opt-in comparison tests. The DPAPI file is outside the repo.
[CmdletBinding()]
param([switch]$Remove)
$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Set OPENAI_API_KEY in your local shell on non-Windows systems.' }
$dir = Join-Path $env:LOCALAPPDATA 'Rhyaxon'
$file = Join-Path $dir 'openai.dpapi'
if ($Remove) {
    if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
    Write-Host 'Local OpenAI key removed.'
    return
}
$secret = Read-Host 'OpenAI API key (hidden, stored using Windows DPAPI)' -AsSecureString
try {
    if ($secret.Length -lt 12) { throw 'Incomplete key. No changes made.' }
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
    ConvertFrom-SecureString -SecureString $secret | Set-Content -LiteralPath $file -Encoding Ascii
} finally {
    $secret.Dispose()
}
Write-Host 'Saved for this Windows user. No API request was sent.'
