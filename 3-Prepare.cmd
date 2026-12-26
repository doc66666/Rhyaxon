@echo off
cd /d "%~dp0"
powershell.exe -NoProfile -File ".\Local.ps1"
pause
