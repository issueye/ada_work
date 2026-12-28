# UI 插件接入方案：一份插件包，两个运行时

> 状态：**已实施（S1–S5，2026-11-28）**。落地与本文的差异都回写到对应章节（§7.2、§8.1、§9.3）；
> 验证与改动落点见 §16。范围：`ada_go`（清单/安装/信任/装配）、`ada_t`（包层/主题令牌）、`ada_tsx`（前端插件运行时）、`ada_chat`（桌面宿主）。
> **批4 口径（2026-12-28）**：ada_t 旧渲染层（RenderPlan/surface.js/四后端/cmd/adat）已整删，桌面宿主只剩 ada_tsx 单路（format 3 产物/真 TSX 源码）；旧标记源码/旧清单/format 2 明示拒绝需重写重签。下文 S1–S5 实施记录中涉及 ada_t 运行时/预编译 format 2 的段落为历史口径，不再是现行装载路径。
> 关联：[plugin-authoring.md](plugin-authoring.md)、[install.md](install.md)、[ui-framework.md](ui-framework.md)、
> [ADR 0005](adr/0005-ui-infrastructure.md)、[ADR 0006](adr/0006-custom-ui-components.md)、[ada_t README](../../ada_t/README.md)。
>
> 结论：**可以接入，但接入对象是「插件包」，不是「插件运行时」**。建议按 §5 方案 A 实施；
> 若只需要「UI 插件能被安装/发现」，可先走 §4 方案 B。

## 0. 摘要

| 问题 | 结论 |
|---|---|
| 把 ada_t 作为一类插件装进 ada_go（agent 进程内渲染） | **不做**。agent 是 headless 单二进制，ada_t 需要 mygo 主线程与 GUI 依赖；ADR 0001 已延期真实桌面窗口 |
| 把 ada_t 的组件包接入 ada_go 的清单/安装/信任，由桌面宿主装载 | **可行**，且 ada_chat 已跑通插件宿主（槽位、能力白名单、主题） |
| 目标形态 | **一个插件 id、一份 `plugin.json`、两个运行时**：agent 只装后端，桌面只装 UI |
| 主要缺口 | 清单 schema、摘要/签名公式、预编译装载、安装根与发现、打包与自检；不是 ada_t 的渲染能力 |

## 1. 背景

S1–S5 已实施；契约本体见 §6–§10，决策见 ADR 0019。

## 2. 目标与非目标

### 2.1 目标

1. **一个插件 id**：同一份 `plugin.json` 同时声明后端（工具/服务）与 UI（槽位/组件）。
2. **一套安装与信任**：复用 `platform/install` 的验签、原子安装、索引；UI 产物也在签名范围内。
3. **两个运行时各取所需**：agent 只装后端，桌面只装 UI；不静默跳过（AGENTS P6）。
4. **远程安装只接受预编译产物**：安装端不重新编译，源码编译只允许本地开发目录。
5. **向后兼容**：无 UI 的插件清单、签名格式、安装索引不变。

### 2.2 非目标

1. 不在 agent 进程渲染 UI（ada_go 不 import ada_t，不引入 mygo/purego/lobe-mygo）。
2. 不做「UI 直接调用机器人工具」（`host.tools.*` 仍未实现，见 §14-7）；全栈两侧的数据通道走宿主总线（§9.5），不是直连。
3. 不做第三方自定义 UI 的 iframe/进程隔离（沿用 ADR 0006 的信任矩阵：第三方只声明式或隔离）。
4. 不做浏览器 SPA；ADR 0005 的 web 路线**延后**，native 桌面优先（见 §14）。
5. 不做内置插件的 UI 声明（`catalog.BuiltinManifest` 仍只从 `kernel.Plugin` 生成，见 §14-6）。

## 3. 现状与冲突

立项冲突已由 §6 并集清单解决（ADR 0027）。

## 4. 备选方案

已选方案 A（§5），备选论证靠 git。

## 5. 方案 A 总体设计

```
插件发行包（一个目录）
  plugin.json          ← 唯一清单：后端 + ui 段
  plugin.ts / ...      ← agent 后端（ada_go 运行时）
  ui/                  ← 桌面 UI（ada_t 运行时，预编译产物）
    ui.manifest.json
    *.plan.json / *.module.js / *.style.json / *.i18n.json
  plugin.sig.json      ← 一份签名信封（覆盖后端 + UI）

安装：ada_go platform/install
  → <installRoot>/<id>@<ver>/（验签、原子落盘、index.json）
      ├─ agent：preset 引用该目录，只装后端（Loader 跳过 ui/）
      └─ 桌面：ada_chat 扫 installRoot，只读清单的 ui 段，装载预编译产物
```

职责边界：

| 组件 | 负责 | 不负责 |
|---|---|---|
| `ada_go` | 清单/安装/验签/索引；agent 装配；UI 产物完整性校验 | 不编译 `.tsx`、不渲染 |
| `ada_t` | `.tsx` 编译与产物格式；预编译装载；UI 运行时；槽位/能力白名单 | 不签名、不安装、不做信任决策 |
| `ada_chat` | 发现根、加载 UI 插件、宿主服务、主题 | 不替 agent 装配插件 |
| 共享规范包 `ada_plugin`（新增） | `ui` 段 schema、UI 产物 digest、签名信封消息 | 不做 IO、不依赖 GUI |

**关键决策**：

- **D1**：`kind:"ui"` 是新增枚举值，语义是「只有界面，没有 agent 后端」；全栈插件保持 `kind:"ts"|"go"` + `ui` 段。
- **D2**：`ui.capabilities` 不进入 `caps.Parse`；它是桌面宿主服务的白名单，由 ada_t 运行时强制。
- **D3**：清单规范放独立 module `ada_plugin`（同级目录，`replace` 引用，像 `ada_jsrt`），
  避免 ada_go↔ada_t 互相依赖，也避免摘要/签名公式两份实现。
  后续（ADR 0027）把**整份清单**的并集 struct 与两侧校验器也收进该 module，见 §6.5。
- **D4**：安装根是唯一生产来源；`plugins/` 里的源码目录只用于本地开发与仓库发布打包。

## 6. 清单契约

### 6.1 全栈插件

```json
{
  "id": "hello-panel",
  "name": "你好面板",
  "version": "0.1.0",
  "kind": "ts",
  "entry": "plugin.ts",
  "inject": { "required": ["tools", "host"] },
  "host": ["host"],
  "hostMethods": ["bus.publish"],
  "ui": {
    "apiVersion": 2,
    "dir": "ui",
    "entry": "HelloCard",
    "slots": [
      { "slot": "panel.right", "component": "HelloCard", "order": 30, "title": "你好面板" }
    ],
    "capabilities": ["host.bus.subscribe", "host.bus.poll"],
    "digest": "sha256:…"
  }
}
```

### 6.2 纯 UI 插件

```json
{
  "id": "hello-card",
  "name": "你好卡片",
  "version": "0.1.0",
  "kind": "ui",
  "ui": {
    "apiVersion": 2,
    "dir": "ui",
    "entry": "HelloCard",
    "slots": [
      { "slot": "sidebar.item", "component": "HelloSide", "order": 10 }
    ],
    "capabilities": ["host.bots.list"],
    "digest": "sha256:…"
  }
}
```

### 6.3 字段

| 字段 | 必填 | 规则 |
|---|---|---|
| `ui.apiVersion` | 是 | 必须为 `2`（ada_tsx 运行时，批2；`1` 已失效）；与 `ui.manifest.json` 的 `format`（当前 3）分开（前者是清单接口，后者是产物格式） |
| `ui.dir` | 否 | 相对插件目录，缺省 `"ui"`；禁止 `..`/绝对路径；目录内不得再有 `plugin.json` |
| `ui.entry` | 是 | 组件名（标识符）；编译后必须存在 |
| `ui.slots` | 否 | `slot` 非空；`component` 必须是本包组件；`order`/`width`/`height` 非负；`slot+component` 不得重复；`slot` 必须在宿主已注册 |
| `ui.capabilities` | 否 | `service.method` 形状（允许 `service.*`）；不含空格；不得重复；**不走** `caps.Parse` |
| `ui.components` | 否 | 仅静态审计用；出现时必须与产物组件表一致 |
| `ui.digest` | 否 | 发布工具写入；存在即校验；格式 `sha256:<64hex>` |

### 6.3.1 自绘弹窗

组件可以用 `<Modal a-model="state.open">` 自己画模态弹窗（标题、表单、按钮、关闭手势都归插件）。
宿主只需注册一个**常驻**槽位（`ada_chat` 叫 `dialog.layer`）并每帧画一次；打开/关闭由组件
（`open` 双向）与宿主入口事件约定，例如宿主用户菜单发一次 `open` 事件。见
[plugin-helper 技能 ui-plugin 参考](../plugins/tool/plugin-helper/skills/plugin-authoring/references/ui-plugin.md)。

### 6.4 校验规则

1. `kind` 只允许 `go`/`ts`/`ui`；`kind:"ui"` 时 `entry`/`artifact` 必须为空、`inject` 必须为空、`ui` 必填。
2. `caps` 与 `ui` 段正交（ADR 0027 §8）：界面存在性由 `ui` 段本身表达，安装同意页读 `ui` 段，不要求 `caps` 含 `ui`。只有纯 `kind:"ui"` 写 `caps:["ui"]`；TS 全栈从磁盘装载是 third-party，写 `caps:["ui"]`（要求 verified）会让 agent 装配失败。
3. `kind:"go"` + `ui` 只允许内置插件；远程安装拒绝（Go 插件无 Artifact 可签，沿用现有规则）。
4. id 一律 kebab-case、version 一律 semver（ada_t 侧同步收紧）。
5. 未知字段仍报错（两边一致）；`ui` 段内部同样严格。

### 6.5 一份并集清单 + 两个校验器（ADR 0027）

清单字段不再各写一份：`ada_plugin/manifest.go` 定义并集 `PluginManifest`（通用字段 + legacy 字段），
`ada_go` 与 `ada_t` 都用 `type Manifest = ada_plugin.PluginManifest` 别名。

| 位置 | 职责 |
|---|---|
| `(*PluginManifest).ValidateAgent()` | agent 侧形状：`kind`/`entry`/`artifact`/`activation`/`digest`；**legacy 字段出现即拒绝** |
| `(*PluginManifest).ValidateUI()` | 桌面侧形状：旧清单归一 + `ui` 段 + `caps` 含 `ui` |
| `ada_go/platform/plugin.Validate` | 在 `ValidateAgent` 之后叠加 `caps.Parse`/`version`/`trust` 语义（这些词表属于 ada_go） |
| `ada_t/plugin.Validate` | 转发 `ValidateUI` |

约束：

1. 两边仍开 `DisallowUnknownFields`；并集意味着「另一侧才用的字段」不再算未知字段。
2. **桌面不再要求每份清单都有 `ui` 段**：没有 `ui` 段的清单只是「不是界面插件」，由宿主按
   `UI == nil` 跳过，不再靠解析失败来分类（`ada_chat` 的 `map[string]json.RawMessage` 第三次解析随之删除）。
3. `caps` 与 `ui` 段不互相要求（ADR 0027 §8，取代 ADR 0019 的耦合）：纯 `kind:"ui"` 写 `caps:["ui"]`，TS 全栈不写。
4. 跨模块 golden：`ada_plugin/testdata/manifest/` 的四份 fixture（全栈并集 / 只有后端 / 纯 UI / 旧清单）
   同时被 `ada_plugin`、`ada_go`、`ada_t` 的测试读取——今天之前没有任何测试覆盖这件事。

## 7. 摘要与签名

### 7.1 定义

```
backendDigest = ts: "<Artifact digest>"        // 现有规则
                go: ""

uiDigest      = sha256(规范化 ui.manifest.json，不含 digest 字段)
                // 与 ada_t compile.Verify 完全同一规则，可从磁盘重算

extrasDigest  = 附加文件摘要(目录全部普通文件减去 plugin.json/plugin.sig.json/
                TS 源码/UI 产物清单与文件表;无附加文件为 "")
                // 定义与上限见 install.md §2
sigDigest     = sha256("ada-plugin-payload-v2\n"
                       + backendDigest + "\n" + uiDigest + "\n" + extrasDigest)
```

- `uiDigest` 从**产物文件**推导，不从源码推导：安装端不编译也能验。
- 三分量统一绑定,旧算法(v1/无 UI 时等于后端摘要)已废弃不兼容:旧签名与旧索引摘要需重新签名/重新安装。
- 发布端把 `sigDigest` 写进 `plugin.sig.json` 的 `digest` 字段；安装端重算并比对，
  桌面端直接用它验签（桌面不编译后端，无法自己重算 `backendDigest`）。

### 7.2 信封（沿用 v2 消息格式）

```
原文   = "ada-plugin-v2\n" + <plugin.json 原始字节> + "\n" + <sigDigest>
签名   = ed25519(privateKey, 原文)
文件   = plugin.sig.json {
           "keyId": "...", "algo": "ed25519", "signature": "<base64>",
           "digest": "<sigDigest>"
         }
```

- `digest` 必填（否则桌面无法把签名与产物绑定）；缺失即旧版签名,拒绝并明示重新安装。
- 签名覆盖清单原文与组合摘要：改清单、改后端、改 UI、改任一附加文件都会失败。
- 纯 UI 插件在桌面装载时额外核对 `sigDigest == PayloadDigest("", uiDigest, extrasDigest)`（桌面重算附加文件分量）；
  全栈插件的 `backendDigest` 只有安装端知道，桌面只信签名里的组合摘要。

### 7.3 验证链路

| 阶段 | 验证 |
|---|---|
| `ada install` / `ada verify` | 清单 → `ui.manifest.json` 摘要与文件表 → `sigDigest` → 验签 → 索引 |
| agent 装配 | 只用后端；`ui/` 不参与后端 Artifact（Loader 跳过）；`kind:"ui"` 在计划期阻断 |
| 桌面装载（生产） | 读 `<installRoot>/index.json` 取 `trust`/`signed`/`digest`（ADR 0027 §2.4，见 `adat.ReadInstallIndex`） → 摘要交叉核对 → `Verify(ui dir)` 重算 `uiDigest` 并比对 `ui.digest` → 校验 `format`/`apiVersion`；桌面**不再**用 keyring 重推 rank |
| 桌面装载（开发） | 没有 `index.json` 时退化为原策略：允许源码目录现场编译；未配置 keyring 则不验签，日志标注「未经安装索引验签」 |

`planVersion` 的语义检查（是否等于运行时支持的版本）只能在 ada_t 装载时做；
安装端只保证「字节没被换」。文档必须写清这个分工。

## 8. UI 产物与预编译装载

### 8.1 产物格式（当前缺口）

`Build` 原来只写 `*.plan.json` 与 `*.module.js`，但运行时需要 `Component.Style`/`I18n`，
相对导入模块又被压成 `dep_*.js`，原始路径丢失——预编译产物无法复原成可装载的 `Package`。
现已补齐（`format: 2`）：

```json
{
  "format": 2,
  "planVersion": 1,
  "entry": "HelloCard",
  "components": [
    { "name": "HelloCard", "plan": "HelloCard.plan.json", "module": "HelloCard.tsx.js",
      "moduleFile": "HelloCard.module.js",
      "style": "HelloCard.style.json", "i18n": "HelloCard.i18n.json" }
  ],
  "modules": [ { "path": "util.ts", "file": "dep_util_ts.js" } ],
  "files": [ { "name": "HelloCard.plan.json", "sha256": "…", "bytes": 1234 } ],
  "digest": "sha256:…"
}
```

规则：

- `module` 是运行时模块名（`HelloCard.tsx.js`），`moduleFile` 是落盘文件；两者不能混。
- `style`/`i18n` 为空时省略；相对导入模块保留原始 `path`，落盘名扁平化为 `dep_<…>.js`。
- `digest` 覆盖 `format`/`planVersion`/`entry`/`components`/`modules`/`files`；
  `Build` 与 `Verify` 共用 `ada_plugin.ComputeDigest`。
- `format != 2` 或旧形状产物在装载时拒绝（`EUIARTIFACT`），不做兼容猜测。

### 8.2 预编译装载 API（ada_t 新增）

```go
// 从 ui.manifest.json + 产物文件复原组件包（不读源码、不编译）。
func ParseBuilt(uiDir string) (*compile.Package, error)

// 插件目录装载：读 <root>/plugin.json，ui 产物在 <root>/<ui.dir>。
// 先看 ui.manifest.json；没有才按清单的 ui 目录 + 入口组件现场编译。
func CompilePlugin(root string) (*compile.Package, *plugin.Manifest, error)
func (a *App) LoadPluginAt(root string) (PluginInfo, error) // 等价 LoadPluginDir
```

判定规则：

- `<ui.dir>/ui.manifest.json` 存在 → **预编译**，必须通过 `Verify`；
- 只有 `.tsx` 源码 → 仅本地开发目录允许现场编译；安装根内出现源码 → `EUIARTIFACT` 拒绝
  （`ada_plugin.Verify` 找不到 `ui.manifest.json`）；
- 预编译校验失败时**不回落源码**（fail-closed）。

### 8.3 目录布局

安装后：

```
<installRoot>/hello-panel@0.1.0/
  plugin.json
  plugin.ts
  ui/
    ui.manifest.json
    HelloCard.plan.json
    HelloCard.module.js
    HelloCard.style.json
    dep_util_ts.js
  plugin.sig.json
```

仓库/发布包：

```
plugins/<id>/              ← agent 后端（builtins dump 或 TS 源码）
  plugin.json
  plugin.ts
  ui/                      ← 可选：UI 源（开发）或构建产物（发布）
```

- `loader.CollectSources` 必须跳过 `ui/`（以及任何含 `ui.manifest.json` 的目录），
  否则后端 Artifact digest 会把 UI 文件算进去。这条要有测试。
- 一个插件目录最多一个 `ui` 包（`ui.dir` 唯一）。

## 9. 安装、信任与发现

### 9.1 `ada_go` 安装

- `install.VerifyDir`：新增 `ui` 分支——校验 `ui.manifest.json`、重算 `uiDigest`、
  计算 `sigDigest`、验签；`Info.Digest` 存 `sigDigest`；
- `File limits`（16 MiB/1000 文件）需把 UI 产物计入，超限时给出明确错误；
- `kind:"ui"` 允许安装（桌面用），但**不允许出现在 agent preset**（见 9.2）；
- `kind:"go"` + `ui` 拒绝远程安装。

### 9.2 `ada_go` 装配

- `assemble.Plan` 遇到 `kind:"ui"` → 计划问题 `ui-plugin`（错误码仍是 `EASSEMBLEPLAN`），
  详情「纯 UI 插件只能装给桌面宿主,不参与 agent 装配」；不是「未知 kind」，也不静默跳过；
- 全栈插件按后端正常装配，`ui` 段不产生 fiber；`loader.Lookup` 对 `kind:"ui"` 也给出明确错误；
- `ada verify <dir>` 展示插件 kind/digest 并校验后端与 UI 产物；`ada check <插件目录>`
  单目录自动拼最小 preset 做清单/声明诊断/编译/计划/能力校验，可 `--smoke <工具>`
  驱动一次工具调用（纯 UI 只校验清单/ui 段/能力、不能冒烟）；`.tsx` 的语法诊断仍由
  `adat lint` 负责（ada_go 不编译 UI）。用法见 [plugin-authoring.md](plugin-authoring.md) §5。

### 9.3 `ada_chat` 发现与信任

现状：`PluginTrust` 零值，**未签名/无摘要也照收**。落地策略：

| 根 | 用途 | 实现 |
|---|---|---|
| `ADA_CHAT_PLUGINS` | 显式覆盖（多个按系统分隔符） | 与安装根同一套策略；没有 keyring 时不要求签名 |
| `<installRoot>`（默认 `<pkg>/../data/plugins`，可 `ADA_CHAT_INSTALL_ROOT`） | 生产安装 | 有 keyring 时 `RequirePrebuilt + RequireSignature` |
| 用户配置目录 / cwd / exe 旁 | 本地开发 | 无 keyring 时允许源码编译；安装根同样按此策略 |
| 等级目录用户自建三层（机器人家目录 → 编排共享 → 全局） | `plugin_scaffold` 的 `private`/`shared`/`global` 落点 | 与安装根同一套策略；项目层（`workspace`）不扫，仓库代码不自动进桌面 UI |

- keyring：`ADA_CHAT_PLUGIN_KEYS` 指向 `{ "keyId": {"public": "<base64>"} }`；
  解析失败或为空 → fail-closed（要求签名但没有可用公钥，所有插件被拒）。
- `ADA_CHAT_REQUIRE_SIGNATURE=0` 可临时关闭签名要求（仍要求预编译产物）。
- 新建 UI/全栈插件第一步必须 `plugin_scaffold`（`shape=ui|fullstack`）按等级落点生成、只改生成物，禁止手写目录新建，尤其禁止工作区根 `plugins/<id>/` 非扫描层；口径单源见技能「写一个插件」§四。
- 动态发现（批 G3）：agent 调 `plugin_activate` 后桌面收到 `topic/plugin/activated` 自动重扫等级目录挂载/换版面板并重新 hello 刷新工具明细，重启不是必需步骤（通知未达时插件列表手动刷新走同一重扫）；权限面扩大先 `pending_consent`，桌面插件列表行内同意后 agent 再次激活，consent 记录是桌面装载门禁、伪造通知绕不过。契约单源见 [plugin-authoring.md](plugin-authoring.md) §5.2/§5.3，本文不复述。
- 扫描时没有 `ui` 段且 `kind != "ui"` 的目录只记一条 info「跳过非 UI 插件」；
  `ada_chat` 不再把 agent 的 `plugins/` 当 UI 插件逐条报 JSON 错。

另外：

1. 装载前置检查：`ui.capabilities` 里出现宿主未暴露的服务 → 拒绝（`HostCapabilities()` 可查）；
2. 缺 `ui.manifest.json` 或验签失败 → 拒绝该插件，其余插件继续。

### 9.4 全栈插件示例

```
<demo>/hello-panel/
  plugin.json
  plugin.ts            // 注册 hello_greet 工具
  ui/
    HelloCard.tsx      // 侧栏卡片，调用 host.bots.list
```

预期：`plugin_activate` 动态装配后下一轮出现 `hello_greet`、桌面收到
激活通知自动重扫后侧栏出现卡片（重启后靠扫描层重新发现，同结果）；
篡改任一产物 → 桌面拒绝装载，agent 不受影响。

### 9.5 全栈数据通道（bus）

两侧没有直连：工具经 `ada:host` invoke `bus.publish` 发
`topic/<插件 id>/result`，面板 `host.bus.subscribe` 订
`topic/<插件 id>/#`（`pluginId` 固定写插件 id），宿主推 `bus.event`
通知后 `host.bus.poll` 拉正文渲染。清单四处声明（`inject` 含 `host`、
`host:["host"]`、`hostMethods:["bus.publish"]`、`ui.capabilities`
含 `host.bus.subscribe`/`host.bus.poll`）缺一不可。结论与指针见
[plugin-authoring.md](plugin-authoring.md) §4.2，照做配方单源在
plugin-helper 技能 `references/fullstack.md`，最小示例
`examples/fullstack-check`（与 `plugin_scaffold shape=fullstack`
生成物同源）；总线契约本体见 `ada_chat/docs/message-bus.md`。

## 10. 打包与自检

[package.ps1](../scripts/package.ps1) 增补：

1. 导出 builtins 清单后，对每个 UI 插件目录（`-UiPlugins` 或自动发现 `kind=ts` + `ui` 段）调用
   `go run ./cmd/adat plugin build <dir> -write`（在 `../ada_t` 下执行），把产物写进 `<dir>/ui/`；
2. 发布包默认**只带产物**（剥离 `ui/*.tsx` 与 `ui/*.ts` 源码）；开发包用 `-KeepUiSources`；
3. 自检：`go run ./cmd/adat plugin verify <dir>/ui`、`ada verify <dir>`、全 preset `ada plan`；
   带 `ui` 段的插件（ts+ui / kind:"ui" / go+ui）先移出 `plugins/` 再跑
   `ada check plugins` 集合自检（纯 UI 不进 agent 计划、go+ui 被 install 拒绝），
   它们单独用 `ada verify`/`adat plugin verify` 校验产物；
4. 包内布局固定：`bin/`、`plugins/`、`presets/`、`data/plugins/`（安装根，可为空）。

打包脚本必须失败而不是警告：任一 UI 产物验不过、任一 preset 装不起，打包失败。

## 11. 实施切片

已实施，落地记录见 §16。

## 12. 测试矩阵

用例在代码中。

## 13. 兼容与迁移

迁移已完成，现状见 §6–§9。

## 14. 风险、开放问题与 ADR 事项

1. **两条 UI 路线**：ADR 0019 已按 native（ada_t）落地，`ui-framework.md` 已标注「浏览器路线延后」；
   ADR 0005/0006 仍保留为浏览器 SPA 的提案，后续若要重启 web 路线需重评。
2. **共享规范模块**：`ada_plugin` 已落地（独立 module，`replace` 引用，源码 ≤550 行）；
   替代方案（复制 schema）不再采用。
3. **信任模型**：同进程 = 完全可信（ada_t docs §0）；签名只保证「产物没被换」，
   不隔离能力。第三方自定义 UI 仍只能声明式/隔离；本方案不改变 ADR 0006 的结论。
4. **`ui.apiVersion` 演进**：apiVersion 与 format 双版本号，需要写清谁能拒绝、
   拒绝发生在安装还是装载（当前：安装校验字节，装载校验版本）。
5. **keyring 分发**：`ADA_CHAT_PLUGIN_KEYS` 是外部文件，包内不放 key；正式 keyring 分发另立 ADR。
6. **内置插件的 UI**：`catalog.BuiltinManifest` 只从 `kernel.Plugin` 生成，
   无法表达 `ui` 段。内置 UI 仍建议走独立 UI 插件目录，不改 kernel。
7. **UI→agent 联动**：数据通道已由宿主总线落地（§9.5，工具发布、面板订阅）；
   「面板直接调用工具」的 `host.tools.*` 仍未实现，需要 desktop→supervisor→agent
   通路与按 bot/session 授权，单独立项（S6），不在本方案验收。不要把面板触发
   工具设计成默认成立。
8. **Windows 路径/长路径**：安装根与产物文件名需纳入 `install` 的路径校验。

**已落地事项**：

- ADR 0019（UI 插件接入、`kind:"ui"`、组合摘要、`ada_plugin` 共享模块）；
- AGENTS §2.2/§5.3/§5.4 已更新（`ada_plugin` 基础设施与 550 行预算、`ui` 段约定）；
- `ui-framework.md` 已标注浏览器路线延后，native 优先。

## 16. 落地落点与验证（2026-11-28）

### 16.1 代码

| 模块 | 改动 |
|---|---|
| `ada_plugin`（新模块） | [spec.go](../../ada_plugin/spec.go)（ui 段/槽位/能力）、[artifact.go](../../ada_plugin/artifact.go)（`ui.manifest.json`、`format:2`、摘要/验文件）、[envelope.go](../../ada_plugin/envelope.go)（组合摘要/签名原文/ed25519） |
| `ada_go` | [manifest.go](../platform/plugin/manifest.go)（`kind:"ui"`/`UI`/`Digest` 校验）、[install.go](../platform/install/install.go)（双产物摘要/签名 `digest`）、[loader.go](../platform/loader/loader.go)（跳过 `ui/`、kind ui 明确报错）、[plan.go](../platform/assemble/plan.go)（`ui-plugin` 计划问题）、[package.ps1](../scripts/package.ps1)（`-UiPlugins`/剥离源码/自检）、[testdata/ui-plugin](../testdata/ui-plugin)（全栈示例） |
| `ada_t` | [plugin.go](../../ada_t/plugin/plugin.go)（新旧清单归一/`ui` 段/`kind` 校验）、plugin_host/compile/cmd/adat（批4 已删，历史落点） |
| `ada_chat` | [host.go](../../ada_chat/internal/plugins/host.go)（跳过非 UI/keyring/能力预检）、[todo.go](../../ada_chat/internal/plugins/todo.go)（内置任务面板插件）、[main.go](../../ada_chat/cmd/ada_chat/main.go)（安装根与 roots） |

### 16.2 验证

| 检查 | 结果 |
|---|---|
| `cd ada_plugin && go test -race ./... && staticcheck ./...` | 通过（staticcheck 0 条） |
| `cd ada_go && go test -race ./... && staticcheck ./... && pwsh scripts/guard.ps1` | 通过（门禁全绿） |
| `cd ada_t && go test -race ./...` | 通过；`staticcheck` 仅剩 2 条既有告警（`internal/rt`），本次改动无新增 |
| `cd ada_chat && go test -race ./...` | 通过；`staticcheck` 仅剩既有告警（`internal/bot`、`internal/ui`），本次改动无新增 |
| `scripts/package.ps1 -IncludeChat -UiPlugins testdata/ui-plugin`（临时输出） | 包内计划/check/UI 产物自检全绿；`plugins/ui-demo` 只带 `plugin.json`、`plugin.ts` 与 `ui/` 产物 |
| `adat plugin build <dir> -write` + `adat plugin verify <dir>/ui` | 产物与 `ui.digest` 一致；删源码后预编译装载保留 style/i18n |

### 16.3 已知偏差（相对本方案初稿）

1. `kind:"ui"` 在 `assemble.Plan` 里的问题类别叫 `ui-plugin`（错误码仍是 `EASSEMBLEPLAN`），不是 `EPLUGINUI`。
2. 组合摘要落在 `plugin.sig.json.digest`；清单里没有新增顶层 `digest` 字段（可选校验用）。
3. `ada_chat` 的信任策略是**全局**的：配置 keyring 即要求签名 + 预编译；没有按根单独配置。
4. 未签名 UI 插件能通过 `ada verify`/`adat verify`，但不足以持有 `caps:["ui"]`（要求 `verified`），
   因此打包自检会先把 UI 插件移出 `plugins/` 再跑 `ada check`。
5. `host.tools.*`（面板直接调用工具）未实现（S6，后置）；全栈数据通道后由宿主总线落地（§9.5）。

## 15. 验收清单

已被 §16 落地记录取代。
