@echo off
cd /d "%~dp0"
powershell.exe -NoProfile -File ".\Start.ps1" -Scene peers
if errorlevel 1 pause
