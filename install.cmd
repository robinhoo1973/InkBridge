@echo off
setlocal
rem InkBridge installer for Windows CMD.
rem
rem Usage:
rem   curl.exe -fsSL https://robinhoo1973.github.io/InkBridge/install.cmd -o "%TEMP%\inkbridge-install.cmd" && "%TEMP%\inkbridge-install.cmd"
rem
rem The actual installer is PowerShell-based (install.ps1), matching the
rem `curl ... | bash` flow on Linux/macOS as closely as Windows allows.

set "PS1_URL=https://robinhoo1973.github.io/InkBridge/install.ps1"
if defined INKBRIDGE_PS1_URL set "PS1_URL=%INKBRIDGE_PS1_URL%"

where powershell >nul 2>nul
if errorlevel 1 (
  echo Windows PowerShell not found. Install PowerShell 5.1 or newer.
  exit /b 1
)

powershell -NoProfile -ExecutionPolicy Bypass -Command "irm '%PS1_URL%' | iex"
exit /b %errorlevel%
