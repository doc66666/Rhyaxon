@echo off
setlocal
set "PSModulePath="
pushd "%~dp0" || exit /b 1
"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoLogo -NoProfile -ExecutionPolicy Bypass -File ".\Start.ps1" -Scene peers %*
set "result=%errorlevel%"
popd
if not "%result%"=="0" pause
exit /b %result%
