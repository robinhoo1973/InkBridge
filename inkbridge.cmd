@echo off
rem InkBridge launcher for Windows.
setlocal EnableExtensions
set "HERE=%~dp0"
set "PYEXE="

python -c "import sys; sys.exit(0 if sys.version_info >= (3,10) else 1)" >nul 2>nul
if not errorlevel 1 (
  set "PYEXE=python"
  goto deps
)
py -3 -c "import sys; sys.exit(0 if sys.version_info >= (3,10) else 1)" >nul 2>nul
if not errorlevel 1 (
  set "PYEXE=py -3"
  goto deps
)

echo Python 3.10+ not found. Installing via winget...
where winget >nul 2>nul
if errorlevel 1 goto nopy
winget install -e --id Python.Python.3.13 --silent --accept-package-agreements --accept-source-agreements
if errorlevel 1 echo winget reported an error; checking installation anyway.

for /d %%D in ("%LOCALAPPDATA%\Programs\Python\Python3*") do (
  if exist "%%~fD\python.exe" (
    "%%~fD\python.exe" -c "import sys; sys.exit(0 if sys.version_info >= (3,10) else 1)" >nul 2>nul
    if not errorlevel 1 set PYEXE="%%~fD\python.exe"
  )
)
if defined PYEXE goto deps
py -3 -c "import sys; sys.exit(0 if sys.version_info >= (3,10) else 1)" >nul 2>nul
if not errorlevel 1 set "PYEXE=py -3"
if defined PYEXE goto deps
goto nopy

:deps
%PYEXE% "%HERE%inkbridge.py" --check-deps >nul 2>nul
if errorlevel 1 (
  echo Installing missing components...
  %PYEXE% "%HERE%inkbridge.py" --install --yes
  if errorlevel 1 echo Component installation failed or incomplete.
)
%PYEXE% "%HERE%inkbridge.py" %*
exit /b %errorlevel%

:nopy
echo Python 3.10+ could not be installed automatically.
echo Install manually: winget install -e --id Python.Python.3.13
echo Then reopen PowerShell and run inkbridge.cmd again.
if "%~1"=="" pause
exit /b 1
