# 开发期 TypeScript 类型检查（可选；构建/运行不需要 Node）。
# 用法: pwsh scripts/typecheck-ts.ps1   (在 ada_go 目录执行，或任意位置传 -Root)
param([string]$Root = "")
$ErrorActionPreference = "Stop"
if (-not $Root) { $Root = Split-Path -Parent $PSScriptRoot }
Push-Location $Root
try {
    # 固定版本，避免 @latest 在不同机器上给出不同结论；npx 会复用本机缓存。
    & npx --yes -p typescript@5.6.3 tsc -p tsconfig.plugins.json
    exit $LASTEXITCODE
} finally {
    Pop-Location
}
