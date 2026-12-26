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
            $ptyLd = "-s -w -X github.com/egoist/mygo.production=1 -X main.Commit=$commit -X main.BuildTime=$buildTime"
            $sidecarLd = $ptyLd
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
    $presetArgs = @("-NoProfile", "-ExecutionPolicy", "Bypass", "-File",
        (Join-Path $root "scripts/presets.ps1"), "-PluginsDir", $plugins,
        "-OutDir", $presetsDir, "-GOOS", $goosValue)
    if ($LLMEndpoint -and $LLMModel) {
        $presetArgs += @("-LLMEndpoint", $LLMEndpoint, "-LLMModel", $LLMModel)
    }
    & $shell @presetArgs
    if ($LASTEXITCODE -ne 0) {
        throw "生成 presets 失败(exit $LASTEXITCODE)"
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
