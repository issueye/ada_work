# 编译与发布打包

> 脚本:[`scripts/package.ps1`](../scripts/package.ps1)、[`scripts/build.ps1`](../scripts/build.ps1)、
> 内置清单导出工具:[`scripts/tools/builtins-dump`](../scripts/tools/builtins-dump/main.go)。
> 目标:发布包里的 `plugins/` 与二进制内置插件**同源**,preset 不引用源码开发目录。

## 1. 为什么需要单独的打包脚本

仓库里的内置插件只有一处:源码目录 **`plugins/<分类>/<目录>`**。
Go 插件的 `plugin.json` 由 `builtins-dump -source plugins` 从 `builtins.Plugins()` 生成
(`catalog.TestCatalogManifestsMatchRegistry` 守着,清单与注册表不可能靠手抄漂移);
TS 插件的 `plugin.ts` 与 `plugin.json` 本来就在同一目录。
发布包里的清单则从编译进宿主的注册表**重新导出**,不复制仓库里任何手写清单。

`package.ps1` 的做法:

1. 编译全部入口到 `dist/<name>/bin/`;
2. 运行 `builtins-dump -out plugins`,**从编译进宿主的 `builtins.Plugins()` 枚举所有 Go 插件**,
   用 `kernel.Plugin` 的 `Provide()`/`Inject()` 自动生成 `plugins/<id>/plugin.json`;
3. 从同一个 `plugins/` 目录按清单自动发现 `kind=ts` 的插件,复制源码与清单
   (工具类 `text`/`shell`/`memory`/`http`/`plugin`/`skill`/`git`/`task`/`command-helper`
   都在 `plugins/tool/`,新增 TS 插件不需要改打包脚本);
3.1 对带 `ui` 段的插件(自动发现或 `-UiPlugins`):执行
   `ada pack <dir>`,把 format 3 产物(`ui.moebc` + `ui.manifest.json`)写进 `ui/` 并回写 `ui.digest`,
   再 `ada verify <dir>`;默认剥离 `.tsx`/`ui/*.ts` 源码(开发包用 `-KeepUiSources`);
   仅界面插件(`kind:"ui"`)整目录复制进包内 `plugins/`:登记在 `builtinIDs` 的由桌面宿主按内置面板装载,
    其余目录由发布包里的 `ada_chat`（父目录含 `.ada-base`）启动时自动发现为可选磁盘插件,遵守 `disabledPlugins` 并可在插件列表运行期启停;
3.2 对每个 `kind=ts` 插件跑 `go run ./scripts/tools/ts-artifact -dir <插件目录>`:
   生成 `artifact.json`(loader.CollectSources + compile.Build)并把 `"artifact": "artifact.json"`
   写回清单(entry 保留)。loader 因此直接反序列化 Artifact,启动时不再跑 esbuild;
   这一步放在 UI 打包之后(ada pack 会回写清单 ui.digest);开发模式不预编译,仍从源码编译。
4. 生成只引用包内 `../plugins`、`workspace/`、`data/` 的 preset;示例/工具插件不在 allowlist 里,随包但默认禁用;
5. 用打包后的二进制执行 `ada plan`、`ada verify <ui 插件>`、`ada check plugins` 自检(同平台时;
   UI 插件未签名时先移出 `plugins/` 再跑 `check`,见 §5);
6. 打 zip。

因此发布包与仓库只有一份插件来源:仓库里改插件目录,`-source` 重生成清单即可;
发布包的 TS 插件默认带预编译 Artifact(启动不再现场编译),不需要开发目录。

## 2. 用法

```powershell
pwsh scripts/package.ps1                                  # 当前平台,版本取仓库根 VERSION(当前 0.3.0)
pwsh scripts/package.ps1 -Version 0.2.3-dev.1             # 开发快照(基于 VERSION 的 -dev.N)
pwsh scripts/package.ps1 -Version 0.2.3 -GOOS linux -GOARCH amd64
pwsh scripts/package.ps1 -SkipBuild -NoZip                 # 复用已有 bin,只出目录
pwsh scripts/package.ps1 -StripDebug                       # 发布 strip
pwsh scripts/package.ps1 -LLMEndpoint http://127.0.0.1:3050/v1 -LLMModel tokenharbor/deepseek-v4.1-flash:free
pwsh scripts/package.ps1 -UiPlugins testdata/ui-plugin   # 打一个全栈 UI 插件(后端 + ui/)
pwsh scripts/package.ps1 -KeepUiSources                  # 保留 ui/ 下的 .tsx 源码(默认剥离)
```

`-LLMEndpoint` + `-LLMModel` 同时给出时,额外生成
`presets/agent-real-release.preset.json`;否则只生成回放 preset。

`bin/ada-relay` 是纯标准库的独立中继进程，由同一个 `build.ps1 -Version` 注入版本与提交；
它不读 preset，可单独复制到公网主机运行，参数、TLS、健康检查与配置见
[relay-server.md](relay-server.md)。内嵌的 `ada relay` 子命令仍保留为最小明文入口。

版本号的来源是**仓库根的 `VERSION` 文件**:`scripts/package.ps1` 与 `scripts/build.ps1`
都先读它,再经 `-ldflags -X` 写进二进制(`platform/version.Build` 与 `.Commit`)。
包名、`ada version` 的输出、桌面的版本号因此永远一致。没有 `VERSION` 时回落到
`dev-<commit>`,本地构建不会被误当成发布版。发布时先改 `VERSION`、再打 tag、
最后打包,顺序反过来包名与 tag 会对不上。

版本号的完整语法与晋升规则见仓库根 [VERSIONING.md](../../VERSIONING.md)：正式版是
`X.Y.Z`；开发快照是 `X.Y.Z-dev.N`，`N` 从 1 递增且已交付的版本号不可复用；
`VERSION` 只保存稳定基线，开发快照通过 `-Version` 临时指定、不写进 `VERSION`。

## 3. 包结构

```text
dist/ada-<version>-<goos>-<goarch>/
  bin/
    ada[.exe]
    ada-relay[.exe]               # 独立中继服务（见 relay-server.md；-IncludeChat 同源版本号）
    ada-demo[.exe]
    ada-ts-demo[.exe]
  plugins/
    <id>/plugin.json            # 由 builtins 自动导出的全部 Go 内置插件
    text-helper/                # TS 实现:plugin.json + plugin.ts
    shell-helper/               # TS 实现:plugin.json + plugin.ts
    memory-helper/              # TS 入口:记忆由桌面宿主统一提供(默认启用)
    git-helper/                 # 示例脚本插件(examples/git-ts),随包但默认禁用
    command-helper/             # 示例脚本插件(examples/command-ts),随包但发布 preset 不启用
    ui-demo/                    # 可选:全栈 UI 插件(plugin.ts + ui/ 预编译产物)
  presets/
    agent-release.preset.json
    workspace-release.preset.json
    rpc-release.preset.json
    agent-real-release.preset.json   # 仅当给了 LLMEndpoint/LLMModel
  data/
    agent-replay.jsonl
    workspace-replay.jsonl
    plugins/                    # 桌面宿主的安装根(可为空)
  workspace/
    a.txt
  docs/
    a.txt                       # 只读示例工作区
  package.json                  # version/commit/goos/goarch/plugins/binaries
  .ada-base                     # 装配基目录锚点:preset 里 data/workspace 相对路径的根
  README.txt
```

在包根目录运行:

```powershell
bin/ada.exe plan  --preset presets/agent-release.preset.json
bin/ada.exe agent --preset presets/agent-release.preset.json -message "读取 a.txt 并总结"
bin/ada.exe agent --preset presets/workspace-release.preset.json --workspace docs -message "查询工作区并读取 a.txt"
```

`rpc-release` 在 `agent-release` 基础上额外启用 `agent-control` / `seam-host` / `seam-approval` / `bot-helper` / `bot-task-helper` / computer 系列 /
`robot-dispatch` / `robot-tool-face` / `tool-discipline` / `turn-budget` / `validation-guide`(机器人主轮派发纪律、工具面收窄、工具纪律分流、单轮预算分档软反馈与验证闭环发现说明,只进 rpc 线;
`completion-audit` 与 `tool-exposure`(工具暴露裁剪,下沉批 D)经 `$agentBase` 全线默认启用),
用于 `ada rpc --preset presets/rpc-release.preset.json`（桌面模式；`ada rpc` 需要 `agent-control` 提供 control 服务，
协议是自研 RPC，见 [rpc-control-layers.md](rpc-control-layers.md)）。
`host-helper`(host_read_file / host_write_file)已删除:它只暴露宿主替模型读写文件的能力,
与本机 fs 工具重复,且在只读/副本场景里语义容易误导。

## 4. preset 的 allowlist

`plugins/` 是唯一的插件目录,源码清单共 **89 个**(52 个 Go 内置 + 28 个 TS + 8 个 UI + 1 个 on-demand,以 `plugins/*/*/plugin.json` 扫描为准;发布 preset 实际启用的 TS helper 为 9 个)
(`text`/`shell`/`memory`/`http`/`plugin`/`skill`/`git`/`task`/`command-helper`);发布
preset 只启用栈内插件,其余全部写入 `disable`(不在 allowlist 里的插件):

- 发布 preset 都默认启用 `host-modules`(TS 插件机制依赖，提供 `host.modules` 服务；bridge 不再兜底，漏装会让 TS 插件装配失败)。
- `agent-release`: host-modules、agent-loop、completion-audit(回合完成核对小结,全线默认启用)、plan、session-jsonl/session-memory/session-stats、system-prompt、seam-llm + llm-replay、
  seam-fs + fs-local、seam-tools、compaction-basic、text/memory/task/tool/schedule-helper(TS)、
  llm-retry(可重试错误自动退避重试 2 次)、context-inject(把 AGENTS.md/README.md 注入
  system prompt,文件缺失跳过),以及 shell 栈(seam-shell + shell-local +
  shell-guard + seam-sandbox + sandbox-none + shell-helper、background-helper、git-helper);
  `command-helper` 只作为示例随包,不进入发布 preset(命令执行统一走 shell-helper/background-helper,
  白名单只在 shell-guard);
  `system-prompt.tools` 会附上记忆、计划
  (`plan_set`/`plan_update`/`plan_show`)、工作区任务(`task_add`/`task_list`/`task_done`/`task_remove`)、
  定时任务(`schedule_create` 等)与 `tool_find`/`tool_exec` 的使用规则;子代理的使用说明由 `subagent-helper` 自己注入
  （`injectPrompt`，默认开启），发布 preset 默认启用只读 `explore` 档案
  (`subagent-helper` / `subagent-local` / `seam-subagent`);
- `workspace-release`: 再增加 seam/workspace + workspace-local + workspace-guard + workspace-helper,
  不启用 shell 栈(completion-audit 同样默认启用,小结口径与 agent 线一致);
- `agent-real-release`(可选): 用 `llm-openai` 替换 `llm-replay`,同样带 shell 栈。

四个 preset 都写入**工具暴露策略**(打包时读单一事实源 `scripts/tool-expose.json`,
写进 `tool-exposure.toolsExpose`(下沉批 D,原 agent-loop 配置;旧 preset 旧键展开时自动迁移);`tool-helper` 的隐藏集运行时从请求派生):常用工具直接进模型 schema,其余工具只在每轮注入的
「工具索引」里出现,模型用 `tool_find` / `tool_exec` 访问。详见 [tool-exposure.md](tool-exposure.md)。

未启用的插件仍以清单形式随包发布,方便后续在 preset 中启用;启用时必须补上它自己的配置。
保持默认关闭的只有三类:**互斥实现**(`llm-openai` 对 `llm-replay`)、**审批人**(`approval-cli`/`approval-deny`)、
**守卫/策略**(`fs-sandbox`、`caps-gate`、`approval-gate`、`audit-log`、`*-redact`/`*-observe`、`llm-retry`、
`tool-timeout`、`secrets-guard`、`workspace-guard` 等——它们会改变默认行为,是否开启属于产品口径)。
`session-jsonl` 与 `session-memory` 同时启用,默认选 `session-jsonl`(排序在前),这样
`session.load` 能在进程重启后恢复。

## 5. 自检

同平台打包时,脚本会进入包目录执行:

```powershell
bin/ada plan  --preset presets/agent-release.preset.json
bin/ada plan  --preset presets/workspace-release.preset.json
bin/ada plan  --preset presets/rpc-release.preset.json
bin/ada check plugins
```

前两条校验发布 preset 不依赖开发目录;`check plugins` 扫描整个插件目录并现场编译
随包 TS 插件(含三个示例脚本插件),能发现漏拷源码、清单/entry 写错一类的问题。
任一失败即中止打包。交叉编译到其它 GOOS/GOARCH 时跳过运行自检,但仍校验二进制与清单存在。

带 UI 插件时额外:

```powershell
bin/ada verify plugins/ui-demo           # 后端编译 + ui.manifest.json 摘要
```

UI 插件未签名时 `caps:["ui"]` 要求 `verified`,直接跑 `ada check` 会失败;
脚本会先把这些目录移到包根 `.ui-staging/`,check 通过后再移回,避免「示例打包必失败」。

## 6. 边界

1. **Go 清单自动导出,TS 插件按清单复制**:`builtins-dump` 只导出 Go 插件的清单;仓库 `plugins/`
   下 `kind=ts` 的插件(工具类 `text`/`shell`/`memory`/`http`/`plugin`/`skill`/`git`/`command-helper`)
   由脚本按清单发现并复制源码与清单。它们默认「随包但不启用」,启用时要补自己的配置
   (如 `shell-helper` 的 `program`、`text-helper` 依赖的 `fs` 栈);其它来源的 TS 插件仍需在
   发布项目里提供源码/Artifact 与清单。
2. **preset 的资源路径按装配基目录解析**:`llm-replay`、`fs-local.workspace` 等配置是相对装配基目录的,
   包根由脚本写入的 `.ada-base` 锚点标记。`ada` CLI(含 `ada rpc`)从 preset
   目录向上找 `go.mod` 或 `.ada-base` 并切到该目录再装配——所以宿主可以把 agent 进程启动在用户的
   工作区目录里,而 preset 仍写 `data/`、`workspace/` 这类包根相对路径。
3. **没有真实端点自动探测**:真实 preset 的 endpoint/model 只来自参数,不在脚本里猜。
4. **zip 只是本地产物**:未做签名/公证/安装器;发布签名仍走 `install` 的密钥体系。
5. **UI 插件默认不随包**:不传 `-UiPlugins` 时只自动发现仓库 `plugins/` 下 `kind=ts` + `ui` 的插件;
   发布包里的 `ui/` 只带预编译产物,`.tsx` 源码留在仓库(见 `ui-plugin-integration.md`)。
5. **交叉编译不能在本机执行自检**:这是有意跳过,不代表包已验证目标平台的运行时行为。
