@echo off
cd /d "%~dp0"
powershell.exe -NoProfile -File ".\Start.ps1" -Scene campus
if errorlevel 1 pause
