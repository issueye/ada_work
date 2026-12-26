@echo off
rem 构建 A哒：生成 bin\ada_chat.exe。
rem 发布参数与 MyGo 官方一致：-trimpath、去掉 inspector、生产标记、Windows GUI 子系统。
rem 用法：build.bat        构建并在双击运行时暂停
rem       build.bat -q     构建后直接返回（终端、CI 用）
setlocal
chcp 65001 >nul
cd /d "%~dp0"

set "OUT=bin\ada_chat.exe"
set "PKG=./cmd/ada_chat"
set "CODE=0"

where go >nul 2>nul
if errorlevel 1 goto :nogo

for /f "tokens=3" %%v in ('go version') do echo 使用 Go %%v

if not exist bin mkdir bin

rem 版本注入：VERSION 文件 + git 提交 + 构建时间，界面 footer/设置「关于」据此核对是否换新版。
set "VER=dev"
if exist ..\VERSION set /p VER=<..\VERSION
set "COMMIT="
for /f %%c in ('git rev-parse --short HEAD 2^>nul') do set "COMMIT=%%c"
for /f %%t in ('powershell -NoProfile -Command "(Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')"') do set "BUILDTIME=%%t"
echo 版本 %VER% 提交 %COMMIT% 构建 %BUILDTIME%
echo 构建 %OUT% ...
set CGO_ENABLED=0
go build -trimpath -tags mygo_noinspector ^
  -ldflags "-s -w -H=windowsgui -X github.com/egoist/mygo.production=1 -X ada_chat/internal/app.Version=%VER% -X ada_chat/internal/app.Commit=%COMMIT% -X ada_chat/internal/app.BuildTime=%BUILDTIME%" ^
  -o "%OUT%" "%PKG%"
if errorlevel 1 goto :fail

rem 独立进程与 ada_chat 同放 bin\：发布版同目录查找，mygo dev 按 bin\ 查找。
echo 构建 bin\computer_use.exe、bin\ada_pty.exe 与 bin\ada_index.exe ...
go -C ..\plugins\computer_use build -trimpath -tags mygo_noinspector ^
  -ldflags "-s -w -X github.com/egoist/mygo.production=1 -X main.Commit=%COMMIT% -X main.BuildTime=%BUILDTIME%" ^
  -o "%CD%\bin\computer_use.exe" .\cmd\computer_use
if errorlevel 1 goto :fail
go -C ..\plugins\ada_kako build -trimpath -tags mygo_noinspector ^
  -ldflags "-s -w -X github.com/egoist/mygo.production=1 -X main.Commit=%COMMIT% -X main.BuildTime=%BUILDTIME%" ^
  -o "%CD%\bin\ada_pty.exe" .\cmd\ada_pty
if errorlevel 1 goto :fail
go -C ..\plugins\ada_index build -trimpath -tags mygo_noinspector ^
  -ldflags "-s -w -X github.com/egoist/mygo.production=1 -X main.Commit=%COMMIT% -X main.BuildTime=%BUILDTIME%" ^
  -o "%CD%\bin\ada_index.exe" .\cmd\ada_index
if errorlevel 1 goto :fail

for %%f in ("%OUT%") do set "SIZE=%%~zf"
echo 完成：%CD%\%OUT%（%SIZE% 字节）
goto :done

:nogo
echo [错误] 没有找到 go 命令，请安装 Go 1.27 或更新版本：https://go.dev/dl/
set "CODE=1"
goto :done

:fail
echo [错误] 构建失败，上面的输出里能看到原因。
set "CODE=1"
goto :done

:done
if /i "%~1"=="-q" exit /b %CODE%
rem 双击运行时停一下，免得窗口一闪而过；从命令行调用时不打断。
echo %CMDCMDLINE% | find /i "/c" >nul
if not errorlevel 1 pause
exit /b %CODE%
