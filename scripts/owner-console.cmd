@echo off
setlocal
if not defined RHYAX_LAB_SSH set "RHYAX_LAB_SSH=rhyaxon-gateway"
title Rhyaxon - Owner console
echo Owner access only. Do not distribute this file with the lab clients.
echo After SSH has connected, open http://127.0.0.1:47931/
echo Manage phones at http://127.0.0.1:47931/mobile
echo Keep this window open. Press Ctrl+C to disconnect.
"%SystemRoot%\System32\OpenSSH\ssh.exe" -N -T -o ExitOnForwardFailure=yes -o ForwardAgent=no -o ServerAliveInterval=20 -o ServerAliveCountMax=3 -L 127.0.0.1:47931:127.0.0.1:47931 "%RHYAX_LAB_SSH%"
if errorlevel 1 pause
endlocal
