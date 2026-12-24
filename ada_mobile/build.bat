@echo off
rem 构建 A哒移动端：调用 go.mod 锁定的 MyGo，生成 Android APK 与 AAB。
rem 用法：build.bat        构建并在双击运行时暂停
rem       build.bat -q     构建后直接返回（终端、CI 用）
setlocal
chcp 65001 >nul
cd /d "%~dp0"

set "PLATFORM=android/arm64"
set "OUTDIR=dist\android"
set "CODE=0"

where go >nul 2>nul
if errorlevel 1 goto :nogo

for /f "tokens=3" %%v in ('go version') do echo 使用 Go %%v

echo 构建 A哒移动端（%PLATFORM%）...
go tool mygo build -platform "%PLATFORM%"
if errorlevel 1 goto :fail

echo 完成：安装包已生成到 %CD%\%OUTDIR%
goto :done

:nogo
echo [错误] 没有找到 go 命令，请安装 Go 1.27 或更新版本：https://go.dev/dl/
set "CODE=1"
goto :done

:fail
echo [错误] 移动端构建失败，上面的输出里能看到原因。
echo        可执行 go tool mygo doctor 检查 Android SDK、NDK 和 JDK。
set "CODE=1"
goto :done

:done
if /i "%~1"=="-q" exit /b %CODE%
rem 双击运行时停一下，免得窗口一闪而过；从命令行调用时不打断。
echo %CMDCMDLINE% | find /i "/c" >nul
if not errorlevel 1 pause
exit /b %CODE%
