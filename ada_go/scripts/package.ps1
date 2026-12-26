# 编译并打包发布物:
#   dist/<name>/bin/       入口二进制
#   dist/<name>/plugins/   由编译进二进制的 builtins 自动导出的 plugin.json
#   dist/<name>/presets/   只引用包内 plugins/workspace/data 的发布 preset
#   dist/<name>/workspace/ 默认工作区与 docs 只读示例
#
# 关键约束:Go 插件清单不是从 examples/ 手抄,而是从 builtins.Plugins() 导出,
# 因此发布包的 Go 清单与二进制内置插件集合一致;TS 插件按目录复制源码与清单
# (内置 text-helper/shell-helper + examples 里的示例脚本插件),运行时由包内 esbuild 编译。
param(
    [string]$Version = "",
    [string]$GOOS = "",
    [string]$GOARCH = "",
    [string]$OutputDir = "dist",
    [string]$LLMEndpoint = "",
    [string]$LLMModel = "",
    [switch]$SkipBuild,
    [switch]$NoZip,
    [switch]$StripDebug,
    # 把同一仓库里的桌面宿主 ../ada_chat 一并编译进 bin/。
    # 默认关闭:只发 agent 运行时不需要它;桌面产品用 -IncludeChat 一次打齐。
    [switch]$IncludeChat,
    # UI 插件目录(含 plugin.json 与 ui 段);也可直接传插件根。
    # 未传时自动扫描源码 plugins/ 下 kind=ts 且带 ui 段的插件。
    [string[]]$UiPlugins = @(),
    # 保留 ui/ 下的 .tsx/.ts 源码(默认剥离,发布包只带预编译产物)。
    [switch]$KeepUiSources
)

$ErrorActionPreference = "Stop"
# Windows PowerShell 5.1 默认按 ANSI 解码无 BOM 的 UTF-8，含中文的 plugin.json/preset
# 会在 ConvertFrom-Json 处乱码失败；统一让 Get-Content 按 UTF-8 读取（pwsh 7 默认如此）。
$PSDefaultParameterValues['Get-Content:Encoding'] = 'UTF8'
$root = Split-Path -Parent $PSScriptRoot
$repoRoot = Split-Path -Parent $root
Push-Location $root
try {
    $goosValue = if ($GOOS) { $GOOS } else { (& go env GOOS).Trim() }
    $goarchValue = if ($GOARCH) { $GOARCH } else { (& go env GOARCH).Trim() }
    $hostGOOS = (& go env GOOS).Trim()
    $hostGOARCH = (& go env GOARCH).Trim()
    $ext = if ($goosValue -eq "windows") { ".exe" } else { "" }
    $commit = (& git rev-parse --short HEAD).Trim()
    # 版本号优先级：-Version 参数 > 仓库根 VERSION > dev-<commit>。
    # VERSION 是版号的唯一来源：发布包名与二进制的 `ada version` 都从这里来。
    $ver = if ($Version) { $Version } else { "" }
    if (-not $ver) {
        $versionFile = Join-Path $repoRoot "VERSION"
        if (Test-Path $versionFile) {
            $ver = (Get-Content $versionFile -Raw).Trim()
        }
    }
    if (-not $ver) { $ver = "dev-$commit" }
    # 规则见仓库根 VERSIONING.md；dev / dev-<commit> 只允许作为没有 VERSION 时的本地兜底。
    if ($ver -notmatch '^(?:(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-dev\.[1-9]\d*)?|dev(?:-[0-9a-fA-F]{7,40})?)$') {
        throw "版本号不符合 VERSIONING.md 规则（应为 X.Y.Z 或 X.Y.Z-dev.N）: $ver"
    }
    $pkgName = "ada-$ver-$goosValue-$goarchValue"
    if ($LLMEndpoint -and -not $LLMModel) {
        throw "-LLMEndpoint 与 -LLMModel 必须同时提供"
    }
    if ($LLMModel -and -not $LLMEndpoint) {
        throw "-LLMEndpoint 与 -LLMModel 必须同时提供"
    }

    if (-not $OutputDir) { throw "-OutputDir 不能为空" }
    # 允许绝对路径;相对路径一律相对仓库根,避免受调用方 cwd 影响。
    $outRoot = if ([IO.Path]::IsPathRooted($OutputDir)) { $OutputDir } else { Join-Path $root $OutputDir }
    New-Item -ItemType Directory -Force -Path $outRoot | Out-Null
    # 归一化:调用方常写 ../dist;带着 .. 的前缀会让下面的「拒绝删除非输出目录」误判。
    $outRoot = (Resolve-Path -LiteralPath $outRoot).Path
    $pkg = Join-Path $outRoot $pkgName
    $binDir = Join-Path $pkg "bin"
    if ((Test-Path $pkg) -and $SkipBuild) {
        if (-not (Test-Path $binDir)) {
            throw "-SkipBuild 要求已有 $binDir"
        }
        # 复用 bin;清掉上次生成的数据,避免旧 preset/清单残留。
        foreach ($sub in @("plugins", "presets", "data", "workspace", "docs")) {
            $old = Join-Path $pkg $sub
            if (Test-Path $old) { Remove-Item -LiteralPath $old -Recurse -Force }
        }
    } elseif (Test-Path $pkg) {
        $resolved = (Resolve-Path $pkg).Path
        $prefix = $outRoot.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
        if (-not $resolved.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
            throw "拒绝删除非输出目录: $resolved"
        }
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
    New-Item -ItemType Directory -Force -Path $pkg | Out-Null

    # 装配基目录锚点:ada 从 preset 目录向上找 go.mod 或 .ada-base。
    # 发布包没有 go.mod，靠这个文件让 preset 里 data/workspace 的相对路径落在包根。
    Set-Content -LiteralPath (Join-Path $pkg ".ada-base") -Value "ada_go_v2 package root" -Encoding utf8

    if (-not $SkipBuild) {
        # 用当前宿主(PowerShell 5.1 或 pwsh 7)启动子脚本:两者语法已兼容,
        # 不在没有 pwsh 的机器上硬编码解释器名。
        $shell = (Get-Process -Id $PID).Path
        $buildArgs = @("-NoProfile", "-File", (Join-Path $root "scripts/build.ps1"),
            "-OutputDir", $binDir, "-GOOS", $goosValue, "-GOARCH", $goarchValue, "-Version", $ver)
        if ($StripDebug) { $buildArgs += "-StripDebug" }
        & $shell @buildArgs
        if ($LASTEXITCODE -ne 0) {
            throw "编译失败(exit $LASTEXITCODE)"
        }
    }
    foreach ($cmd in @("ada", "ada-demo", "ada-ts-demo")) {
        $exe = Join-Path $binDir ($cmd + $ext)
        if (-not (Test-Path $exe)) {
            throw "缺少二进制: $exe"
        }
    }

    # 桌面宿主(独立 Go 模块 ../ada_chat)按需编译进同一个 bin/:
    # 它是 RPC 客户端,启动 bin/ada$ext 并读 presets/rpc-release.preset.json。
    $chatName = "ada_chat" + $ext
    if ($IncludeChat) {
        $chatRoot = Join-Path (Split-Path -Parent $root) "ada_chat"
        if (-not (Test-Path (Join-Path $chatRoot "go.mod"))) {
            throw "-IncludeChat 需要同仓库的桌面宿主: $chatRoot"
        }
        $chatExe = Join-Path $binDir $chatName
        $ptyExe = Join-Path $binDir ("ada_pty" + $ext)
        $computerExe = Join-Path $binDir ("computer_use" + $ext)
        $indexExe = Join-Path $binDir ("ada_index" + $ext)
        if ($SkipBuild) {
            if (-not (Test-Path $chatExe) -or -not (Test-Path $ptyExe) -or -not (Test-Path $computerExe) -or -not (Test-Path $indexExe)) {
                throw "-SkipBuild 且 -IncludeChat 要求已有 $chatExe、$ptyExe、$computerExe 与 $indexExe"
            }
        } else {
            # 与 ada_chat/build.bat 同一组发布参数:GUI 子系统只在 Windows 目标成立,
            # 其它平台用普通控制台子系统,避免链接器拒绝 -H=windowsgui。
            # 版号与 ada 二进制同源(仓库根 VERSION),桌面的「常规设置」据此显示版本。
            $buildTime = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
            $chatVersionLd = "-X ada_chat/internal/app.Version=$ver -X ada_chat/internal/app.Commit=$commit -X ada_chat/internal/app.BuildTime=$buildTime"
            $chatLd = if ($goosValue -eq "windows") {
                "-s -w -H=windowsgui -X github.com/egoist/mygo.production=1 $chatVersionLd"
            } else {
                "-s -w -X github.com/egoist/mygo.production=1 $chatVersionLd"
            }
            # ada_pty 必须是控制台子系统：windowsgui 产物用重定向 stdio 时
            # os.Stdout 句柄为空，host 的 stdin/stdout RPC 会读不到响应；父进程
            # 用 SysProcAttr.HideWindow 隐藏子进程控制台即可，不丢管道句柄。
            $ptyLd = "-s -w -X github.com/egoist/mygo.production=1"
            $sidecarLd = "$ptyLd -X main.Commit=$commit"
            Write-Host "build ada_chat -> $chatExe ($goosValue/$goarchValue)"
            Push-Location $chatRoot
            $oldChatGOOS = $env:GOOS
            $oldChatGOARCH = $env:GOARCH
            $oldChatCGO = $env:CGO_ENABLED
            $env:GOOS = $goosValue
            $env:GOARCH = $goarchValue
            $env:CGO_ENABLED = "0"
            try {
                & go build -trimpath -tags mygo_noinspector -ldflags $chatLd -o $chatExe ./cmd/ada_chat
                if ($LASTEXITCODE -ne 0) {
                    throw "编译 ada_chat 失败(exit $LASTEXITCODE)"
                }
                # PTY 会话管理不再是桌面进程内的一部分：独立 ada_pty 程序用
                # stdin/stdout 的项目 RPC 协议服务，随 bin/ 一起发布。
                $kakoRoot = Join-Path (Split-Path -Parent $chatRoot) "plugins\ada_kako"
                & go -C $kakoRoot build -trimpath -tags mygo_noinspector -ldflags $ptyLd -o $ptyExe ./cmd/ada_pty
                if ($LASTEXITCODE -ne 0) {
                    throw "编译 ada_pty 失败(exit $LASTEXITCODE)"
                }
                $computerRoot = Join-Path (Split-Path -Parent $chatRoot) "plugins\computer_use"
                & go -C $computerRoot build -trimpath -tags mygo_noinspector -ldflags $sidecarLd -o $computerExe ./cmd/computer_use
                if ($LASTEXITCODE -ne 0) {
                    throw "编译 computer_use 失败(exit $LASTEXITCODE)"
                }
                # ada_index 是全局级代码索引 sidecar：BM25+静态向量实时增量，
                # 同样走 stdin/stdout 项目 RPC，随 bin/ 一起发布。
                $indexRoot = Join-Path (Split-Path -Parent $chatRoot) "plugins\ada_index"
                & go -C $indexRoot build -trimpath -tags mygo_noinspector -ldflags $sidecarLd -o $indexExe ./cmd/ada_index
                if ($LASTEXITCODE -ne 0) {
                    throw "编译 ada_index 失败(exit $LASTEXITCODE)"
                }
            } finally {
                $env:GOOS = $oldChatGOOS
                $env:GOARCH = $oldChatGOARCH
                $env:CGO_ENABLED = $oldChatCGO
                Pop-Location
            }
            $size = (Get-Item $chatExe).Length
            Write-Host ("  产物 {0:N2} MB" -f ($size / 1MB))
            $ptySize = (Get-Item $ptyExe).Length
            Write-Host ("  ada_pty 产物 {0:N2} MB -> {1}" -f ($ptySize / 1MB), $ptyExe)
            $computerSize = (Get-Item $computerExe).Length
            Write-Host ("  computer_use 产物 {0:N2} MB -> {1}" -f ($computerSize / 1MB), $computerExe)
        }
    }

    # 从 compiled builtins 生成清单;不复制 examples 里的手写清单。
    $plugins = Join-Path $pkg "plugins"
    # -source 必须给:Go 插件也可能带 ui 段(mcp-client/session-stats),导出时要
    # 从源码目录回读并保留界面声明 + 复制 ui/ 产物(ADR 0027 §7)。
    & go run ./scripts/tools/builtins-dump -out $plugins -source plugins
    if ($LASTEXITCODE -ne 0) {
        throw "导出内置插件清单失败(exit $LASTEXITCODE)"
    }

    # TS 插件不在 builtins-dump 的导出范围,从统一的插件目录(plugins/<分类>/<目录>)
    # 按清单自动发现 kind=ts 的插件,连同源码与清单一起复制。
    # 新增/改名 TS 插件时不需要改本脚本;它们默认不在 release preset 的 allowlist 里,
    # 因此随包发布但不启用,启用方式与其他未启用插件一致。
    $sourcePlugins = Join-Path $root "plugins"
    $tsPluginDirs = [ordered]@{}
    foreach ($mf in @(Get-ChildItem $sourcePlugins -Recurse -Filter "plugin.json" -File)) {
        $rel = $mf.FullName.Substring($sourcePlugins.Length + 1).Replace("\", "/")
        $manifest = Get-Content $mf.FullName -Raw | ConvertFrom-Json
        if ($manifest.kind -ne "ts") { continue }
        $id = Split-Path -Leaf $mf.DirectoryName
        if ($manifest.id -ne $id) {
            throw "TS 插件 plugins/$rel 的 id($($manifest.id))与目录名($id)不一致"
        }
        if ($tsPluginDirs.Contains($id)) {
            throw "TS 插件 id 重复: $id(plugins/$rel)"
        }
        $tsPluginDirs[$id] = $mf.DirectoryName
    }
    foreach ($id in $tsPluginDirs.Keys) {
        $src = $tsPluginDirs[$id]
        $dest = Join-Path $plugins $id
        # 与 builtins 导出的 Go 清单同名时宁可失败:同名插件会让 loader 按目录覆盖,
        # 发布包到底跑哪份实现就变得不可预测。
        if (Test-Path $dest) {
            throw "TS 插件 $id 与 builtins 导出的插件同名"
        }
        New-Item -ItemType Directory -Force -Path $dest | Out-Null
        Copy-Item (Join-Path $src "*") -Destination $dest -Recurse -Force
        $entry = (Get-Content (Join-Path $src "plugin.json") -Raw | ConvertFrom-Json).entry
        if (-not $entry -or -not (Test-Path (Join-Path $dest $entry))) {
            throw "TS 插件 $id 的入口缺失: $src/plugin.json 的 entry($entry)不在复制结果里"
        }
    }

    # 纯界面插件(kind:"ui")没有 agent 后端,不进上面的 TS 名单;但桌面宿主的内置面板
    # 需要它随包发布(它们与后端插件同一份目录,加载走磁盘,不再 go:embed)。
    # 复制清单 + 预编译 ui/ 产物:桌面端按 ui.manifest.json 预编译装载,不再现场编源码。
    $uiOnlyIds = @()
    foreach ($mf in @(Get-ChildItem $sourcePlugins -Recurse -Filter "plugin.json" -File)) {
        $manifest = Get-Content $mf.FullName -Raw | ConvertFrom-Json
        if ($manifest.kind -ne "ui") { continue }
        $id = Split-Path -Leaf $mf.DirectoryName
        $dest = Join-Path $plugins $id
        if (Test-Path $dest) { throw "UI 插件 $id 与已导出的插件同名" }
        New-Item -ItemType Directory -Force -Path $dest | Out-Null
        Copy-Item (Join-Path $mf.DirectoryName "*") -Destination $dest -Recurse -Force
        $uiOnlyIds += $id
    }

    # —— UI 插件:预编译 ui/ 产物,发布包默认只带产物与清单 ——
    # 一个插件同时有后端(plugin.ts)与界面(ui/),但两个运行时各取所需:
    # agent 只装后端,桌面宿主只装 ui 段。签名/安装由 ada_go 的 install 负责。
    $uiDirs = @()
    $uiIds = @()
    foreach ($p in @($UiPlugins)) {
        if (-not $p) { continue }
        $full = if ([IO.Path]::IsPathRooted($p)) { $p } else { Join-Path $root $p }
        if (-not (Test-Path $full)) { throw "UI 插件目录不存在: $full" }
        if (Test-Path (Join-Path $full "plugin.json")) {
            $uiDirs += $full
        } else {
            foreach ($child in @(Get-ChildItem $full -Directory)) {
                if (Test-Path (Join-Path $child.FullName "plugin.json")) {
                    $uiDirs += $child.FullName
                }
            }
        }
    }
    # 自动发现:源码 plugins/ 里 kind=ts 且带 ui 段的插件。
    # 即使显式传了 -UiPlugins 也要补上这些随内置后端一起复制的界面插件
    # (例如 session-stats):它们以前是 kind=go,由后面的 goUIIds 路径编译,
    # 不会因为显式列表而被漏掉。
    foreach ($id in $tsPluginDirs.Keys) {
        $src = $tsPluginDirs[$id]
        $mf = Get-Content (Join-Path $src "plugin.json") -Raw | ConvertFrom-Json
        if (-not $mf.ui) { continue }
        $srcFull = [IO.Path]::GetFullPath($src)
        $seen = $false
        foreach ($d in @($uiDirs)) {
            if ([IO.Path]::GetFullPath($d) -eq $srcFull) { $seen = $true; break }
        }
        if (-not $seen) { $uiDirs += $src }
    }
    $adatDir = Join-Path $repoRoot "ada_t"
    foreach ($src in @($uiDirs)) {
        $mf = Get-Content (Join-Path $src "plugin.json") -Raw | ConvertFrom-Json
        if (-not $mf.ui) { throw "UI 插件 $src 缺少 ui 段" }
        if ($mf.kind -ne "ts") {
            throw "UI 发布暂只支持 kind=ts(Go 插件的界面随内置宿主发布): $src"
        }
        $id = $mf.id
        $dest = Join-Path $plugins $id
        if (Test-Path $dest) {
            $dm = Get-Content (Join-Path $dest "plugin.json") -Raw | ConvertFrom-Json
            if ($dm.kind -ne "ts") { throw "UI 插件 $id 与内置 Go 插件同名: $src" }
        } else {
            New-Item -ItemType Directory -Force -Path $dest | Out-Null
            Copy-Item (Join-Path $src "*") -Destination $dest -Recurse -Force
        }
        $uiRel = if ($mf.ui.dir) { $mf.ui.dir } else { "ui" }
        $uiDir = Join-Path $dest $uiRel
        if (-not (Test-Path $uiDir)) { throw "UI 插件 $id 的 ui 目录不存在: $uiDir" }
        Push-Location $adatDir
        try {
            & go run ./cmd/adat plugin build $dest -write
            if ($LASTEXITCODE -ne 0) { throw "UI 插件 $id 编译失败(exit $LASTEXITCODE)" }
            & go run ./cmd/adat plugin verify $uiDir
            if ($LASTEXITCODE -ne 0) { throw "UI 插件 $id 产物校验失败(exit $LASTEXITCODE)" }
        } finally {
            Pop-Location
        }
        if (-not $KeepUiSources) {
            # 发布包只带预编译产物:源码留在仓库里,包内出现源码会让「安装端不编译」失效。
            Get-ChildItem $uiDir -Filter "*.tsx" -File | Remove-Item -Force
            Get-ChildItem $uiDir -Filter "*.ts" -File | Remove-Item -Force
            Get-ChildItem $uiDir -Filter "*.js" -File |
                Where-Object { $_.Name -notlike "*.module.js" -and $_.Name -notlike "dep_*" } |
                Remove-Item -Force
        }
        $uiIds += $id
    }

    # 纯界面插件:与上面同一套「预编译 + 校验 + 剥源码」,只是没有后端 entry 可检查。
    # Go 插件也可能带 ui 段(mcp-client/session-stats):builtins-dump 已把清单与
    # ui/ 源码复制进包,这里同样要给它们预编译,否则桌面装载时缺 ui.manifest.json。
    $goUIIds = @()
    foreach ($d in @(Get-ChildItem $plugins -Directory)) {
        $mf = Join-Path $d.FullName "plugin.json"
        if (-not (Test-Path $mf)) { continue }
        $m = Get-Content $mf -Raw | ConvertFrom-Json
        if ($m.kind -ne "go" -or -not $m.ui) { continue }
        $goUIIds += $d.Name
    }
    foreach ($id in ($uiOnlyIds + $goUIIds)) {
        $dest = Join-Path $plugins $id
        $mf = Get-Content (Join-Path $dest "plugin.json") -Raw | ConvertFrom-Json
        $uiRel = if ($mf.ui.dir) { $mf.ui.dir } else { "ui" }
        $uiDir = Join-Path $dest $uiRel
        Push-Location $adatDir
        try {
            & go run ./cmd/adat plugin build $dest -write
            if ($LASTEXITCODE -ne 0) { throw "UI 插件 $id 编译失败(exit $LASTEXITCODE)" }
            & go run ./cmd/adat plugin verify $uiDir
            if ($LASTEXITCODE -ne 0) { throw "UI 插件 $id 产物校验失败(exit $LASTEXITCODE)" }
        } finally {
            Pop-Location
        }
        if (-not $KeepUiSources) {
            Get-ChildItem $uiDir -Filter "*.tsx" -File | Remove-Item -Force
            Get-ChildItem $uiDir -Filter "*.ts" -File | Remove-Item -Force
        }
        $uiIds += $id
    }

    # TS 插件预编译:为每个 kind=ts 插件生成 artifact.json 并回写 plugin.json 的
    # artifact 字段。启动时 loader 直接反序列化 Artifact,不再现场跑 esbuild。
    # 放在 UI 预编译之后:adat 的 -write 会重写 plugin.json,不能让它覆盖 artifact 字段。
    foreach ($id in $tsPluginDirs.Keys) {
        $dest = Join-Path $plugins $id
        $mf = Join-Path $dest "plugin.json"
        if (-not (Test-Path $mf)) { continue }
        $man = Get-Content $mf -Raw | ConvertFrom-Json
        if ($man.kind -ne "ts") { continue }
        & go run ./scripts/tools/ts-artifact -dir $dest
        if ($LASTEXITCODE -ne 0) { throw "TS 插件 $id 预编译失败(exit $LASTEXITCODE)" }
    }

    $ids = @(Get-ChildItem $plugins -Directory | Select-Object -ExpandProperty Name | Sort-Object)
    if ($ids.Count -eq 0) {
        throw "没有导出任何内置插件"
    }
    # 发布 preset 默认启用「给 agent 用的」内置插件:工具、核心、seam 与各 provider 的默认实现。
    # 只保留三类例外:互斥实现(同一服务只能有一个 provider)、审批人(默认 deny/cli 二选一)、
    # 宿主传输(rpc-* 留给需要 RPC 的宿主自己装配)。
    $agentBase = @(
        # host-modules 是 TS 插件的机制依赖(提供 host.modules 服务);
        # 第四批起 bridge 不再兜底,漏装会让所有 TS 插件运行时装配失败。
        "host-modules",
        "agent-loop", "plan", "compaction-basic", "fs-local", "llm-replay",
        "seam-fs", "seam-llm", "seam-prompts", "seam-session", "seam-tools",
        "session-jsonl", "session-memory", "session-stats", "system-prompt",
        "text-helper", "tool-helper", "schedule-helper", "img-helper"
    )
    # shell 栈只在 agent preset 里打开;workspace preset 保持无命令执行。
    $shellAllow = @(
        "seam-shell", "shell-local", "shell-guard", "seam-sandbox", "sandbox-none",
        "shell-helper", "background-helper", "git-helper"
    )
        # 插件开发工具随默认 agent preset 启用:生成/体检只动工作区文件,写入仍受 fs 策略约束;
    # Go 插件不在生成范围内(见 docs/tool-plugin-helper.md)。
    $agentAllow = $agentBase + $shellAllow + @("plugin-helper", "skill-helper", "http-helper", "seam-secrets", "secrets-env", "llm-retry", "tool-result-cap", "context-inject", "seam-subagent", "subagent-local", "subagent-helper", "mcp-client", "seam-ask", "ask-helper", "watch-policy")
    $workspaceAllow = $agentBase + @(
        "seam-workspace", "workspace-helper", "workspace-guard", "workspace-local"
    )
    $missing = @($agentAllow | Where-Object { $_ -notin $ids })
    if ($missing.Count -gt 0) {
        throw "allowlist 引用了不存在的插件: $($missing -join ', ')"
    }
    foreach ($allow in @($agentAllow, $workspaceAllow)) {
        if ("host-modules" -notin $allow) {
            throw "发布 preset allowlist 必须启用 host-modules(TS 插件依赖它提供 host.modules 服务)"
        }
    }

    $dataDir = Join-Path $pkg "data"
    New-Item -ItemType Directory -Force -Path $dataDir, $plugins | Out-Null
    # 桌面宿主的安装根:ada install -dest <pkg>/data/plugins;空目录随包发布。
    New-Item -ItemType Directory -Force -Path (Join-Path $dataDir "plugins") | Out-Null
    Copy-Item "examples/agent/replay.jsonl" (Join-Path $dataDir "agent-replay.jsonl") -Force
    Copy-Item "examples/workspace/replay.jsonl" (Join-Path $dataDir "workspace-replay.jsonl") -Force

    $workspaceDir = Join-Path $pkg "workspace"
    $docsDir = Join-Path $pkg "docs"
    New-Item -ItemType Directory -Force -Path $workspaceDir, $docsDir | Out-Null
    Copy-Item "examples/agent/workspace/a.txt" (Join-Path $workspaceDir "a.txt") -Force
    Copy-Item "examples/workspace/docs/a.txt" (Join-Path $docsDir "a.txt") -Force
    # 插件编写规范与技能:随包发给用户,模型可读 docs/,技能可 skill_list/skill_show。
    Copy-Item "docs/plugin-authoring.md" (Join-Path $docsDir "plugin-authoring.md") -Force
    Copy-Item "docs/plugin-api-reference.md" (Join-Path $docsDir "plugin-api-reference.md") -Force
    # 技能落在 .ada/skills:agent 侧的默认工作区作用域位置(旧位置 skills/ 仍兼容装载)。
    $skillsDir = Join-Path $workspaceDir ".ada/skills"
    New-Item -ItemType Directory -Force -Path $skillsDir | Out-Null
    Copy-Item "skills/*" -Destination $skillsDir -Recurse -Force

    $presetsDir = Join-Path $pkg "presets"
    New-Item -ItemType Directory -Force -Path $presetsDir | Out-Null
    $utf8 = New-Object System.Text.UTF8Encoding($false)
    $replayModels = @([ordered]@{ id = "replay"; contextWindow = 8192; maxOutput = 1024 })
    $disableAgent = @($ids | Where-Object { $_ -notin $agentAllow })
    $disableWorkspace = @($ids | Where-Object { $_ -notin $workspaceAllow })

    if ($goosValue -eq "windows") {
        # 与 shell-helper 的默认 Windows shell 及工具说明保持一致:模型按 PowerShell
        # 语法写命令;cmd.exe /C 会把这些命令当外部程序名而全部失败。shell-local 会把
        # 裸 powershell.exe 固定到 %SystemRoot% 下的系统 PowerShell,不会被 PATH 垫片劫持。
        $shellProgram = "powershell.exe"
        $shellArgs = @("-NoLogo", "-NoProfile", "-NonInteractive", "-Command")
    } else {
        $shellProgram = "/bin/sh"
        $shellArgs = @("-c")
    }
    # shell 栈的公共配置:sandbox 只在策略层生效,命令仍由用户权限执行。
    $shellPatch = [ordered]@{
        "sandbox-none" = @{ mode = "workspace-write" }
        "shell-local" = @{ workspace = "workspace"; tmp = "workspace/.ada_tmp" }
        # readonlyAgents:investigate 档案的 run_shell 只读白名单(批 R);
        # shell-guard 默认即含 investigate,这里显式写出供 preset 读者核对。
        "shell-guard" = @{ backend = "sandbox-none"; allowShell = $false; readonlyAgents = @("investigate") }
        "shell-helper" = @{ program = $shellProgram; args = $shellArgs; maxTimeoutSeconds = 120 }
        # 长命令/脚本后台执行:默认 10 分钟,最长 30 分钟;结果完成后自动注入同一会话。
        "background-helper" = @{ program = $shellProgram; args = $shellArgs; maxConcurrent = 4; defaultTimeoutSeconds = 600; maxTimeoutSeconds = 300 }
    }

    # 工具暴露策略(数据,不是代码):清单里的工具直接写进模型的 tools schema;
    # 其余工具不进 schema,由 tool-helper 以「工具索引」随请求注入,模型用
    # tool_find / tool_exec 访问(内层调用照常经过 scope/guard/approval/caps)。
    # 清单的单一事实源是 scripts/tool-expose.json(分组理由见 docs/tool-exposure.md):
    # 这里运行时读取,示例 preset 由 scripts/tools/tool-expose-gen 生成,
    # tool-helper 的隐藏集运行时从请求 tools 派生——三处都不再手写副本。
    # 名单里含只在 rpc-release 启用的 search_code/pty_*/computer_*:
    # 其余 preset 里这些名字不在注册表,被安静忽略。
    $exposeTools = @((Get-Content (Join-Path $root "scripts/tool-expose.json") -Raw | ConvertFrom-Json).expose)
    if ($exposeTools.Count -eq 0) { throw "scripts/tool-expose.json 的 expose 为空" }

    # 所有发布 agent 共用的执行纪律：工具/技能文档只解决“怎么做”，这里约束“何时停查、直接交付”。
    # 内容对请求前缀稳定，不随步骤变化，不破坏提示词缓存。
    $executionRules = @(
        '执行方式（优先直接交付）:'
        '- 先做最小必要调查：读当前任务需要的规范或目标文件后，就落盘第一版并验证；不要为常规实现扫描整仓、宿主编译产物、无关模块源码或历史会话日志，已有事实足够就停止调查。'
        '- 读文件、列目录、搜确切文本优先用 read_file/list_dir/search_files；run_shell 只用于构建、测试、运行程序或文件工具做不到的系统命令，不要拿 Get-Content/Select-String/Get-ChildItem 代替文件工具。'
        '- 报错后只修真实失败点；验证通过就结束。推导、猜宿主实现细节、重复确认同一事实不算进度。'
        '- 创建/修改插件(做个插件/加个面板/加个工具/改插件/插件不生效)先读技能「写一个插件」(skill_show name=写一个插件)再动手:文档已覆盖全流程,不要读宿主源码、不要逆查编译产物;第一步 plugin_scaffold 生成骨架只改生成物,选最接近的现成槽位或接口,编译校验通过即可交付。adat render 的 headless 环境不提供 host.* 服务，服务未注册属预期，不要据此逆查宿主源码。'
        '- 插件改完调 plugin_activate 动态装配/热重载,不用重启进程;配置类改动仍是进程级的,如实告知用户并交付；不要杀掉承载当前会话的宿主。除非任务明确要求修改宿主或打包，否则不要改宿主源码，也不要为找热重载反复读实现。'
    ) -join "`n"
    # 报告格式:结论先行+结构化小节+表格克制。桌面与移动端共用同一份输出,
    # 移动端窄屏对宽表格/长段落最敏感,故列数与单元格长度按窄屏克制,
    # 桌面端同样受益(可扫读),不做双端分叉文案。
    $reportRules = @(
        '报告格式（长输出/验证报告）:'
        '- 结论先行：第一段先给结论或结果总览，再展开细节；不要把结论埋在长过程之后。'
        '- 用 ## 小节分层（如结论/做了什么/验证/风险与待办），小节内优先短列表；标题层级不超过三级。'
        '- 表格克制：优先不超过 3 列，单元格只放短语、长说明放表外正文；列多时拆成多张小表或改列表。'
        '- 工具名、命令、路径、提交号用行内代码标注；长日志/代码放代码块，不要整段粘贴无关输出。'
        '- 验证结果写清跑了什么、结果如何、什么没验（如真机/真实账号边界），不要只写「已验证」。'
    ) -join "`n"
    $agentPatch = [ordered]@{
        # 不设调用次数/累计 Token 上限；上下文占用达到模型窗口的 80% 自动压缩，
        # 同工具连续 3 次同类失败仅在本轮熔断（下一条用户消息清零）。桌面宿主可按模型设置覆盖阈值。
        "agent-loop" = @{ model = "replay"; toolsCompact = $true; toolsExpose = $exposeTools; compactThreshold = 80; maxRepeatedFailures = 3 }
        # tool-helper:隐藏工具做成索引随请求注入(隐藏集运行时从请求 tools 派生,无需再配清单)。
        "tool-helper" = @{ autoInject = $true }
        "llm-replay" = [ordered]@{
            path = "data/agent-replay.jsonl"; models = $replayModels; defaultModel = "replay"
        }
        "fs-local" = @{ workspace = "workspace"; tmp = "workspace/.ada_tmp" }
        # 单条工具结果进会话的上限:工具结果会被之后每一轮请求重发,一次 200 KB
        # 的文件读取会把上下文撑大一个数量级,并把前缀缓存命中率一起拖下来。
        "tool-result-cap" = @{ maxBytes = 32768 }
        # 会话落盘:桌面重启后可按 sessionId 恢复历史;RPC 会把 dir 指到启动 cwd。
        "session-jsonl" = @{ dir = "workspace/.ada/sessions" }
        # http_search 的 DeepSeek key 走 seam/secrets:allow 只放这一个名字,其它 secret 仍读不到。
        "secrets-env" = @{ allow = @("DEEPSEEK_API_KEY") }
        # 技能清单随每次请求注入:新会话开局就能看到技能名与描述,细节仍按需 skill_show;
        # 注入只改请求、不写 session,所以每轮都带(与 memory autoRecall 同语义)。
        "skill-helper" = @{ autoInject = $true }
        # 把工作区的说明文件注入 system prompt;文件不存在就跳过,不需要额外配置。
        "context-inject" = @{ title = "工作区上下文"; files = @("AGENTS.md", "README.md") }
        # 供应商调用遇到可重试错误(超时/限流/5xx)时自动退避重试;
        # 这是「重试机制」的第一层,RPC/RPC 的整轮时长策略是第二层。
        "llm-retry" = @{ maxRetries = 2; baseDelayMs = 500; maxDelayMs = 4000 }
        "system-prompt" = @{
            tools = $executionRules + "`n" + $reportRules + "`n计划:
- 多步骤任务先 plan_set 建计划,每步写 acceptance,完成时 plan_update 带 evidence;大范围探索/独立审查/并行调研用 subagent 委派(explore/review;查工作区外依赖源码/module cache 用 investigate,只读 shell),不要堆在自己上下文;监听强纠正指定派 explore 时立即照指定 prompt 派,不要继续自己探索;
- 推进到某一步时用 plan_update 更新状态与结果;
- 需要复述当前计划用 plan_show。
定时任务:`n- 需要每天/每小时/每周重复执行时,用 schedule_create(cron + prompt);cron 是 5 段(分 时 日 月 周),例 0 9 * * *。`n- schedule_list 查看任务与下次触发;schedule_toggle 启停;schedule_delete 删除。`n- 任务由桌面宿主在到点时发回本工作区的会话,桌面宿主没运行时不会触发。`n工具发现:`n- 工具较多或不确定用哪个时,先 tool_find 查询;`n- 已知工具名时用 tool_exec 按名字调用,参数放在 args 对象里。`n图片:`n- 需要看图片内容或提取图中文字时用 image_read(大图先用 maxEdge 缩小,照片可转 jpeg);`n- 查图片格式/尺寸/透明通道用 image_info;`n- 裁剪、旋转、翻转、缩放或转 png/jpeg 用 image_edit,结果写入新文件。`n插件开发(规范v3):`n- 创建/修改插件(创建插件/做个插件/写个插件/加个面板/加个卡片/加个工具/写个工具/给机器人加功能/改插件/插件不生效/面板不出现)先读技能「写一个插件」再动手:文档已覆盖全流程,不要读宿主源码;第一步必须调 plugin_scaffold 生成骨架(选 shape=tool/fullstack/ui/assets 与 level 等级落点,默认 private 机器人家目录),只改生成物;`n- 禁止手写目录/plugin.json/源码新建插件,尤其禁止建到工作区根 plugins/<id>/ 等非扫描层(重启也看不到;项目级正确路径是 .ada/plugins/<id>,也要经 level=workspace 生成);`n- 生成即可装配、不用改 preset;生成/改完调 plugin_activate(dir=<生成目录>)动态装配,工具下一轮对话可见,不用重启;返回 pending_consent 时把权限面告诉用户,等桌面插件列表同意后再调一次,不要自己批准;带面板的面板由桌面收到激活通知后自动重扫出现;`n- 查看/体检已有插件用 plugin_list / plugin_show,规范细节调 plugin_guide 或读技能「写一个插件」;若旧会话技能与工具摘要不一致以工具为准,建议新开会话;`n- 只生成 TS;Go 插件必须编译进宿主。`n联网:`n- 抓取网页用 http_request(默认把 HTML 清洗成正文,需要原文时传 clean:false);`n- 搜索网页用 http_search(DeepSeek 需 key,无 key 自动用 DuckDuckGo)。`n技能:`n- 当前技能清单会随请求自动注入;需要步骤细节时用 skill_show 读正文(可带 file 读附带文件);`n- 清单里没有的技能用 skill_list 查;`n- 新建技能用 skill_scaffold。"
        }
        "subagent-local" = @{ maxDepth = 1; maxConcurrent = 4 }
        "subagent-helper" = [ordered]@{
            defaultAgent = "explore"
            maxTimeoutSeconds = 300
            agents = [ordered]@{
                explore = [ordered]@{
                    description = "只读探索:搜索与读文件,不改任何东西"
                    prompt = "你是只读探索子代理。只回报发现、位置与不确定点;不要修改文件,不要执行命令。"
                    timeoutSeconds = 180
                    maxSteps = 16
                    tools = @{ allow = @("read_file", "search_files", "search_code", "list_dir") }
                }
                review = [ordered]@{
                    description = "独立审查:只读核对改动/方案,按严重度报问题与证据,不改任何东西"
                    prompt = "你是独立审查子代理。只读核对交办的改动或方案:逐条给出问题、严重度、证据位置与建议;没问题就明说。不要修改文件,不要执行命令,不要替交付方圆场。"
                    timeoutSeconds = 180
                    maxSteps = 16
                    tools = @{ allow = @("read_file", "search_files", "search_code", "list_dir") }
                }
                # investigate:查工作区外依赖源码(module cache/框架源码)专用。
                # run_shell 受 shell-guard readonlyAgents 只读白名单约束:
                # 只许 ls/cat/grep/rg/find、go env/list/doc、git 只读子命令、
                # PowerShell 只读 cmdlet;重定向/构建/写命令被 Guard 拒绝。
                investigate = [ordered]@{
                    description = "只读调查:可查工作区外依赖源码(module cache 等),shell 只读白名单约束,不改任何东西"
                    prompt = "你是只读调查子代理。只回报发现、位置与不确定点;不要修改文件。run_shell 只许只读命令(ls/cat/head/grep/rg/find、go env GOMODCACHE、go list/doc、git log/show/diff、Get-Content/Select-String/Get-ChildItem),查依赖源码先 go env GOMODCACHE 定位再 grep/cat;写命令/重定向/构建会被拒绝,被拒就换只读形态,不要重试写形态。需要改动时回报父代理。"
                    timeoutSeconds = 180
                    maxSteps = 16
                    tools = @{ allow = @("read_file", "search_files", "search_code", "list_dir", "run_shell") }
                }
            }
        }
    }
    foreach ($k in $shellPatch.Keys) { $agentPatch[$k] = $shellPatch[$k] }

    $agentPreset = [ordered]@{
        name = "agent-release"
        plugins = @("../plugins")
        disable = $disableAgent
        patch = $agentPatch
    }
    $workspacePreset = [ordered]@{
        name = "workspace-release"
        plugins = @("../plugins")
        disable = $disableWorkspace
        patch = [ordered]@{
            "agent-loop" = @{ model = "replay"; toolsCompact = $true; toolsExpose = $exposeTools; compactThreshold = 80; maxRepeatedFailures = 3 }
            "tool-helper" = @{ autoInject = $true }
            "llm-replay" = [ordered]@{
                path = "data/workspace-replay.jsonl"; models = $replayModels; defaultModel = "replay"
            }
            "fs-local" = @{ workspace = ""; tmp = "workspace/.ada_tmp" }
            "session-jsonl" = @{ dir = "workspace/.ada/sessions" }
            "system-prompt" = @{
                tools = "计划:
- 多步骤任务先 plan_set 建计划,每步写 acceptance,完成时 plan_update 带 evidence;大范围探索/独立审查/并行调研用 subagent 委派(explore/review;查工作区外依赖源码/module cache 用 investigate,只读 shell),不要堆在自己上下文;监听强纠正指定派 explore 时立即照指定 prompt 派,不要继续自己探索;
- 推进到某一步时用 plan_update 更新状态与结果;
- 需要复述当前计划用 plan_show。
定时任务:`n- 需要每天/每小时/每周重复执行时,用 schedule_create(cron + prompt);cron 是 5 段(分 时 日 月 周),例 0 9 * * *。`n- schedule_list 查看任务与下次触发;schedule_toggle 启停;schedule_delete 删除。`n- 任务由桌面宿主在到点时发回本工作区的会话,桌面宿主没运行时不会触发。`n工具发现:`n- 工具较多或不确定用哪个时,先 tool_find 查询;`n- 已知工具名时用 tool_exec 按名字调用,参数放在 args 对象里。" + "`n" + $reportRules
            }
            "workspace-local" = [ordered]@{
                active = "repo"
                workspaces = @(
                    [ordered]@{ id = "repo"; name = "示例工作区"; root = "workspace"; ignore = @(".git", "bin", "dist") },
                    [ordered]@{ id = "docs"; name = "只读文档"; root = "docs"; readOnly = $true }
                )
            }
            # 临时文件只能走 /tmp（映射到 .ada_tmp）；直接写工作区里的临时目录同样拒绝。
            # 旧 .ada-tmp 也拒绝，避免仍写到已经废弃的临时目录名。
            "workspace-guard" = @{ denyWrite = @(".git", ".ada_tmp", ".ada-tmp"); denyExec = @(".git") }
        }
    }
    [System.IO.File]::WriteAllText((Join-Path $presetsDir "agent-release.preset.json"),
        (($agentPreset | ConvertTo-Json -Depth 10) + "`n"), $utf8)
    # http-release:与 agent-release 同构,只把 http-helper 从 disable 里去掉。
    # 单独一份 preset 而不是改默认值:启用它等于允许模型对外发请求,是显式选择。
    $httpPreset = [ordered]@{
        name = "agent-release-http"
        plugins = @("../plugins")
        disable = @($disableAgent | Where-Object { $_ -ne "http-helper" })
        patch = $agentPatch
    }
    [System.IO.File]::WriteAllText((Join-Path $presetsDir "agent-release-http.preset.json"),
        (($httpPreset | ConvertTo-Json -Depth 10) + "`n"), $utf8)
    [System.IO.File]::WriteAllText((Join-Path $presetsDir "workspace-release.preset.json"),
        (($workspacePreset | ConvertTo-Json -Depth 10) + "`n"), $utf8)
    # rpc-release:在 agent-release 基础上额外启用 agent-control / seam-host / seam-approval,
    # 让 `ada rpc` 的控制层(control 服务 / 编辑器能力 / 审批路由)可用;否则报"没有 control 服务"。
    $rpcAllow = $agentAllow + @(
        "agent-control", "seam-host", "seam-approval", "bot-helper", "bus-helper", "bot-task-helper",
        # PTY 控制台工具走桌面 terminal 扩展，与右侧可见控制台共用会话。
        "pty-console",
        # 记忆是宿主能力(host.memory.*):只在有桌面宿主的 preset 里启用。
        "memory-helper",
        # 代码索引同样是宿主能力(host.index.*):search_code 工具与写后
        # index.touch 通知成对启用;headless preset 里没有宿主索引,
        # 工具只会明确失败,故不进 agent/workspace 名单。
        "index-helper", "fs-index-touch",
        # computer_use 独立进程：screenshot/鼠标/键盘/UIA/后台窗口/脚本。
        "computer-use"
    )
    $missingRPC = @($rpcAllow | Where-Object { $_ -notin $ids })
    if ($missingRPC.Count -gt 0) {
        throw "rpc allowlist 引用了不存在的插件: $($missingRPC -join ', ')"
    }
    # 机器人协作的用法只写进 rpc preset:bot-helper 只在桌面宿主这条线启用,
    # agent-release 没有这些工具,写进共享 prompt 会让模型去找不存在的工具。
    $rpcPatch = [ordered]@{}
    foreach ($key in $agentPatch.Keys) { $rpcPatch[$key] = $agentPatch[$key] }
    $rpcSystemPrompt = [ordered]@{}
    foreach ($key in $agentPatch["system-prompt"].Keys) {
        $rpcSystemPrompt[$key] = $agentPatch["system-prompt"][$key]
    }
    $rpcSystemPrompt.tools = "代码检索:`n- 找定义、相关实现或调用点先用 search_code(当前工作区的代码索引,只覆盖工作区、不含宿主源码);字面精确匹配用 search_files;`n- search_code 报索引不可用时回退 search_files,不要反复重试索引。`n长期记忆:`n- 用户要求记住事实/偏好时调用 memory_write;`n- 回答涉及既往信息时先 memory_search 再引用;`n- 用户要求忘记时调用 memory_forget。`n" + $rpcSystemPrompt.tools + "`n屏幕:`n- 用户问「屏幕上是什么」或需要看界面时,先 computer_displays 选屏,再 computer_screenshot;首次会请求授权(完全权限档除外)。`n- 小字看不清时用 region 只截关心的区域(物理像素,原点在所选显示器左上角),局部不会被缩小。`n机器人协作:`n- 需要分工或让另一个机器人接手时,可用 bot_add 新建机器人:名字唯一、权限不能高于自己、工作目录默认同当前机器人(要换目录需传绝对路径),新机器人会立即启动;机器人总数上限 20。`n- 用 bot_list 查看工作台上的机器人,bot_send 以当前身份发消息(不等待回复),bot_read 查看对方最近的回复。`n- 需要调整已有机器人的名字/介绍/提示词/权限/工作目录/模型时用 bot_update:只改传出的字段,权限不能高于自己,改自己的工作目录/权限/模型会被拒绝。`n- 交接任务后不必原地等待:bot_send 传 await:true,目标完成/失败/被停止时宿主会把结果送回你的会话并唤醒你;需要立刻叫醒对方时用 bot_wake。`n- 你的会话若显示「等待唤醒」,说明还有机器人没完成;收到「已完成/没有完成/等待唤醒超时」消息后再继续。`n消息总线:`n- 需要广播事件或订阅别人的事件时用 bus_publish / bus_subscribe / bus_list;主题、模式与限制见 bus_guide。默认 pull:消息在下一次模型请求末尾出现,不额外开一轮;要立刻处理才用 auto(有频率上限)。不要发布 sys/*、不要订阅别人的 bot/<id>/inbox;订阅有数量上限,发布有频率上限。`n- 给另一个机器人发消息优先用 bus_send(兼容 bot_send);await:true 时对方完成后会唤醒你。"
    $rpcSystemPrompt.tools = "交互式 PTY:`n- 需要真实交互终端(REPL、连续输入或全屏程序)时才用 pty_open;它会在当前会话绑定的工作区新建一个 PTY 会话并返回 id。pty_list 看全部会话；pty_write {id,text} 发送文本(默认自动回车;中断 Ctrl+C 用 enter:false，text 传 U+0003)，pty_read {id,waitMs} 只返回该会话上次读取后的新输出，pty_resize {id,cols,rows} 调大小，pty_close {id} 只关这一个。多会话并行时每次都带对 id；普通构建/测试/文件读写优先 run_shell/read_file，不要把每条命令都放进 PTY。`n" + $rpcSystemPrompt.tools
    $rpcPatch["system-prompt"] = $rpcSystemPrompt
    # 记忆是宿主能力:只在有桌面宿主的 rpc preset 里打开自动召回。
    $rpcPatch["memory-helper"] = @{ autoRecall = $true }
    # 截屏授权走宿主审批链(host.computer.* 调用点),不再有 computer-guard 插件配置。
    $rpcPreset = [ordered]@{
        name = "rpc-release"
        plugins = @("../plugins")
        disable = @($ids | Where-Object { $_ -notin $rpcAllow })
        patch = $rpcPatch
    }
    [System.IO.File]::WriteAllText((Join-Path $presetsDir "rpc-release.preset.json"),
        (($rpcPreset | ConvertTo-Json -Depth 10) + "`n"), $utf8)

    if ($LLMEndpoint -and $LLMModel) {
        $realAllow = @($agentAllow | Where-Object { $_ -ne "llm-replay" }) + @("llm-openai", "retrospect")
        $disableReal = @($ids | Where-Object { $_ -notin $realAllow })
        # 真实 preset = agent 默认配置去掉回放、换成 openai;从 agentPatch 复制而不是重写,
        # 否则 subagent-helper 的 agents、memory/skill/context-inject 等配置会漏掉,
        # 装配期就会因为「agents 不能为空」这类默认值缺失而失败。
        $realPatch = [ordered]@{}
        foreach ($key in $agentPatch.Keys) { $realPatch[$key] = $agentPatch[$key] }
        $realPatch.Remove("llm-replay")
        $realPatch["agent-loop"] = @{ model = $LLMModel; toolsCompact = $true; toolsExpose = $exposeTools; compactThreshold = 80; maxRepeatedFailures = 3 }
        $realPatch["llm-openai"] = @{ endpoint = $LLMEndpoint; model = $LLMModel; apiKeyEnv = "ADA_LLM_API_KEY"; maxTokens = 512 }
        # 会话回顾只在真实模型上默认开启:回放 preset 的演示脚本是定长响应,
        # 回顾多出来的那次模型调用会把演示打乱;默认值留在插件里,这里是显式选择。
        $realPatch["retrospect"] = @{ enabled = $true; minChars = 200; maxMemories = 3; timeoutMs = 60000 }
        foreach ($k in $shellPatch.Keys) { $realPatch[$k] = $shellPatch[$k] }
        $realPreset = [ordered]@{
            name = "agent-real-release"
            plugins = @("../plugins")
            disable = $disableReal
            patch = $realPatch
        }
        [System.IO.File]::WriteAllText((Join-Path $presetsDir "agent-real-release.preset.json"),
            (($realPreset | ConvertTo-Json -Depth 10) + "`n"), $utf8)
    }

    $binNames = @(Get-ChildItem $binDir -File | Select-Object -ExpandProperty Name)
    $chatSection = if ($IncludeChat) {
        @"

桌面宿主 ada_chat$ext 已随包发布:
  在「设置 → Agent」里把 Agent 路径指向 bin/ada$ext,
  Agent preset 指向 presets/rpc-release.preset.json;
  也可先用环境变量启动:
    `$env:ADA_BOT_RUNTIME = "<包根>/bin/ada$ext"
    `$env:ADA_GO_AGENT_PRESET = "<包根>/presets/rpc-release.preset.json"
    bin/ada_chat$ext
  机器人进程的 cwd 是所选工作目录,preset 里的相对路径按包根解析(.ada-base)。
"@
    } else { "" }
    $readme = @"
Ada 发布包 $pkgName

在包根目录运行(不要回退到源码目录):
  bin/ada$ext plan  --preset presets/agent-release.preset.json
  bin/ada$ext agent --preset presets/agent-release.preset.json -message "读取 a.txt 并总结"
  bin/ada$ext agent --preset presets/workspace-release.preset.json --workspace docs -message "查询工作区并读取 a.txt"

plugins/ 的 Go 清单由编译进二进制的 builtins 自动导出,与源码手写清单无关;
TS 插件(text-helper / shell-helper / 示例脚本插件)随包复制源码,启用时现场编译;
presets/ 只引用 ../plugins、workspace/ 与 data/,不包含开发目录路径。
真实端点可用 LLMEndpoint/LLMModel 参数生成 agent-real-release.preset.json。

环境变量:把 .env.example 复制为 .env 填写(API key 等),启动时补进环境;
真实环境变量优先,文件内容不写日志。从包根运行 ada(含 ada rpc)时读当前目录的 .env。
写法见源码仓库 docs/env-file.md。
$chatSection
"@
    [System.IO.File]::WriteAllText((Join-Path $pkg "README.txt"), ($readme.TrimEnd() + "`n"), $utf8)
    $envExample = @"
# 复制为 .env 后按需填写;真实环境变量优先于本文件。语法见源码仓库 docs/env-file.md。
# ——— 模型(OpenAI 兼容端点)———
# ADA_LLM_API_KEY=sk-...
# ADA_LLM_ENDPOINT=https://api.deepseek.com
# ADA_LLM_MODEL=deepseek-chat
# ——— http_search 的 DeepSeek 网页搜索(需在 preset 里启用 seam-secrets + secrets-env)———
# ADA_SECRET_DEEPSEEK_API_KEY=sk-...
"@
    [System.IO.File]::WriteAllText((Join-Path $pkg ".env.example"), ($envExample.TrimEnd() + "`n"), $utf8)

    $meta = [ordered]@{
        name = $pkgName; version = $ver; commit = $commit
        goos = $goosValue; goarch = $goarchValue
        plugins = $ids; binaries = $binNames
    }
    [System.IO.File]::WriteAllText((Join-Path $pkg "package.json"),
        (($meta | ConvertTo-Json -Depth 6) + "`n"), $utf8)

    # 同平台时用打包后的二进制自检,确保 preset 不依赖开发目录。
    if ($goosValue -eq $hostGOOS -and $goarchValue -eq $hostGOARCH) {
        $ada = Join-Path $binDir ("ada" + $ext)
        Push-Location $pkg
        try {
            foreach ($name in @("agent-release.preset.json", "agent-release-http.preset.json", "workspace-release.preset.json", "rpc-release.preset.json")) {
                & $ada plan --preset (Join-Path "presets" $name) | Out-Null
                if ($LASTEXITCODE -ne 0) {
                    throw "包内 plan 自检失败: $name"
                }
            }
            # UI 插件:后端编译 + UI 产物摘要各自校验(未签名也能校验完整性)。
            foreach ($id in $uiIds) {
                & $ada verify (Join-Path "plugins" $id) | Out-Null
                if ($LASTEXITCODE -ne 0) {
                    throw "包内 UI 插件校验失败: $id"
                }
            }
            # 整目录自检:清单扫描 + 计划 + TS 现场编译。复制进包的示例脚本插件
            # 只有在这一步才会真正经过 esbuild,能发现漏拷源码或 entry 写错。
            # UI 插件在 plugins/ 里会让 `ada check` 的「计划」不可执行(纯 UI 插件
            # 不进 agent preset),install 也会拒绝 go+ui。它们随包发布是给桌面宿主用的,
            # 不是 agent 插件,所以自检前先移出目录,单独用 verify 校验产物。
            # 覆盖三类:ts+ui、kind:"ui"、go+ui —— 判据是「有 ui 段」。
            $staged = @()
            $stageRoot = Join-Path $pkg ".ui-staging"
            New-Item -ItemType Directory -Force -Path $stageRoot | Out-Null
            foreach ($d in @(Get-ChildItem "plugins" -Directory)) {
                $mf = Join-Path $d.FullName "plugin.json"
                if (-not (Test-Path $mf)) { continue }
                $m = Get-Content $mf -Raw | ConvertFrom-Json
                if (-not $m.ui) { continue }
                $from = Join-Path "plugins" $d.Name
                $to = Join-Path $stageRoot $d.Name
                Move-Item -LiteralPath $from -Destination $to -Force
                $staged += [pscustomobject]@{ From = $from; To = $to }
            }
            try {
                & $ada check plugins | Out-Null
                if ($LASTEXITCODE -ne 0) {
                    throw "包内 check 自检失败: plugins/"
                }
            } finally {
                foreach ($s in $staged) {
                    Move-Item -LiteralPath $s.To -Destination $s.From -Force
                }
                if (Test-Path $stageRoot) {
                    Remove-Item -LiteralPath $stageRoot -Recurse -Force
                }
            }
        } finally {
            Pop-Location
        }
        Write-Host "包内自检通过"
    } else {
        Write-Host "交叉编译目标,跳过包内运行自检"
    }

    $zip = Join-Path $outRoot ($pkgName + ".zip")
    if ($NoZip) {
        if (Test-Path $zip) { Remove-Item -LiteralPath $zip -Force }
    } else {
        if (Test-Path $zip) { Remove-Item -LiteralPath $zip -Force }
        Compress-Archive -Path $pkg -DestinationPath $zip -Force
        Write-Host "打包完成: $zip"
    }
    Write-Host "发布目录: $pkg"
}
finally {
    Pop-Location
}
