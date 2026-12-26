@echo off
setlocal EnableExtensions DisableDelayedExpansion
chcp 65001 >nul

rem One-click build for tools\ada_pack (the ada_work packager itself).
rem Injects VERSION + git commit + build time, same as package.ps1.
rem Usage: build_ada_pack.bat [-NoPause] [extra go build args]
rem Output: dist\ada_pack.exe

set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"
set "SRC=%ROOT%\tools\ada_pack"
set "OUTDIR=%ROOT%\dist"
set "OUT=%OUTDIR%\ada_pack.exe"

if not exist "%SRC%\main.go" (
    echo [ERROR] Not found: %SRC%\main.go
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

set "COMMIT="
for /f "delims=" %%i in ('git -C "%ROOT%" rev-parse --short HEAD 2^>nul') do set "COMMIT=%%i"
if not defined COMMIT set "COMMIT=unknown"

set "BUILDTIME="
for /f "delims=" %%i in ('powershell -NoProfile -Command "[DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ')" 2^>nul') do set "BUILDTIME=%%i"

echo === Ada Pack Build ===
echo Version : %VER%
echo Commit  : %COMMIT%
echo Output  : %OUT%
echo.

if not exist "%OUTDIR%" mkdir "%OUTDIR%"

set "LDFLAGS=-s -w -H=windowsgui -X github.com/egoist/mygo.production=1 -X main.Version=%VER% -X main.Commit=%COMMIT% -X main.BuildTime=%BUILDTIME%"

pushd "%SRC%"
go build -trimpath -tags mygo_noinspector -ldflags "%LDFLAGS%" -o "%OUT%" %EXTRA% .
set "RC=%ERRORLEVEL%"
popd

if not "%RC%"=="0" (
    echo.
    echo [ERROR] Build failed with exit code %RC%.
    goto :fail
)

echo.
echo [OK] Built: %OUT%
"%OUT%" --version
goto :done

:fail
if not defined NO_PAUSE pause
exit /b 1

:done
if not defined NO_PAUSE pause
exit /b 0
