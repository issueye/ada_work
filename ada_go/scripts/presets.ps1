# 由 package.ps1 与 ada_pack 共用的发布 preset 生成器（单一事实源）。
# 只生成 presets/*.preset.json，不编译二进制、不改动其它目录。
param(
    [Parameter(Mandatory=$true)][string]$OutDir,
    [Parameter(Mandatory=$true)][string]$PluginsDir,
    [string]$BuiltinsDir = "",
    [string]$GOOS = "windows",
    [string]$LLMEndpoint = "",
    [string]$LLMModel = ""
)

$ErrorActionPreference = "Stop"
# Windows PowerShell 5.1 默认按 ANSI 解码无 BOM 的 UTF-8，含中文的 preset 会乱码。
$PSDefaultParameterValues['Get-Content:Encoding'] = 'UTF8'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$root = Split-Path -Parent $PSScriptRoot
$presetsDir = $OutDir
$goosValue = $GOOS
$utf8 = New-Object System.Text.UTF8Encoding($false)
New-Item -ItemType Directory -Force -Path $presetsDir | Out-Null

$plugins = $PluginsDir
$ids = @(Get-ChildItem $plugins -Directory | Select-Object -ExpandProperty Name)
if ($BuiltinsDir -and (Test-Path $BuiltinsDir)) {
    $ids += @(Get-ChildItem $BuiltinsDir -Directory | Select-Object -ExpandProperty Name)
}
# TS 插件不在 builtins-dump 范围内；ada_pack 的 plugins/ 只平铺 UI 插件，
# 因此按 package.ps1 同一口径从源码 plugins/ 补扫 kind=ts 的插件 ID。
$sourcePlugins = Join-Path $root "plugins"
foreach ($mf in @(Get-ChildItem $sourcePlugins -Recurse -Filter "plugin.json" -File)) {
    $manifest = Get-Content $mf.FullName -Raw | ConvertFrom-Json
    if ($manifest.kind -eq "ts") {
        $ids += Split-Path -Leaf $mf.DirectoryName
    }
}
$ids = @($ids | Sort-Object -Unique)
if ($ids.Count -eq 0) { throw "没有发现任何插件目录: $plugins" }
    # 发布 preset 默认启用「给 agent 用的」内置插件:工具、核心、seam 与各 provider 的默认实现。
    # 只保留三类例外:互斥实现(同一服务只能有一个 provider)、审批人(默认 deny/cli 二选一)、
    # 宿主传输(rpc-* 留给需要 RPC 的宿主自己装配)。
    $agentBase = @(
        # host-modules 是 TS 插件的机制依赖(提供 host.modules 服务);
        # 第四批起 bridge 不再兜底,漏装会让所有 TS 插件运行时装配失败。
        "host-modules",
        "agent-loop", "tool-exposure", "plan", "compaction-basic", "fs-local", "llm-replay",
        "seam-fs", "seam-llm", "seam-prompts", "seam-session", "seam-tools",
        "session-jsonl", "session-memory", "session-stats", "system-prompt",
        "text-helper", "tool-helper", "schedule-helper", "img-helper",
        # 回合完成核对小结:抽离前是 agent-loop 内置、所有 preset 都有;
        # 放 agentBase 恢复 agent/workspace/http/real/rpc 全线等价
        # (无必需服务 inject,agent 线收尾的空正文【未完成】兜底仍在
        # 循环内,小结只纯追加不冲突)。robot-dispatch/robot-tool-face
        # 依赖机器人模式投影,只进 rpcAllow,不在此列。
        "completion-audit"
    )
    # shell 栈只在 agent preset 里打开;workspace preset 保持无命令执行。
    $shellAllow = @(
        "seam-shell", "shell-local", "shell-guard", "seam-sandbox", "sandbox-none",
        "shell-helper", "background-helper", "git-helper"
    )
        # 插件开发工具随默认 agent preset 启用:生成/体检只动工作区文件,写入仍受 fs 策略约束;
    # Go 插件不在生成范围内(见 docs/tool-plugin-helper.md)。
    $agentAllow = $agentBase + $shellAllow + @("plugin-helper", "skill-helper", "http-helper", "seam-secrets", "secrets-env", "llm-retry", "tool-result-cap", "context-inject", "seam-subagent", "subagent-local", "subagent-helper", "mcp-client", "seam-ask", "ask-helper", "reasoning-budget")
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
        "background-helper" = @{ program = $shellProgram; args = $shellArgs; maxConcurrent = 4; defaultTimeoutSeconds = 600; maxTimeoutSeconds = 1860 }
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
        '- 创建/修改插件(做个插件/加个面板/加个工具/改插件/插件不生效)先读技能「写一个插件」(skill_show name=写一个插件)再动手:文档已覆盖全流程,不要读宿主源码、不要逆查编译产物;第一步 plugin_scaffold 生成骨架只改生成物,选最接近的现成槽位或接口,编译校验通过即可交付。ada check 是静态校验不挂桌面宿主，host.* 只核对 ui.capabilities 声明，不要据此逆查宿主源码。'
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
        "agent-loop" = @{ model = "replay"; compactThreshold = 80; maxRepeatedFailures = 3 }
        # 工具暴露裁剪(下沉批D policy/tool-exposure,原 agent-loop 配置):全线启用保等价。
        "tool-exposure" = @{ toolsCompact = $true; toolsExpose = $exposeTools }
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
        # 识别工作区根 AGENTS.md 与 README 注入 system prompt;文件不存在就跳过。
        # 子目录 AGENTS.md 默认不自动发现(discoverAgents="root"),需要层级发现时改 "nested"。
        "context-inject" = @{ title = "工作区上下文"; files = @("AGENTS.md", "README.md"); discoverAgents = "root" }
        # 供应商调用遇到可重试错误(超时/限流/5xx)时自动退避重试;
        # 这是「重试机制」的第一层,RPC/RPC 的整轮时长策略是第二层。
        "llm-retry" = @{ maxRetries = 2; baseDelayMs = 500; maxDelayMs = 4000 }
        "system-prompt" = @{
            tools = $executionRules + "`n" + $reportRules + "`n计划:
- 多步骤任务先 plan_set 建计划,每步写 acceptance,完成时 plan_update 带 evidence;大范围探索/独立审查/并行调研用 subagent 委派(explore/review 只读;克隆/改文件/生成产物等写任务用 execute 可写档案,executor 是 role 不是档案名;查工作区外依赖源码/module cache 用 investigate,只读 shell),不要堆在自己上下文;监听强纠正指定派 explore 时立即照指定 prompt 派,不要继续自己探索;
- 推进到某一步时用 plan_update 更新状态与结果;
- 需要复述当前计划用 plan_show。
定时任务:`n- 需要每天/每小时/每周重复执行时,用 schedule_create(cron + prompt);cron 是 5 段(分 时 日 月 周),例 0 9 * * *。`n- schedule_list 查看任务与下次触发;schedule_toggle 启停;schedule_delete 删除。`n- 任务由桌面宿主在到点时发回本工作区的会话,桌面宿主没运行时不会触发。`n工具发现:`n- 工具较多或不确定用哪个时,先 tool_find 查询;`n- 已知工具名时用 tool_exec 按名字调用,参数放在 args 对象里。`n图片:`n- 需要看图片内容或提取图中文字时用 image_read(大图先用 maxEdge 缩小,照片可转 jpeg);`n- 查图片格式/尺寸/透明通道用 image_info;`n- 裁剪、旋转、翻转、缩放或转 png/jpeg 用 image_edit,结果写入新文件。`n插件开发(规范v3):`n- 创建/修改插件(创建插件/做个插件/写个插件/加个面板/加个卡片/加个工具/写个工具/给机器人加功能/改插件/插件不生效/面板不出现)先读技能「写一个插件」再动手:文档已覆盖全流程,不要读宿主源码;第一步必须调 plugin_scaffold 生成骨架(选 shape=tool/fullstack/ui/assets 与 level 等级落点,默认 private 机器人家目录),只改生成物;`n- 禁止手写目录/plugin.json/源码新建插件,尤其禁止建到工作区根 plugins/<id>/ 等非扫描层(重启也看不到;项目级正确路径是 .ada/plugins/<id>,也要经 level=workspace 生成);`n- 生成即可装配、不用改 preset;生成/改完调 plugin_activate(dir=<生成目录>)动态装配,工具下一轮对话可见,不用重启;返回 pending_consent 时把权限面告诉用户,等桌面插件列表同意后再调一次,不要自己批准;带面板的面板由桌面收到激活通知后自动重扫出现;`n- 查看/体检已有插件用 plugin_list / plugin_show,规范细节调 plugin_guide 或读技能「写一个插件」;若旧会话技能与工具摘要不一致以工具为准,建议新开会话;`n- 只生成 TS;Go 插件必须编译进宿主。`n联网:`n- 抓取网页用 http_request(默认把 HTML 清洗成正文,需要原文时传 clean:false);`n- 搜索网页用 http_search(DeepSeek 需 key,无 key 自动用 DuckDuckGo)。`n技能:`n- 当前技能清单会随请求自动注入;需要步骤细节时用 skill_show 读正文(可带 file 读附带文件);`n- 清单里没有的技能用 skill_list 查;`n- 新建技能用 skill_scaffold。"
        }
        "subagent-local" = @{ maxDepth = 1; maxConcurrent = 4 }
        "subagent-helper" = [ordered]@{
            defaultAgent = "explore"
            maxTimeoutSeconds = 1860
            agents = [ordered]@{
                explore = [ordered]@{
                    description = "只读探索:搜索与读文件,不改任何东西"
                    prompt = "你是只读探索子代理。只回报发现、位置与不确定点;不要修改文件,不要执行命令。"
                    timeoutSeconds = 1800
                    maxSteps = 120
                    tools = @{ allow = @("read_file", "search_files", "search_code", "list_dir") }
                }
                review = [ordered]@{
                    description = "独立审查:只读核对改动/方案,按严重度报问题与证据,不改任何东西"
                    prompt = "你是独立审查子代理。只读核对交办的改动或方案:逐条给出问题、严重度、证据位置与建议;没问题就明说。不要修改文件,不要执行命令,不要替交付方圆场。"
                    timeoutSeconds = 1800
                    maxSteps = 120
                    tools = @{ allow = @("read_file", "search_files", "search_code", "list_dir") }
                }
                # execute:可写执行档案(派发修复批1)。主轮只管派发,
                # 克隆/改文件/生成产物/跑验证必须有可写子代理接,
                # 否则只能派只读档案空跑再逼主轮接管。工具面与父
                # 会话求交,审批/权限档仍由宿主策略决定,不放宽。
                execute = [ordered]@{
                    description = "可写执行:克隆/改文件/生成产物/跑构建测试并汇报证据"
                    prompt = "你是可写执行子代理。第一步先给出计划和方向(目标理解、步骤、方向与风险;多步任务先 plan_set)再执行。只做交办范围内的改动,写集不越界;完成前跑相关构建/测试并把命令与结果写进汇报;做不到明示未完成与原因,不要用过程流水账代替产出。"
                    timeoutSeconds = 1800
                    maxSteps = 120
                    tools = @{ allow = @("read_file", "write_file", "edit_file", "list_dir", "search_files", "search_code", "run_shell", "plan_set", "plan_update", "plan_show", "skill_list", "skill_show") }
                }
                # investigate:查工作区外依赖源码(module cache/框架源码)专用。
                # run_shell 受 shell-guard readonlyAgents 只读白名单约束:
                # 只许 ls/cat/grep/rg/find、go env/list/doc、git 只读子命令、
                # PowerShell 只读 cmdlet;重定向/构建/写命令被 Guard 拒绝。
                investigate = [ordered]@{
                    description = "只读调查:可查工作区外依赖源码(module cache 等),shell 只读白名单约束,不改任何东西"
                    prompt = "你是只读调查子代理。只回报发现、位置与不确定点;不要修改文件。run_shell 只许只读命令(ls/cat/head/grep/rg/find、go env GOMODCACHE、go list/doc、git log/show/diff、Get-Content/Select-String/Get-ChildItem),查依赖源码先 go env GOMODCACHE 定位再 grep/cat;写命令/重定向/构建会被拒绝,被拒就换只读形态,不要重试写形态。需要改动时回报父代理。"
                    timeoutSeconds = 1800
                    maxSteps = 120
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
            "agent-loop" = @{ model = "replay"; compactThreshold = 80; maxRepeatedFailures = 3 }
            "tool-exposure" = @{ toolsCompact = $true; toolsExpose = $exposeTools }
            "tool-helper" = @{ autoInject = $true }
            "llm-replay" = [ordered]@{
                path = "data/workspace-replay.jsonl"; models = $replayModels; defaultModel = "replay"
            }
            "fs-local" = @{ workspace = ""; tmp = "workspace/.ada_tmp" }
            "session-jsonl" = @{ dir = "workspace/.ada/sessions" }
            "system-prompt" = @{
                tools = "计划:
- 多步骤任务先 plan_set 建计划,每步写 acceptance,完成时 plan_update 带 evidence;大范围探索/独立审查/并行调研用 subagent 委派(explore/review 只读;克隆/改文件/生成产物等写任务用 execute 可写档案,executor 是 role 不是档案名;查工作区外依赖源码/module cache 用 investigate,只读 shell),不要堆在自己上下文;监听强纠正指定派 explore 时立即照指定 prompt 派,不要继续自己探索;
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
        # A2UI 声明式界面走桌面 a2ui 扩展渲染,无桌面宿主时工具明示拒绝,只进 rpc 线。
        "a2ui-helper",
        # PTY 控制台工具走桌面 terminal 扩展，与右侧可见控制台共用会话。
        "pty-console",
        # 记忆是宿主能力(host.memory.*):只在有桌面宿主的 preset 里启用。
        "memory-helper",
        # 代码索引同样是宿主能力(host.index.*):search_code 工具与写后
        # index.touch 通知成对启用;headless preset 里没有宿主索引,
        # 工具只会明确失败,故不进 agent/workspace 名单。
        "index-helper", "fs-index-touch",
        # computer_use 独立进程：screenshot/鼠标/键盘/UIA/后台窗口/脚本。
        "computer-use",
        # 机器人主轮快速派发纪律与转后台软闸(agent 层统一覆盖桌面/网关轮次,依赖 session.prompt 声明的 execMode)。
        "robot-dispatch",
        # 机器人主轮默认工具面收窄与 declare_short_task 展开(从 core/agent-loop 抽离的独立策略插件)。
        "robot-tool-face",
        # 工具纪律按模式分流注入(原角色模板烘焙 Instruction,下沉批A3);
        # 只进 rpc 线:headless agent/workspace 线此前无此纪律,不扩大。
        "tool-discipline",
        # 单轮预算分档软反馈(原宿主 cost.go,下沉批B);只进 rpc 线:
        # 预算配置来自桌面机器人 Meta/env,headless 此前无此口径不扩大
        # (手动 enable + preset turnTokenBudget 配置仍可启用)。
        "turn-budget",
        # 验证闭环发现+说明(原宿主 preamble 验证段,下沉批C);只进 rpc 线:
        # 带契约的机器人主轮才注入,headless 此前无此段不扩大。
        "validation-guide"
        # completion-audit 已在 agentBase 全线启用,不在此重复。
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
    # 机器人主轮快速派发纪律与转后台软闸:显式写出默认值供 preset 读者核对。
    $rpcPatch["robot-dispatch"] = @{ stepThreshold = 3; timeThresholdSeconds = 20; maxReminders = 2; injectGuidance = $true }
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
        $realPatch["agent-loop"] = @{ model = $LLMModel; compactThreshold = 80; maxRepeatedFailures = 3 }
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
