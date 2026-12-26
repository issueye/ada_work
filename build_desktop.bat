@echo off
setlocal EnableExtensions DisableDelayedExpansion
chcp 65001 >nul

rem One-click entry for the Windows desktop release build.
rem Calls ada_go\scripts\package.ps1 with -IncludeChat so ada_chat.exe
rem and all built-in / TS plugins are packaged together.
rem Extra arguments are forwarded to package.ps1 (e.g. -NoZip -StripDebug -Version 0.4.1).
rem Add -NoPause to skip the final pause (for CI / automation).

set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"
set "SCRIPT=%ROOT%\ada_go\scripts\package.ps1"

if not exist "%SCRIPT%" (
    echo [ERROR] Not found: %SCRIPT%
    goto :fail
)

where go >nul 2>nul
if errorlevel 1 (
    echo [ERROR] Go toolchain not found in PATH.
    goto :fail
)

set "EXTRA="
set "NO_PAUSE="
:parse_args
if "%~1"=="" goto :parsed
if /i "%~1"=="-NoPause" (
    set "NO_PAUSE=1"
) else (
    if defined EXTRA (
        set "EXTRA=%EXTRA% %~1"
    ) else (
        set "EXTRA=%~1"
    )
)
shift
goto :parse_args
:parsed

set "VER="
if exist "%ROOT%\VERSION" set /p VER=<"%ROOT%\VERSION"
if not defined VER set "VER=dev"

echo === Ada Desktop Release Build ===
echo Version : %VER%
echo Script  : %SCRIPT%
echo Output  : %ROOT%\dist
echo Extra   : %EXTRA%
echo.

powershell -NoProfile -ExecutionPolicy Bypass -File "%SCRIPT%" -IncludeChat -OutputDir ..\dist %EXTRA%
set "RC=%ERRORLEVEL%"
echo.
if not "%RC%"=="0" (
    echo [FAILED] package.ps1 exited with code %RC%
    goto :fail
)

echo [OK] Release dir : %ROOT%\dist\ada-%VER%-windows-amd64
echo [OK] Release zip : %ROOT%\dist\ada-%VER%-windows-amd64.zip
if not defined NO_PAUSE pause
exit /b 0

:fail
if not defined NO_PAUSE pause
exit /b 1
