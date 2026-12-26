@echo off
setlocal
set "PSModulePath="
pushd "%~dp0" || exit /b 1
"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoLogo -NoProfile -ExecutionPolicy Bypass -File ".\Local.ps1" %*
set "result=%errorlevel%"
popd
pause
exit /b %result%
