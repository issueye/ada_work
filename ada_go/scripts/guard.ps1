# 内核门禁脚本(M1 起接入 CI)。
# 用法:pwsh scripts/guard.ps1
# 退出码非 0 表示违反 AGENTS.md §5 的硬规则。

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $root

$fail = 0
function Pass($name) { Write-Host "== $name`n  OK" }
function Fail($name, $detail) {
    Write-Host "== $name"
    $detail | ForEach-Object { Write-Host "  违规: $_" }
    $script:fail = 1
}

# 1. 内核不得出现 agent 词汇:出现即说明业务逻辑被塞进了内核。
$hits = Get-ChildItem platform/kernel -Recurse -Include *.go |
    Select-String -Pattern '\b(Turn|Message|ToolCall|Model|Session|Agent)\b'
if ($hits) {
    Fail "kernel 无 agent 词汇" ($hits | ForEach-Object { "$($_.Path):$($_.LineNumber) $($_.Line.Trim())" })
} else {
    Pass "kernel 无 agent 词汇"
}

# 2. 内核不得直接碰系统调用面:资源访问必须走 seam 与 caps。
$hits = Get-ChildItem platform/kernel -Recurse -Include *.go |
    Select-String -Pattern 'os/exec|net/http|os\.Open|os\.Create|syscall\.'
if ($hits) {
    Fail "kernel 无 os/exec、net/http、os.Open" ($hits | ForEach-Object { "$($_.Path):$($_.LineNumber)" })
} else {
    Pass "kernel 无 os/exec、net/http、os.Open"
}

# 3. 内核不得依赖执行层 / 宿主 / 插件。
$deps = go list -deps ./platform/kernel 2>&1
$bad = $deps | Where-Object { $_ -match 'ada_go_v2/(platform/)?(assemble|plugin|preset|loader|bridge|sched|quota|flow|host|plugins)|ada_jsrt/(jsrt|compile)' }
if ($bad) {
    Fail "kernel 依赖不含 ada_jsrt/jsrt、ada_jsrt/compile、assemble/plugin/preset/loader/bridge/sched/quota/flow/host/plugins" $bad
} else {
    Pass "kernel 依赖不含 ada_jsrt/jsrt、ada_jsrt/compile、assemble/plugin/preset/loader/bridge/sched/quota/flow/host/plugins"
}

# 4. 格式:未格式化的文件不进主干(评审不该花在空格上)。
$unformatted = gofmt -l .
if ($unformatted) {
    Fail "gofmt" $unformatted
} else {
    Pass "gofmt"
}

# 5. 编译、静态检查、竞态测试。
go build ./... 2>&1 | Write-Host
if ($LASTEXITCODE -ne 0) { Fail "go build" @("go build 失败") } else { Pass "go build" }

go vet ./... 2>&1 | Write-Host
if ($LASTEXITCODE -ne 0) { Fail "go vet" @("go vet 失败") } else { Pass "go vet" }

# 5. staticcheck(AGENTS §5.2)。工具链版本不匹配时给安装命令,而不是静默跳过:
#    「跳过」会让门禁看起来通过,实际什么都没检查。
#    先查 PATH,再查 GOPATH/bin——`go install` 在 CI 与本地都只装到后者。
$scPath = $null
$scCmd = Get-Command staticcheck -ErrorAction SilentlyContinue
if ($scCmd) {
    $scPath = $scCmd.Source
} else {
    # 注意用平台路径分隔符拆分:GOPATH 在 Windows 上以盘符冒号开头,按 ':' 拆会拆坏。
    $gopath = (go env GOPATH) -split [regex]::Escape([System.IO.Path]::PathSeparator) | Select-Object -First 1
    if ($gopath) {
        foreach ($name in @("staticcheck.exe", "staticcheck")) {
            $candidate = Join-Path (Join-Path $gopath "bin") $name
            if (Test-Path $candidate) { $scPath = $candidate; break }
        }
    }
}
if (-not $scPath) {
    Fail "staticcheck" @("未安装 staticcheck;go install honnef.co/go/tools/cmd/staticcheck@latest")
} else {
    & $scPath ./... 2>&1 | Write-Host
    if ($LASTEXITCODE -ne 0) { Fail "staticcheck" @("staticcheck 报出问题") } else { Pass "staticcheck" }
}

go test -race -count=1 -timeout 120s ./... 2>&1 | Write-Host
if ($LASTEXITCODE -ne 0) { Fail "go test -race" @("测试失败") } else { Pass "go test -race" }

# 6. 交叉编译(AGENTS §5.2 / 硬约束 C8):纯 Go、CGO=0、三平台可构建。
$prevCGO = $env:CGO_ENABLED
$prevOS = $env:GOOS
$prevArch = $env:GOARCH
$env:CGO_ENABLED = "0"
$crossFail = @()
foreach ($os in @("linux", "darwin", "windows")) {
    $env:GOOS = $os
    $env:GOARCH = "amd64"
    go build ./... 2>&1 | Out-Null
    if ($LASTEXITCODE -ne 0) { $crossFail += "GOOS=$os GOARCH=amd64 构建失败" }
}
$env:CGO_ENABLED = $prevCGO
$env:GOOS = $prevOS
$env:GOARCH = $prevArch
if ($crossFail.Count -gt 0) {
    Fail "交叉编译(linux/darwin/windows, CGO=0)" $crossFail
} else {
    Pass "交叉编译(linux/darwin/windows, CGO=0)"
}

# 7. 代码预算(AGENTS §5.3):kernel ≤ 3000 行。
#    只统计生产代码——预算是「内核越厚,插件越难替换」,测试不随二进制发布,
#    但测试行数一并打印,避免有人用测试把真实增长藏起来。
#    口径:kernel/contract 是冻结契约面(接口+值类型,无实现),不计入
#    内核本体预算;其增长由 API 快照门禁评审(见 docs/kernel-contract.md)。
$prod = (Get-ChildItem platform/kernel -Recurse -Include *.go |
    Where-Object { $_.Name -notlike '*_test.go' -and $_.FullName -notmatch 'kernel[\\/]contract[\\/]' } | Get-Content | Measure-Object -Line).Lines
$test = (Get-ChildItem platform/kernel -Recurse -Include *_test.go | Get-Content | Measure-Object -Line).Lines
if ($prod -gt 3000) {
    Fail "kernel 行数预算" @("生产代码 $prod 行,超过 3000(测试另有 $test 行)")
} else {
    Pass "kernel 行数预算(生产 $prod / 3000,测试 $test 行)"
}

# 7.1 host 预算(AGENTS §5.3;ADR 0002 临时例外:总 ≤2500,cli ≤1500,其它 ≤800)。
$hostRoot = (Resolve-Path platform/host).Path
$hostFiles = Get-ChildItem platform/host -Recurse -Include *.go |
    Where-Object { $_.Name -notlike '*_test.go' }
$hostTotal = ($hostFiles | Get-Content | Measure-Object -Line).Lines
$perAdapter = @{}
foreach ($file in $hostFiles) {
    $rel = $file.FullName.Substring($hostRoot.Length).TrimStart('\', '/')
    $adapter = ($rel -split '\\')[0]
    $lines = (Get-Content $file.FullName | Measure-Object -Line).Lines
    if (-not $perAdapter.ContainsKey($adapter)) { $perAdapter[$adapter] = 0 }
    $perAdapter[$adapter] += $lines
}
$otherMax = ($perAdapter.GetEnumerator() | Where-Object { $_.Key -ne 'cli' } |
    Measure-Object -Property Value -Maximum).Maximum
# 阈值:总 2700 / cli 1700(ADR 0022,复议 2027-06-30);其它适配器仍 800(ADR 0002)。
# 三条都要检查:原来用 elseif,总预算一超就把 cli 的超限遮住了(ADR 0022 记了这笔账)。
$hostFail = @()
if ($hostTotal -gt 2700) {
    $hostFail += "生产合计 $hostTotal 行,超过 2700(ADR 0022)"
}
if ($perAdapter['cli'] -gt 1700) {
    $hostFail += "host/cli $($perAdapter['cli']) 行,超过 1700(ADR 0022)"
}
if ($otherMax -gt 800) {
    $hostFail += "其它适配器最大 $otherMax 行,超过 800(ADR 0002)"
}
if ($hostFail.Count -gt 0) {
    Fail "host 行数预算" $hostFail
} else {
    Pass "host 行数预算(总 $hostTotal / 2700,cli $($perAdapter['cli']) / 1700,其它最大 $otherMax / 800)"
}

# 7.2 单插件预算(AGENTS §5.3;例外:session-jsonl ≤1000 ADR 0010,
#     mcp-client ≤1000 ADR 0020,fs-local ≤1000 ADR 0032,shell-local ≤1250 ADR 0024,
#     memory-helper ≤1100 / http-helper ≤900 ADR 0013,completion-audit ≤1100 ADR 0034)。
#     control-rpc 的 1150 例外已随 ADR 0026 S4 删除该插件而作废,不再列在这里。
$pluginLimits = @{
    "session-jsonl" = 1000; "mcp-client" = 1000; "fs-local" = 1000; "shell-local" = 1250
    "memory-helper" = 1100; "http-helper" = 900; "completion-audit" = 1100
}
$pluginViolations = @()
foreach ($category in @("provider", "policy", "core", "tool")) {
    $categoryPath = Join-Path "plugins" $category
    if (-not (Test-Path $categoryPath)) { continue }
    foreach ($dir in Get-ChildItem $categoryPath -Directory) {
        $lines = (Get-ChildItem $dir.FullName -Recurse -Include *.go |
            Where-Object { $_.Name -notlike '*_test.go' } |
            Get-Content | Measure-Object -Line).Lines
        $limit = 800
        if ($pluginLimits.ContainsKey($dir.Name)) { $limit = $pluginLimits[$dir.Name] }
        if ($lines -gt $limit) {
            $pluginViolations += "plugins/$category/$($dir.Name): $lines 行,超过 $limit"
        }
    }
}
if ($pluginViolations.Count -gt 0) {
    Fail "单插件行数预算" $pluginViolations
} else {
    Pass "单插件行数预算(默认 800;session-jsonl 1000;mcp-client 1000;fs-local 1000;shell-local 1250;memory-helper 1100;http-helper 900;completion-audit 1100)"
}

# 8. 架构棘轮(反转注册第四批;Go 版同规则在 platform/guard/guard_test.go,
#    go test 可跑,两处基线必须同步,只许降不许升,上调先写 ADR)。
# 8.1 bridge 的 plugins import 只许 control/llm/session/tools 四个 seam
#     (插件托管机制);新宿主能力做成贡献者注册进 host.modules,不回 bridge。
$bridgeImports = Get-ChildItem platform/bridge -Recurse -Include *.go |
    Where-Object { $_.Name -notlike '*_test.go' } |
    Select-String -Pattern '"github\.com/issueye/ada_go_v2/(plugins/[^"]+)"' -AllMatches |
    ForEach-Object { $_.Matches } | ForEach-Object { $_.Groups[1].Value } |
    Sort-Object -Unique
$bridgeAllowed = @("plugins/seam/control", "plugins/seam/llm", "plugins/seam/session", "plugins/seam/tools")
$bridgeBad = $bridgeImports | Where-Object { $bridgeAllowed -notcontains $_ }
if ($bridgeBad) {
    Fail "bridge seam import 棘轮(基线 control/llm/session/tools)" $bridgeBad
} else {
    Pass "bridge seam import 棘轮($($bridgeImports.Count) / $($bridgeAllowed.Count): $($bridgeImports -join ', '))"
}

# 8.2 platform 下 import plugins/* 的只许 bridge/host/hostmod(组合根与清单)。
$platformBad = @()
foreach ($file in (Get-ChildItem platform -Recurse -Include *.go |
        Where-Object { $_.Name -notlike '*_test.go' })) {
    $rel = $file.FullName.Substring((Resolve-Path platform).Path.Length).TrimStart('\', '/')
    $top = ($rel -split '[\\/]')[0]
    if ($top -in @("bridge", "host", "hostmod")) { continue }
    $hit = Select-String -Path $file.FullName -Pattern '"github\.com/issueye/ada_go_v2/plugins/'
    if ($hit) { $platformBad += "platform/$rel" }
}
if ($platformBad) {
    Fail "platform plugins import 只许 bridge/host/hostmod" $platformBad
} else {
    Pass "platform plugins import 只许 bridge/host/hostmod"
}

# 8.3 ada_jsrt 业务词:与 kernel 同标准。Turn/ToolCall/Model/Agent 三包零命中;
#     Session 是 pluginhost 机制词,jsrt/mmnode 不许;Message 是 jsrt/mmnode
#     机制字段(fsx/ipc/esbuild),pluginhost 不许。
$jsrtRoot = Join-Path (Split-Path -Parent $root) "ada_jsrt"
$wordRules = @(
    @{ Dir = "pluginhost"; Pattern = '\b(Turn|ToolCall|Model|Agent|Message)\b' },
    @{ Dir = "jsrt"; Pattern = '\b(Turn|ToolCall|Model|Agent|Session)\b' },
    @{ Dir = "mmnode"; Pattern = '\b(Turn|ToolCall|Model|Agent|Session)\b' }
)
$wordBad = @()
foreach ($rule in $wordRules) {
    # pluginhost.Session 是机制类型的限定名引用,白名单(先剔除再判定)。
    $hits = Get-ChildItem (Join-Path $jsrtRoot $rule.Dir) -Recurse -Include *.go |
        Where-Object { $_.Name -notlike '*_test.go' } |
        Select-String -Pattern $rule.Pattern |
        Where-Object { ($_.Line -replace 'pluginhost\.Session', 'pluginhost.View') -match $rule.Pattern }
    if ($hits) {
        $wordBad += $hits | ForEach-Object { "$($rule.Dir)/$($_.Filename):$($_.LineNumber) $($_.Line.Trim())" }
    }
}
if ($wordBad) {
    Fail "ada_jsrt 无业务词(pluginhost/jsrt/mmnode)" $wordBad
} else {
    Pass "ada_jsrt 无业务词(pluginhost/jsrt/mmnode)"
}

# 8.4 plugins/**(含测试)禁 import 内核本体 platform/kernel,只许
#     contract/schema 子包;测试装配走 kernel/kernaltest(组合根代行),
#     且 kernaltest 只许出现在 _test.go。零容忍,无基线豁免。
#     Go 版同规则见 platform/guard TestPluginsNoKernelBodyImport /
#     TestKernaltestOnlyInTests(本机无 pwsh 时以 Go 版为准)。
$kernelBad = @()
foreach ($file in (Get-ChildItem plugins -Recurse -Include *.go)) {
    $hit = Select-String -Path $file.FullName -Pattern '"github\.com/issueye/ada_go_v2/platform/kernel"'
    if ($hit) { $kernelBad += $file.FullName }
}
foreach ($file in (Get-ChildItem . -Recurse -Include *.go |
        Where-Object { $_.Name -notlike '*_test.go' -and $_.FullName -notmatch 'kernaltest' })) {
    $hit = Select-String -Path $file.FullName -Pattern '"github\.com/issueye/ada_go_v2/platform/kernel/kernaltest"'
    if ($hit) { $kernelBad += $file.FullName }
}
if ($kernelBad) {
    Fail "plugins 禁 import 内核本体 / kernaltest 只许测试" $kernelBad
} else {
    Pass "plugins 禁 import 内核本体 / kernaltest 只许测试"
}

# 8.5 contract API 快照门禁(内核接口冻结第三批):导出面与 golden
#     testdata/contract_api.txt 比对,实现在 Go 版 platform/guard
#     TestContractAPISnapshot(ast 遍历),此处直接跑该测试;
#     本机无 pwsh 时以 Go 版为准。有意变更更新快照:
#     go test ./platform/guard/ -run TestContractAPISnapshot -update
#     破坏性变更须升 contract.APIVersion(docs/kernel-contract.md)。
go test ./platform/guard/ -run TestContractAPISnapshot 2>&1 | Write-Host
if ($LASTEXITCODE -ne 0) {
    Fail "contract API 快照" @("导出面与 golden 不一致,见上方 diff;确认有意变更后 -update 更新,破坏性变更升 APIVersion")
} else {
    Pass "contract API 快照"
}

if ($fail -ne 0) {
    Write-Host "`n门禁失败。" -ForegroundColor Red
    exit 1
}
Write-Host "`n门禁通过。" -ForegroundColor Green