@echo off
setlocal
rem Double-click: start the existing services and open the management page.
rem Optional action: Start (default), Web, Music, Status.
if not exist "%~dp0Launch-Local.ps1" (
  echo Launcher script not found. Keep this BAT in the scripts directory.
  pause
  exit /b 1
)
start "" "%SystemRoot%\System32\wscript.exe" //nologo "%~dp0Launch-Local.vbs" %*
exit /b
