# ADR 0019:UI 插件接入——一份插件包、两个运行时

- 状态:**已接受**(S1–S5 落地中;2026-11-28;2026-12-08 按 ADR 0027 修订,见 §7)
- 日期:2026-11-28
- 复议日期:2027-06-30
- 相关:[ui-plugin-integration.md](../ui-plugin-integration.md)、[plugin-authoring.md](../plugin-authoring.md)、
  [install.md](../install.md)、[ADR 0005](0005-ui-infrastructure.md)、[ADR 0006](0006-custom-ui-components.md)、
  [ui-framework.md](../ui-framework.md)、[ada_t 插件文档](../../../ada_t/docs/plugins.md)

## 1. 背景

`ada_go` 的插件体系只有 `go`/`ts` 两种后端，`ada_t`（桌面 `ada_chat` 使用）另有一套
`.aui` 组件包与自己的 `plugin.json`。目标是「一个插件既能给模型工具，又能给桌面界面」，
同时不把 GUI 运行时塞进 headless 的 agent 二进制。

直接混用有四类冲突（详见方案文档 §3）：清单字段与 id/version 规则不同、能力词汇不同
（`caps` 对 `service.method`）、kind 无 UI 分支、UI 产物没有预编译装载。

## 2. 决策

1. **一个插件 id、一份 `plugin.json`**：新增 `kind:"ui"`（纯界面）与可选 `ui` 段
   （ts/go 插件可带）；顶层 `entry` 归后端，组件入口放 `ui.entry`。
2. **共享契约模块 `ada_plugin`**（同级独立 module）：`ui` 段 schema、`ui.manifest.json`
   摘要、签名信封消息。`ada_go`/`ada_t`/`ada_chat` 都通过 `replace ../ada_plugin` 引用。
3. **两个运行时各取所需**：agent 只装后端（`loader.CollectSources` 跳过 `ui/`）；
   桌面只装 UI（`ada_chat` 扫描安装根，跳过无 `ui` 段的目录）。
4. **摘要合并**：`sigDigest = PayloadDigest(backendDigest, uiDigest)`；带 UI 的签名把
   `sigDigest` 写进 `plugin.sig.json.digest`，桌面端不重算后端摘要。
5. **预编译优先**：`ui.manifest.json`（`format: 2`）必须能从磁盘复原 `Package`
   （含 style/i18n/模块路径）；生产信任下没有产物或验签失败即拒绝，不回退源码。
6. **不把 ada_t 接入 agent 进程**：`ada_go` 不 import `ada_t`；桌面宿主负责 UI。

## 3. 替代方案

| 方案 | 做法 | 否决理由 |
|---|---|---|
| A. 双清单 | 后端 `plugin.json` + `ui/plugin.json` 分开 | 版本/摘要漂移；安装与签名两份；「一个插件」退化成两个包 |
| B. 进程内合并 | `ada_go` import `ada_t`，或 ada_t 成为 kernel 插件 | 拉入 mygo/purego/图形依赖；headless 不需要；违反 host 只做映射与代码预算 |
| C. 只做桌面插件 | ada_chat 自己维护插件格式，不接 ada_go | 没有安装/验签/索引；与「插件体系」目标冲突 |

## 4. 影响面

- 清单:`platform/plugin` 增加 `kind:"ui"`、`UI`、`Digest`；`ada_t/plugin` 兼容新旧清单。
- 装配:`assemble.Plan` 对 `kind:"ui"` 阻断（问题 `ui-plugin`），`loader` 给出明确错误。
- 安装:`install.VerifyDir` 校验 UI 产物并算组合摘要；带 UI 的签名必须有 `digest`。
- 桌面:`ada_chat` 增加安装根、跳过非 UI、keyring 与 `RequirePrebuilt/RequireSignature`。
- 打包:`package.ps1 -UiPlugins`（自动发现 `kind=ts` + `ui`）编译产物、剥离源码、自检。
- 文档:AGENTS §2.2/§5.3/§5.4、`ui-framework.md` 状态、`ada_t/docs/plugins.md`。

## 5. 回滚方式

删除 `kind:"ui"`/`ui` 段与 `ada_plugin` 依赖，恢复 `ada_t` 旧清单解析与 `package.ps1` 的 UI 块；
已装 UI 插件按桌面策略禁用。无 UI 的插件清单、签名与索引不受影响，回滚不需要数据迁移。

## 6. 复议条件

- 浏览器 SPA（ADR 0005/0006）重新成为主线，native 桌面让位 → 本 ADR 的运行时选择需重评。
- 桌面需要「UI 直接调用 agent 工具」→ 另立跨进程通路 ADR（`host.tools.*`），不在本 ADR 内。
- `ui.digest`/组合摘要公式变更 → 必须同步 `ada_plugin`、install、`ada_t` 与全部发布包。

## 7. 修订记录

### 2026-12-08(ADR 0027):清单是并集,内置 UI 插件也走 `plugin.json`

- `plugin.json` 的字段定义收进 `ada_plugin.PluginManifest`（并集 struct）,
  `ada_go`/`ada_t` 不再各写一份;本 ADR 的字段规则（`kind:"ui"`、`ui` 段、`caps` 含 `ui`）**不变**。
- 内置 UI 插件（`chat-todo`/`chat-usage`/`chat-mcp`/`chat-task`/`chat-ask`）从 Go 里的
  `plugin.Manifest` 字面量改为 `ada_chat/internal/plugins/builtin/<id>/plugin.json` + `go:embed`,
  与外部插件走同一条 `plugin.Parse`/校验路径;信任来源标 `builtin`,不再「无校验」。
- 安装索引（`index.json`）成为桌面信任的优先来源（`PluginTrust.Index`,见 ADR 0027 §2.4）,
  桌面不再用 keyring 自己推 rank;没有索引的根退化为开发模式。
