# 编译入口程序到本地目录。默认产出当前平台的 bin/<命令>[.exe]。
# 产物不入库（.gitignore 已忽略 *.exe）；发布时用 -GOOS/-GOARCH 交叉编译。
#
# 版本号来自仓库根的 VERSION 文件，经 -ldflags -X 注入 platform/version.Build：
# 源码直接 go build 时是 dev，走本脚本才是正式版。
param(
    [string]$OutputDir = "bin",
    [string]$GOOS = "",
    [string]$GOARCH = "",
    [string]$Version = "",
    [switch]$StripDebug
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$repoRoot = Split-Path -Parent $root
Push-Location $root
try {
    $goosValue = if ($GOOS) { $GOOS } else { (& go env GOOS).Trim() }
    $goarchValue = if ($GOARCH) { $GOARCH } else { (& go env GOARCH).Trim() }
    $ext = if ($goosValue -eq "windows") { ".exe" } else { "" }

    # 版本：显式参数 > 仓库根 VERSION > dev（没有版本文件时仍能构建，只是标 dev）。
    $ver = if ($Version) { $Version } else { "" }
    if (-not $ver) {
        $versionFile = Join-Path $repoRoot "VERSION"
        if (Test-Path $versionFile) {
            $ver = (Get-Content $versionFile -Raw).Trim()
        }
    }
    if (-not $ver) { $ver = "dev" }
    # 规则见仓库根 VERSIONING.md；dev 只用于没有 VERSION 的本地构建。
    if ($ver -notmatch '^(?:(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-dev\.[1-9]\d*)?|dev(?:-[0-9a-fA-F]{7,40})?)$') {
        throw "版本号不符合 VERSIONING.md 规则（应为 X.Y.Z 或 X.Y.Z-dev.N）: $ver"
    }
    $commit = ""
    try { $commit = (& git rev-parse --short HEAD 2>$null).Trim() } catch { $commit = "" }
    $buildTime = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
    Write-Host "版本：$ver（提交 $(if ($commit) { $commit } else { '未知' })）"

    # ada-relay 是可单独部署到公网主机的轻量中继进程，随桌面发行物的 bin/ 一并编译。
    $commands = @("ada", "ada-relay", "ada-demo", "ada-ts-demo")
    if (-not $OutputDir) { throw "-OutputDir 不能为空" }
    # 允许绝对路径;相对路径一律相对仓库根,避免受调用方 cwd 影响。
    $outAbs = if ([IO.Path]::IsPathRooted($OutputDir)) { $OutputDir } else { Join-Path $root $OutputDir }
    New-Item -ItemType Directory -Force -Path $outAbs | Out-Null

    # 交叉编译会改变 go env；只在本脚本进程里临时设置，避免污染当前 shell。
    $oldGOOS = $env:GOOS
    $oldGOARCH = $env:GOARCH
    $oldCGO = $env:CGO_ENABLED
    $env:GOOS = $goosValue
    $env:GOARCH = $goarchValue
    $env:CGO_ENABLED = "0"
    try {
        $flags = @()
        if ($StripDebug) { $flags += @("-s", "-w") }
        $flags += @(
            "-X", "github.com/issueye/ada_go_v2/platform/version.Build=$ver",
            "-X", "github.com/issueye/ada_go_v2/platform/version.Commit=$commit",
            "-X", "github.com/issueye/ada_go_v2/platform/version.BuildTime=$buildTime"
        )
        $ldflags = $flags -join " "
        foreach ($cmd in $commands) {
            $out = Join-Path $outAbs ($cmd + $ext)
            Write-Host "build $cmd -> $out ($goosValue/$goarchValue)"
            $buildArgs = @("build", "-trimpath", "-ldflags", $ldflags, "-o", $out, "./cmd/$cmd")
            & go @buildArgs
            if ($LASTEXITCODE -ne 0) {
                throw "编译 $cmd 失败（exit $LASTEXITCODE）"
            }
            $size = (Get-Item $out).Length
            Write-Host ("  产物 {0:N2} MB" -f ($size / 1MB))
        }
    }
    finally {
        $env:GOOS = $oldGOOS
        $env:GOARCH = $oldGOARCH
        $env:CGO_ENABLED = $oldCGO
    }

    Write-Host "完成：$outAbs"
}
finally {
    Pop-Location
}
