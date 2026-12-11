# ada_go × ada_chat 合并 + 插件体系收拢：可行性分析

> **注（2026-12-11）**：文中提到的 `control-acp` / `acpmap` / `seam/acp` 等已按 ADR 0026
> 删除，ACP 不再是宿主协议；现行控制协议见
> [../ada_go/docs/rpc-control-layers.md](../ada_go/docs/rpc-control-layers.md)。
> 本文保留 2026-12-08 的可行性判断与当时的代码事实，作为决策历史。
>
> 分析对象：本仓库五个模块（`ada_go` / `ada_chat` / `ada_t` / `ada_jsrt` / `ada_plugin`）。
> 时间基线：2026-12-08（HEAD `af8e9ac`）。
> 所有结论都来自代码与文档事实，引用格式 `文件:行`。**本文只做可行性判断，不含实施。**
>
> **行数口径**：所有行数用 `Get-Content | Measure-Object -Line`（**非空行**），
> 与 `scripts/guard.ps1` 的预算门禁同一口径。物理行数会略高于此，本文不复用。

---

## 0. 结论

**两件事必须分开看，因为答案相反。**

| 命题 | 判断 | 一句话理由 |
|---|---|---|
| **A. 把 ada_go 与 ada_chat 合并成一个进程/一个模块** | **不可行**（且违反三条已接受的决定） | 18,934 行桌面业务会被塞进一个预算 2,700 行、「只做映射」的 host 层；ADR 0001 / 0019 已明确否决 |
| **B. 把插件体系"收拢"** | **可行，而且本来就该做** | 契约层（`ada_plugin`）已经收拢了 80%，剩下的是清单/信任/发现三处**重复实现**，属于纯技术债 |

**关键判断**：A 和 B 常被混为一谈，但它们的驱动力完全不同——
- 想做 A 的真实动机通常是「桌面要直接拿到 agent 的内部对象，ACP 序列化太重」→ 正确解是补 ACP 扩展（`host.tools.*`，已列为 S6），**不是合并进程**。
- 想做 B 的真实动机是「同一件事写了两遍、两份清单两种信任」→ 这个是真的，而且不需要动 ada_go/ada_chat 的进程边界。

**推荐路线**：坚决不做 A；分三档做 B（见 §5）。

---

## 1. 现状事实（先看数据）

### 1.1 模块规模

| 模块 | 生产行 | 测试行 | 二进制 | 依赖包数 | 测试函数 |
|---|---|---|---|---|---|
| `ada_go` `platform/` + `plugins/` | 57,859 | — | `ada.exe` **30.7 MB** | 343 | 728 |
| `ada_chat` `internal/` + `cmd/` | 18,934 | 10,808 | `ada_chat.exe` **44.4 MB** | 411 | 282 |
| `ada_t` | 14,866 | — | （库） | — | — |
| `ada_jsrt` | 16,764 | — | （库） | — | — |
| `ada_plugin` | 488 | — | （纯契约库） | 0（仅标准库） | — |

`ada_chat` 生产行按包拆分：

| 包 | 生产行 | 职责 |
|---|---|---|
| `internal/app` | 7,642 | 机器人/会话/项目组/定时/唤醒/提问的业务状态 |
| `internal/ui` | 6,514 | MyGo + Lobe 原生绘制 |
| `internal/bot` | 2,545 | 工作区进程 + ACP 生命周期 |
| `internal/plugins` | 1,657 | ada_t UI 插件宿主 + 5 个内置 .aui 插件 |
| `internal/acp` | 459 | ACP 客户端 |
| `cmd/ada_chat` | 117 | 装配入口 |

### 1.2 两者当前的关系

```
ada_chat.exe ──(stdio JSON-RPC 2.0 / ACP)──> ada.exe acp --preset <acp.preset.json>
   进程 A                                        进程 B
```

- `ada_chat` **从不 import `ada_go`**（`ada_chat/internal/app/cron.go:13` 明写「ada_chat 不能依赖 ada_go 模块」，`internal/bot/supervisor.go:350-360` 只走 ACP）。
- 发布时两者是**同一个包里的两个二进制**，可选用 `-IncludeChat` 一起打：`ada_go/scripts/package.ps1:20-22`、`:103-145`。
- 两者**都没有**依赖对方模块：`go.mod` 里 ada_chat 只 require `ada_t` + `ada_plugin`。

### 1.3 一个容易被忽略的事实：UI 插件体系目前零生产用户

| 统计 | 数量 |
|---|---|
| `ada_go/plugins/` 下的 Go 插件（`kind:go`） | 50 |
| `ada_go/plugins/` 下的 TS 插件（`kind:ts`） | 22 |
| `ada_go/plugins/` 下 `kind:ui` 或带 `ui` 段的插件 | **0** |
| `ada_chat/plugins/` 下的插件清单 | **0**（只有 2 个 `.aui` 源码，无 `plugin.json`） |
| `ada_chat` 真正装载的 UI 插件 | 5 个，全是 `embed`+`LoadBuiltinPlugin` 的内置包 |

也就是说：ADR 0019 建的「一份包、两个运行时」机制**代码已完成、但没有一个真实的全栈插件在跑**；`ada_chat` 的 5 个 UI 插件全部绕过磁盘/安装/签名，走 `LoadBuiltinPlugin`（`ada_t/plugin_host.go:191-193` 明确跳过信任校验）。这是收拢分析里最重要的背景。

---

## 2. 命题 A：合并 ada_go 与 ada_chat —— 不可行

### 2.1 三个"合并"含义要先拆开

| 含义 | 现状 | 判断 |
|---|---|---|
| A1 合并**仓库/发布** | 已经是同一个 git 仓库、同一份 `package.ps1` 可选打包 | ✅ 已完成 |
| A2 合并**Go 模块**（一个 `go.mod`） | 各自独立 5 个模块 | ⚠️ 无收益；会毁掉 `ada_go` 的三平台 CGO=0 门禁 |
| A3 合并**进程**（`ada_chat` 直接持有 `kernel.App`，去掉 ACP） | ACP over stdio 是唯一通路 | ❌ **硬阻断** |

### 2.2 A3 的硬阻断（逐条可验证）

**① 违反 AGENTS 红线：host 层不许做业务**

- `ada_go/AGENTS.md:191`（§2.2）：宿主适配器「只做平台映射（窗口、协议、主线程、进程入口），**不做业务**」。
- `ada_go/AGENTS.md:232`（§4 腐蚀形态 #3）：`platform/host/desktop` 里做会话管理、模型调用、工具编排 =「宿主变成第二个内核，headless 无法复用」。
- 合并后 `internal/app`（7,642 行会话管理）+ `internal/bot`（2,545 行编排）合计 **10,187 行业务**必须落到 host 层。

**② 违反代码预算（超 8 倍）**

`ada_go/AGENTS.md:294`：`platform/host/*` ≤ **2,700 行**（每个适配器 ≤800，cli ≤1,700），且「预算按**目录整树**统计，拆子目录不算拆分」。

实测：host 当前 **2,241 / 2,700**，只剩 459 行余量。
合并后：2,241 + 18,934 = **21,175 行，超预算 7.8 倍**。要么写 ADR 突破（等于废掉这条红线），要么先把 `internal/app` 拆成 8 个插件——那就等于重写 ada_chat。

**③ 违反两条已接受的 ADR**

| ADR | 决策原文 | 冲突点 |
|---|---|---|
| **0001**（`ada_go/docs/adr/0001-deferred-m5-scope.md:24`） | 「**不引入 mygo**；保留 `host/desktop` 的 Renderer/View 骨架，明确『不是完整桌面宿主』」；复议 2027-01-15 | 合并必然把 mygo 拉进 ada_go |
| **0019**（`ada_go/docs/adr/0019-ui-plugin-integration.md:31`） | 决策 6：「**不把 ada_t 接入 agent 进程**：`ada_go` 不 import `ada_t`；桌面宿主负责 UI」 | 合并 = 直接反转 |
| **0019** §3 替代方案 B | 「进程内合并 → 拉入 mygo/purego/图形依赖；headless 不需要；违反 host 只做映射与代码预算」→ **否决** | 与本命题逐字重合 |

**④ 破坏三平台 CGO=0 交叉编译门禁**

`ada_go/scripts/guard.ps1:86-104`：`CGO_ENABLED=0`，对 `linux / darwin / windows` 三平台 `go build ./...`；CI 在 ubuntu/windows/macos 三平台跑（`ada_go/.github/workflows/ci.yml:14`）。

实测两者今天都能过（`GOOS=linux CGO_ENABLED=0 go build ./cmd/...` 均 exit 0），但合并后：

- `ada_chat` 的依赖图比 `ada_go` 多 **68 个包**，全部是 GUI 专属：`mygo/internal/gpu/d3d11`、`mygo/internal/webview2`、`mygo/internal/windows`、`lobe-mygo/*`、`limu/diagram/*`、`go-text/typesetting`、`x/image/webp`…
- 这些包**今天能在 linux 编译**，但它们的存在意味着 `ada_go` 的 headless 宿主（`host/server` 只读 HTTP、`host/registry` 在线仓库）也被迫携带 GPU/字体/窗口依赖。
- 更要紧的是：`ada_go` 的 CI 只做**交叉编译**，从不跑 GUI 冒烟；桌面代码合进来后，「编译过」会被误当成「能跑」，而 mygo 需要真实主线程与显示设备。

**⑤ 抵消当前架构最有价值的一条性质**

`ada_chat/README.md:7-9`：「真正的 agent 运行在外部进程里，只通过 ACP 通讯——**`ada acp` 或任意兼容的 ACP agent 都可以接**」。

合并后，`ada_chat` 从「通用 ACP 客户端」退化为「只能跑自家 agent 的壳」。这是产品能力的净损失，不是重构。

**⑥ 抹掉进程级故障域**

`ada_go` 在插件边界有 7 处 `recover()`，`ada_t` 1 处，`ada_chat` 2 处。当前 agent 崩溃 → `supervisor` 退避重启（`internal/bot/keeper.go`，1s→5s→15s→60s，10 分钟 5 次熔断）→ 窗口不受影响。
进程内合并后，agent loop / 工具 / JS 运行时（moejs）与 UI 主线程共享同一个地址空间：一次 OOM 或一次 goroutine 死循环 = 用户窗口直接消失。

### 2.3 A3 的软成本（不是阻断，但要做完才知道贵）

| 项 | 现状 | 合并后的代价 |
|---|---|---|
| `x/sys` 版本 | ada_go pin 在 2022 年（`go.mod:9`），ada_chat 用 `v0.50.0` | 实测：把 ada_go 提到 `v0.50.0` 后 `go build ./...` **通过**，不是阻断；但要写新依赖 ADR（AGENTS §12.5） |
| 状态同步模型 | ACP：`session/update` 通知 → `supervisor` → `app.BotDelta/BotTool/BotTodo/...`（约 12 个入口） | 全部改写为直接调用；`app.BotEngine` 接口（`internal/app/app.go:339-348`）及其 4 个可选扩展接口要重设计 |
| 会话恢复 | 宿主 `state.json` + agent 侧 `session/load` 双轨，`history.go` 兜底 12K preamble | 合并后两套持久化要归一，否则出现「谁是真的会话」 |
| 权限模型 | 宿主「权限档位」→ 经 `ADA_*` 环境变量传给子进程，agent 侧 `permissionManifests` 改写 preset（`platform/host/cli` 内） | 进程内则没有"传参"这一步，preset 改写与宿主设置要在同一份状态上收敛 |
| CI | `ada_chat` **当前没有任何 CI**（`.github/workflows/` 只有 `ada_t.yml`、`libs.yml`；`ada_go/.github/workflows/ci.yml`） | 合并后必须进三平台 guard 矩阵，等于把 282 个测试第一次搬进 CI，噪音会先暴露 |

### 2.4 小结

A3 不是"成本高"，而是**同时踩三条红线、反转两条已接受 ADR、并净损失一项产品能力**。在任何评审口径下都不该做。

---

## 3. 命题 B：插件体系收拢 —— 可行，且是真问题

### 3.1 现在到底有几套插件体系

**四套，共享一个圆心。**

| # | 体系 | 清单 | 装载 | 信任 | 规模 |
|---|---|---|---|---|---|
| 1 | **ada_go 后端** | `platform/plugin/manifest.go` | `assemble` + `loader` + `builtins` | `install.VerifyDir` + ed25519 + `index.json` + trust rank | 50 Go + 22 TS |
| 2 | **ada_t 桌面 UI** | `ada_t/plugin/plugin.go` | `App.LoadPlugin` + `RegisterSlot` | `PluginTrust{RequireDigest,RequirePrebuilt,RequireSignature}` | 5 内置（全走 `LoadBuiltinPlugin` 跳过校验） |
| 3 | **ada_chat 内置 .aui** | 同上（`kind:"ui"` 硬编码在 Go 里） | `adat.CompileSource` + `LoadBuiltinPlugin` | 无 | 5 |
| 4 | **共享契约** | `ada_plugin`（`Spec` / `Artifact` / `Envelope`） | — | — | 488 行 |

**圆心已经建好了**：`ada_plugin` 定义了 `ui` 段、`ui.manifest.json`（`format:2`）摘要、签名信封，`ada_go` 与 `ada_t` 都 `replace ../ada_plugin` 引用。ADR 0019 的 D3 决策落地正确。

### 3.2 还没收拢的地方（按"痛感"排序）

**① 清单 schema 两份实现，字段集不同**

| 字段 | `ada_go` | `ada_t` |
|---|---|---|
| `activation` | ✅ (`manifest.go:70`) | ❌ |
| `description` / `publisher` | ❌ | ✅ (`plugin.go:56-57`) |
| `deps` / `caps` 语义 | `inject` 服务名 + 拓扑装配 | `deps` 只记录不解析 |
| 顶层 `capabilities` / `slots` / `sha256` / `signature` | ❌ | ✅（legacy，`plugin.go:74-78`） |
| `entry` 语义 | 后端入口 `plugin.ts` | **旧清单里是组件名**（`plugin.go:73-74` 自己注明） |

两边都 `DisallowUnknownFields()`（`manifest.go:91` / `plugin.go:290`）。同一份 JSON 里出现对方的字段就解析失败——这就是为什么 `ada_chat` 要自己再手写一遍解析：

> `ada_chat/internal/plugins/host.go:319-336`：`hasUI()` 用 `map[string]json.RawMessage` **第三次**解析同一份 `plugin.json`，只为判断"有没有 `ui` 段"，注释明写「不调用 `plugin.Load`：agent 的清单（没有 ui 段）对 ada_t 是不合法的」。

**120 行重复工作的根因，是两份 schema 用了互斥的严格模式。**

**② id / version 正则各写一份**

`platform/plugin/manifest.go:84-85` 与 `ada_t/plugin/plugin.go:88-89` 是逐字节相同的两个 `regexp.MustCompile`。同一份 `ada_plugin` 模块里已经有 `digestPattern`，但 id/version 没进去。

**③ 能力词汇两套，完全不相交（这一条是设计，不是 bug）**

| | `ada_go` `caps.Parse` | `ada_t` `ui.capabilities` |
|---|---|---|
| 词汇 | `fs.read` / `fs.write` / `exec` / `process(.isolated)` / `secrets.*` / `config.*` / `ui` / `rpc.call.*` / `rpc.listen.*` | `service.method`，如 `host.bots.list` |
| 强制点 | `caps.Broker.Authorize`（`platform/caps/caps.go:287-296`）+ 调用点 `policy/caps-gate` | JS 运行时 `requireCapability`（`ada_t/internal/rt/surface.js:393-406`） |
| 语义 | 资源授权（能不能读这个文件） | 宿主服务白名单（能不能调这个 Go 函数） |

ADR 0019 决策 D2 已经定死「`ui.capabilities` 不进入 `caps.Parse`」。**这不是待收拢项，应保持**。但代价是：读一个插件"需要什么权限"必须同时看 `caps` 与 `ui.capabilities` 两个字段，安装同意页要展示两套。

**④ 信任两套，且**不是一个东西** —— 这是最危险的一处**

| | `ada_go` `install.VerifyDir` | `ada_t` `PluginTrust.verify` |
|---|---|---|
| 信任等级 | ✅ 由签名密钥决定（`Options.Keys map[string]Key{Public, Trust}`，`install/install.go:61-64`），持久化进 `index.json` | ❌ keyring 只有公钥，无 rank（`plugin_host.go:38-40`） |
| 安装 | ✅ 验签→原子落盘→`index.json`→升级/回滚 | ❌ 无安装概念，直接扫目录 |
| 组合摘要 | ✅ 总是重算 `PayloadDigest(backend, ui)`（`install.go:176`） | ⚠️ **只对纯 UI 插件**重算；全栈插件「只信签名里的摘要」（`plugin_host.go:116-119`） |
| 签名消息 | `ada_plugin.SignatureMessagePrefix` | `install.MessagePrefix` —— **同一个字符串定义了两遍**（`ada_plugin/envelope.go:20` / `install/install.go:52`） |
| legacy 路径 | 无 | 还有一套：对裸 `sha256` 字符串签名（`plugin/plugin.go:316-347`） |
| 绕过 | 无 | `LoadBuiltinPlugin` 跳过全部校验（`plugin_host.go:191-193`） |

后果：**同一个插件包，`ada install` 装完是 `official`，`ada_chat` 看来只是「签名 OK」**。信任等级的语义在跨进程时就丢了。

**⑤ 发现根逻辑手写**

`ada_chat/cmd/ada_chat/main.go:97-127`：`pluginRoots()` 手工拼 5 个根（`ADA_CHAT_PLUGINS` / `ADA_CHAT_INSTALL_ROOT` / 用户配置目录 / cwd / exe 旁），与 `ada_go` 的 preset/builtins/安装根是两套规则。

**⑥ 已经付出过的实际代价（最有力的一条证据）**

> `ada_chat/internal/bot/supervisor.go:343`
> `env = setEnv(env, "ADA_ACP_DISABLE_PLUGINS", "task-helper,schedule-helper")`
> 注释（:342）：「成员共写 `.ada/tasks.json` / `schedules.json` 会丢数据；团队任务走任务板」

两个项目组件的文件被两边同时写（`ada_chat/internal/app/schedules.go` 与 `ada_go/plugins/tool/schedule-helper/plugin.ts` 都写 `.ada/schedules.json` v1），**解法是"启动时用环境变量把对方的插件关掉"**。

这就是"插件体系没收拢"的账单：不是理论风险，是人已经在用环境变量打补丁了。

### 3.3 跨进程共享的线格式（7 处，全靠注释约束）

| 格式 | ada_chat 侧 | ada_go 侧 | 守护方式 |
|---|---|---|---|
| `.ada/schedules.json` v1 | `app/schedules.go:13-42` | `tool/schedule-helper/plugin.ts:19-50` | 注释「改字段要同时改两边」+ `cron_contract_test.go` |
| `.ada/mcp.json` | `plugins/mcp.go:130-151` | `provider/mcp-client/mcp_client.go:431-456` | 注释 + 两边测试各一份 |
| `.ada/tasks.json` | `plugins/task.go:27-33` | `tool/task-helper/plugin.ts:6` | 无 |
| `.ada/team/memory.json` | `app/team_memory.go:50-65` | 只消费 `ADA_ACP_MEMORY_FILE` | 环境变量名测试 |
| `_ada/ask` / `_ada/notify` | `app/question.go:16-45` + `plugins/ask.go:35-62` | `provider/control-acp/ask.go:16-47` + `seam/ask` + `tool/ask-helper` | **同一份 payload 定义了 4 次** |
| `_ada/usage` | `bot/supervisor.go:964-1012` | `provider/acpmap` | 无 |
| plan steps（50 步/200 字/100 字上限） | `app/todo.go:135-169` | `seam/plan/plan.go:19-55` | 两边各写一遍常量 |
| 5 段 cron 语义 | `app/cron.go`（220 行，独立副本） | `platform/sched/cron.go`（236 行） | `cron.go:13-14` 注释「ada_chat 不能依赖 ada_go 模块，这里是独立副本」 |
| MCP stdio/HTTP+SSE 传输 | `plugins/mcp_probe.go`（444 行） | `provider/mcp-client/`（1,023 行） | 无（**近乎完整重写**） |
| 技能扫描（roots + SKILL.md front matter） | `app/capabilities.go:28-132` | `tool/skill-helper/plugin.ts` | 注释「与 skill-helper 保持一致」 |

### 3.4 为什么 ada_chat 不能直接 import ada_go

`app/cron.go:13` 的理由是模块边界。但更本质的是：**`ada_go` 是一个 30 MB 的 agent 运行时，`ada_chat` 只需要其中 200 行的 cron 和 100 行的文件格式**。直接依赖会把 agent 整个拖进桌面二进制。

所以收拢的方向**不是**"让 ada_chat 依赖 ada_go"，而是"把两边都需要的那一小块，下沉到一个中立的、极小的共享模块"——`ada_plugin` 就是这个位置的先例（488 行，零第三方依赖）。

**但 `ada_plugin` 有硬预算：`ada_go/AGENTS.md:297` 规定 ≤ 550 行，且只放「ui 段/产物摘要/签名信封」。**

> 附带事实：`ada_go/scripts/guard.ps1` **没有任何一条预算检查覆盖 `ada_plugin`**（只查 kernel/host/plugin），所以 550 行这条线目前是**人工约束，机器不守**。真要扩它，先补门禁。

---

## 4. 三档收拢方案对比

| 方案 | 做法 | 改动面 | 风险 | 收益 | 结论 |
|---|---|---|---|---|---|
| **B0 只做一致性测试** | 同一份 fixture 两边解析，golden 断言字段/默认值一致；补 `ada_plugin` 的 550 行门禁 | 2 个测试文件 + guard.ps1 | **极低** | 防止已收拢的部分漂移；不解决重复代码 | ✅ 立刻做 |
| **B1 下沉重复代码**（推荐） | 把 cron、7 个线格式、MCP 传输客户端下沉到中立小模块（新建 `ada_wire` 或扩 `ada_plugin`，需 ADR 提预算） | 两边各改 import；`cron.go` 220 行、`mcp_probe.go` 444 行删除 | **低**（纯搬移 + 契约测试已在） | 删约 **1,200 行**重复；`ADA_ACP_DISABLE_PLUGINS` 补丁可以撤掉 | ✅ 主攻方向 |
| **B2 统一清单与信任** | 一份 `Manifest` 类型（并集）+ 一套 `Validate` + 一套验签；`ada_t` 引入 trust rank 或明确记录「桌面不认 rank」 | `platform/plugin` + `ada_t/plugin` + `install` + `plugin_host.go` | **中高**：要改「未知字段报错」语义（AGENTS 红线级），必须 ADR | 根除 `hasUI()` 三解析、双份正则、双份验签 | ⚠️ 需要 ADR，值得做 |
| **B3 进程内合并** | 见 §2 | — | 阻断 | — | ❌ 不做 |

### B1 的具体切法（最小、最安全）

| 下沉对象 | 从 | 到 | 行数 |
|---|---|---|---|
| cron 解析 | `ada_chat/internal/app/cron.go` | 共享模块 `sched/cron` | −220 |
| `.ada/schedules.json` 结构 | `app/schedules.go:13-42` | 共享模块 `wire` | −30 |
| `.ada/tasks.json` 结构 | `plugins/task.go:27-33` | 同上 | −7 |
| `.ada/mcp.json` 结构 + 合并规则 | `plugins/mcp.go:130-151` | 同上 | −25 |
| ask/notify payload | `app/question.go` + `plugins/ask.go` + `provider/control-acp/ask.go` | 同上（4 处 → 1 处） | −60 |
| plan steps 归一 + 上限常量 | `app/todo.go:135-169` | 同上（与 `seam/plan` 共用） | −35 |
| MCP stdio/SSE 客户端 | `plugins/mcp_probe.go`（复刻了 provider 的 1,023 行） | 共享模块 `mcpclient` | −400 |

**唯一需要新 ADR 的点**：新共享模块的定位与预算（它既不是 seam 也不是 plugin，按 AGENTS §2.2 是"基础设施"——和 `ada_plugin` 同类，但需要正式补进白名单表格并给预算与门禁）。

### B2 的关键障碍（必须先决策）

AGENTS 的核心防御之一是**「未知字段一律报错」**（`manifest.go:91`、`plugin.go:290`，以及 `ui-plugin-integration.md:197`「未知字段仍报错（两边一致）」）。理由是：拼错的字段被静默忽略，作者会以为它生效了。

统一成一份并集 struct 会**削弱**这条：`ada_go` 必须接受 `description`，`ada_t` 必须接受 `activation`。可行解是"并集 struct + 各自的 `Owns()` 校验器"——但那本质上就是两套规则，只是搬进了一个文件。

**替代解（更保守，也不弱化红线）**：保持两份 struct，但让它们**从同一个源生成**（`go:generate` 从一份 schema 描述生成两个 struct + 两套正则），并加 CI 断言两侧字段集与正则一致。这样既守住严格模式，又消除手工漂移。

---

## 5. 推荐路线（按收益/风险排序）

### P0（1–2 天，零架构风险）

1. **给 `ada_chat` 接 CI**。现在 282 个测试没有任何 workflow 在跑（`.github/workflows/` 只有 `ada_t.yml` / `libs.yml`）。收拢任何代码之前，先让改动有门禁。
2. **补 `ada_plugin` 的预算门禁**到 `guard.ps1`（550 行今天机器不守）。
3. **加一致性 golden**：同一份 `plugin.json` fixture 分别用 `platform/plugin.Parse` 与 `ada_t/plugin.Parse` 解析，断言共有字段一致。

### P1（1–2 周，低风险）

4. **执行 B1**：cron + 7 个线格式 + MCP 传输下沉到新共享模块。
5. **撤掉 `ADA_ACP_DISABLE_PLUGINS` 补丁**：`.ada/schedules.json` 与 `.ada/tasks.json` 改成"单写者 + 只读方"，写者身份由角色决定（项目组任务走任务板，个人任务走 agent），而不是靠环境变量关插件。
6. 验收：`ADA_ACP_DISABLE_PLUGINS` 从 `supervisor.go` 消失；两边 `go test -race ./...` 全绿；`go build` 三平台 CGO=0 仍过。

### P2（需要 ADR）

7. **清单单一来源**：B2 的保守解（生成式），配一份 ADR 说明为什么不做 `_`、为什么守住严格模式。
8. **信任语义一元化**：`ada_chat` 要么接 `install` 的 `index.json`（推荐，安装根已经指向 `data/plugins`），要么在文档里正式写明"桌面不认 trust rank"，并让 `LoadBuiltinPlugin` 的绕过有书面理由。

### P3（不建议）

9. ~~进程内合并~~。若"桌面要直接调 agent 内部对象"的诉求成立，走 **ACP 扩展 S6（`host.tools.*`）**——`ui-plugin-integration.md:449-450` 已把它列为独立立项，那才是正解。

---

## 6. 反向条件：什么情况下合并才成立

写给未来的评审——如果出现以下**全部**条件，可以重新评估 A3：

1. 产品明确放弃「`ada_chat` 能接任意第三方 ACP agent」（`README.md:8-9` 的卖点）。
2. `ada_go` 放弃 headless 三平台 CGO=0 门禁，接受 `host/server` / `host/registry` 携带 GUI 依赖。
3. AGENTS §2.2（四类白名单）与 §5.3（host ≤2700 行）同步修订，给桌面业务一个正式的归属层——**这本身就是一次架构重写**，需要 ADR 0026 级别的决定。
4. ACP 的延迟/序列化被实测证明是瓶颈（目前无任何测量支持这一点；单次调用预算 20 µs，ACP 往返远低于人机交互可感知阈值）。

**在这四条同时成立之前，合并的成本/收益比是负的。**

---

## 7. 一页速查

```
合并 ada_go + ada_chat
├── 合并仓库/发布 ·············· 已完成（package.ps1 -IncludeChat）
├── 合并 Go module ············· 无收益，毁掉 CGO=0 三平台门禁
└── 合并进程
    ├── 违反 AGENTS §2.2 / §4-3（host 只做映射）
    ├── 超 host 预算 7.8 倍（21,175 / 2,700）
    ├── 反转 ADR 0001（不引入 mygo）· 复议 2027-01-15
    ├── 反转 ADR 0019 D6（ada_go 不 import ada_t）
    ├── 净损失「可接任意 ACP agent」
    └── 抹掉进程级故障隔离
                              → ❌ 不可行

收拢插件体系
├── 已收拢 ····· ada_plugin（ui 段 / 产物摘要 / 签名信封），488 行
├── 待收拢
│   ├── 清单 schema 两份（互斥严格模式 → hasUI() 三解析 120 行）
│   ├── id/version 正则两份
│   ├── 信任两套（rank 只在 ada_go；全栈插件桌面只信签名）
│   ├── 签名前缀定义两遍
│   ├── 7 个线格式靠注释同步（ask payload 定义了 4 次）
│   ├── cron 220 行 + MCP 传输 444 行纯复制
│   └── 实际代价：ADA_ACP_DISABLE_PLUGINS 环境变量补丁
└── 方案
    ├── B0 一致性 golden ········· 1-2 天，零风险 ····· ✅ 立即
    ├── B1 下沉重复代码 ········· ·1-2 周，删 ~1,200 行 · ✅ 主攻
    ├── B2 清单/信任一元化 ······ 需 ADR（严格模式语义）
    └── B3 进程内合并 ··········· 等同命题 A ········· ❌
```
