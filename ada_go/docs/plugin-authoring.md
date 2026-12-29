# 插件编写规范(给人与模型）

> 这篇讲**原理与边界**(为什么这样分、信任与落点、动态装配状态机、已知限制)。
> **怎么做**(配方、合法值表、报错对照)单源在技能,见下;**查全集与判读**
> (ada 全部子命令、反向方法与 host.* 登记机制、Go 内核契约指针)在
> [plugin-api-reference.md](plugin-api-reference.md)。同一事实只一处手写,
> 另一处引用。
> 模型侧分两级取:`plugin_guide` 工具给速览
> （`plugins/tool/plugin-helper`），细则在它自带的技能「写一个插件」里
> （`plugins/tool/plugin-helper/skills/plugin-authoring/`，`SKILL.md` 只当入口，
> API 与例子拆在 `references/*.md`，用 `skill_show file=` 按需读）。
> 配方类内容只在一处写全、其余处引用:全栈数据通道的模型侧配方在技能
> `references/fullstack.md`（本文 §4.2 只给结论与指针），五级等级落点表在
> 技能 `references/manifest.md` §6（契约本体见 `ada_chat/docs/plugin-levels.md`），
> 报错对照在技能 `references/pitfalls.md`（本文 §8 不复述）。改配方先改单源处。
> 文件在 `plugins/<id>/README.md` 里也会留一句摘要。
>
> 审计附录：[plugin-docs-audit.md](plugin-docs-audit.md)（插件创作文档缺口审计
> A40/B60 的覆盖结论、内部不对外判定与文档覆盖率门禁覆盖面，批 H 收尾）。
> 领域文档：[plugin-kernel-design.md](plugin-kernel-design.md)（内核与编排）、
> [seam-api.md](seam-api.md)（seam 契约）、[m3-assembly.md](m3-assembly.md)（preset / 清单）、
> [caps.md](caps.md)（能力与信任）、[kernel-contract.md](kernel-contract.md)（内核契约冻结面：Go 插件依赖的接口与 experimental 清单）。

## 1. 先回答「它该是什么」

按 AGENTS §3 决策树走，第一个「是」就是答案：

| 问题 | 产物 | 位置 |
|---|---|---|
| 只是装哪些插件、参数不同？ | preset / patch | `examples/*.preset.json` |
| 定义「agent 怎么跑一轮」？ | core 插件 | `plugins/core/<name>` |
| 定义某个宿主资源的接口？ | seam（只有类型/错误/事件名） | `plugins/seam/<name>` |
| 实现一个 seam？ | provider 插件 | `plugins/provider/<name>` |
| 约束一次调用、必须确定性阻断？ | policy 插件（装饰器 / guard） | `plugins/policy/<name>` |
| 只观察、改写、通知？ | 事件监听（写在某个插件里） | 同上 |
| 给模型用的工具？ | tool 插件 | `plugins/tool/<xx>-helper` |
| 装载/编译/执行/授权/日志？ | L2 基础设施（不是插件） | `platform/*` |
| 某个平台的窗口/协议/主线程？ | 宿主适配器 | `platform/host/*` |

一个插件只做一件事；混装 seam 与 policy 视为不合格。

## 2. 两种形态

| kind | 是什么 | 能否运行期新增 |
|---|---|---|
| `ts` | `plugin.ts` 源码，装配时由内置 esbuild 现场编译（无 Node）；或预编译 `artifact`（第三方依赖走这条，见 §4.0.4） | **能**：`plugin_scaffold` 落到等级目录（§5）+ `plugin_activate` 动态装配（§5.2），不用改 preset、不用重启 |
| `go` | 编译进宿主的实现，经 `platform/host/builtins` 注册 | **不能**：必须改 Go 代码、注册 builtins、重新编译宿主 |
| `ui` | 只有界面、没有 agent 后端；由桌面宿主 `ada_chat` 装载 | **能**：落等级目录的桌面扫描三层或装进安装根，`plugin_activate` 登记后桌面收到通知自动重扫装载（agent preset 不能引用） |

`ts`/`go` 插件可以再带一段 `ui`（全栈插件）：agent 只装后端，桌面只装界面。
UI 段形状、产物摘要与签名信封由 `ada_plugin` 模块定义（与 `ada_t` 共用），见
[ui-plugin-integration.md](ui-plugin-integration.md)。

**没有 `kind:"proc"`**：独立进程 sidecar（`ada_index` / `computer_use` /
`ada_kako`）走宿主专用 procplugin 协议 v3（`ada_chat/docs/process-rpc.md`），
是宿主与同批构建的自有进程之间的内部契约——方法表由 sidecar
`hello.methods` 决定、协议升版即不兼容、宿主与 sidecar 须同批更新，
因此**不对第三方插件开放**，清单里也写不出这种 kind。需要终端/电脑操作/
代码索引时用宿主已有工具面，不要逆向 sidecar 协议自建进程插件。

## 3. 目录与清单

```
plugins/<id>/
  plugin.json   清单（id 与目录同名）
  plugin.ts     入口（kind=ts）
  README.md     可选：给下一个维护者；有这篇时能力抽屉的插件详情也会展示正文
```

```json
{
  "id": "my-plugin",
  "name": "my plugin",
  "version": "0.1.0",
  "kind": "ts",
  "entry": "plugin.ts",
  "inject": { "required": ["tools"], "optional": ["fs"] }
}
```

清单字段（`platform/plugin`）：

| 字段 | 说明 |
|---|---|
| `id` | kebab-case，与目录同名；重复身份会让装配失败 |
| `name` / `version` | 展示名；version 必须是 semver |
| `kind` | `ts` / `go` / `ui`（纯界面，见 §3.1） |
| `entry` / `artifact` | ts 必须有其一：源码入口或预编译产物 |
| `inject.required` / `optional` | 依赖的服务名。**required 缺失 → pending**，不是静默跳过 |
| `provide` | 插件对外提供的服务名（Go 插件由代码声明；TS 用 `ctx.provide`） |
| `provideVersions` | 所提供服务的版本（服务名 → semver），键须在 `provide` 里；未声明按 1.0.0 计 |
| `inject.versions` | 依赖的版本约束（服务名 → 约束，如 `">=2.0.0"`），键须在 required/optional 里。必需不兼容 → plan 阻断点名；可选不兼容 → 告警并按缺失处理。见 [version.md](version.md) §7 |
| `caps` | 代码需要的调用点能力（`fs.read`/`fs.write`/`exec`…），是**声明**，不是授权 |
| `hostMethods` | TS 插件经 `ada:host.invoke` 可调的宿主反向方法白名单：精确名（`bot.send`）或尾部通配（`memory.*`），通配只许尾部 `.*`。未声明 = **零反向方法**（内置也不例外）；未声明的方法 dispatch 前 `EDENIED` 拒绝。声明了却没在 `host` 开 `host` 命名空间，校验期报错。见 §4.0.2 |
| `host` | TS 插件的宿主命名空间白名单：`fs` / `shell` / `secrets` / `plan` / `session` / `llm` / `prompt` / `tools` / `workspace` / `sched` / `subagent` / `jobs` / `host` / `ask` / `net` / `env`(词表由贡献者 `vocab.json` 声明、生成聚合到 `platform/caps`,未知/拼错命名空间清单校验期报错)。缺省（未声明）= **零命名空间**；显式给出（含 `[]`）= 只开放列出的命名空间；`"*"` = 全部开放。见 §4.0.2 |
| `runtime.pool` + `stateless` | TS 插件 worker 槽位数（`{"runtime":{"pool":2}}`）。`pool>1` 必须同时 `"stateless": true`，上限 8。见 §4.0.3 |
| `assets` | 大文件资产声明数组：每项 `{name,url,sha256,size,path}`，本体不进插件包、安装后按声明下载到插件目录内 `path`。`url` 仅 https，`sha256` 64 位小写 hex，`size` 1..2GiB，`path` 规范相对路径且不与包内文件/保留名重名。声明进组合摘要与安装同意（名称/大小/来源域名逐项展示）。见 [install.md](install.md) §2 |
| `events` | TS 事件改写/广播声明 `{waterfall:[...],emit:[...]}`：注册 `ctx.waterfall`/`ctx.emit` 的事件必须逐项声明（不许通配），未声明在装配期被拒；属 consent 权限面，第三方新增事件触发重新同意，安装需 `-yes` 覆盖。`ctx.on` 只观察不声明。仅 kind=ts |
| `degradation` | 降级自声明 `{group,name,loss,order}`：本插件缺失/停用时宿主明示失去什么（如机器人模式组 `group:"robot-mode"`）。只影响明示（插件列表补行、横幅、模型 preamble 通用句），不授予权限、不改变装配；未声明 = 缺失不进降级明示。`loss` 必填一句话（≤200 字），`order` 是组内明示顺序。状态真相仍由宿主按实际装配核对，声明不能伪造在场 |
| `trust` | 由安装来源决定；磁盘上的 TS 插件一律 third-party |
| `config` | **不要写**：参数属于 preset 的 `patch` |

`plugins/<id>/plugin.json` 与 `builtins.Plugins()` 的一致性由
`platform/catalog` 的测试守着（Go 插件）；新 Go 插件必须放进 `plugins/` 并
`go run ./scripts/tools/builtins-dump -source plugins` 生成清单。

### 3.1 带界面的插件（ui 段）

```json
{
  "id": "hello-panel",
  "version": "0.1.0",
  "kind": "ts",
  "entry": "plugin.ts",
  "inject": { "required": ["tools"] },
  "ui": {
    "apiVersion": 2,
    "dir": "ui",
    "entry": "HelloCard",
    "slots": [{ "slot": "sidebar.item", "component": "HelloCard", "order": 10 }],
    "capabilities": ["host.bots.list"]
  }
}
```

- 组件放 `<id>/ui/*.tsx`（`ui.dir`，缺省 `ui`）；顶层 `entry` 是后端入口，**不是组件名**。
- 桌面宿主槽位（`ui.slots[].slot`）共 19 个，全集与形态操作表单源在技能
  `references/ui-plugin.md` §1；原理侧只记边界：槽位由宿主注册
  （常量在 `ada_t/plugin` 与 `ada_chat/internal/plugins`），声明未注册槽位
  装载失败；插件只声明「放哪个槽位、用哪个组件」，位置/尺寸/主题归宿主，
  `slots[].width/height` 只是建议、宿主可忽略。注意会话头部动作槽位叫
  `chat.header_action`（不是 `chat.header`）。

### 检查器能力页签卡片（`panel.right`）

插件卡在检查器「能力」页签内：按 `order` 排列的插件卡在上，下面依次是当前机器人的
技能、工具与插件清单和记忆块入口。检查器是右侧抽屉：左缘可拖拽调宽
（320-720 记住），宽窗入流贴右对话重排、窄窗右侧覆盖+遮罩；检查器默认
收起，打开并切到能力页签才看到卡。
`chat.header_action` 槽同理在检查器「运行」页签插件动作段，不再摆在头部。

- 宿主列宽随拖拽与窗口形态变（320-720，窄窗再钳制），没有固定像素宽：
  插件应让卡**填满宿主宽度**（根节点 `fill`），不要写死任何宽度，
  否则换窗口形态就参差不齐或被裁。
- **空状态按插件性质分工**（操作表单源在技能 `references/ui-plugin.md`
  §2.3）：随数据出现的 ambient 卡没内容整卡不渲染（如任务浮卡按
  `total > 0` 判断）；用户显式安装的面板（如全栈检查面板）整卡常驻
  给空状态文案，消失了用户分不清没装上还是没结果。宿主不会替任何
  插件判断「你该不该显示」——它只按槽位有没有视图决定画不画这一栏。
- 一个插件最多一张卡；要多张就拆成多个插件，或在卡内自己分区。

### 状态卡（`chat.overlay.top_right`）

这个槽位（常量名保留历史叫法）的插件卡填满宿主内容宽。摆放按插件
分工：任务面板（`todo-panel`）与回顾卡（`review-panel`）是对话区
右上（窄窗左上）浮窗可收缩卡片，不占 header（在槽时只由卡呈现、
宿主不重复画，停用时宿主计划步骤/回顾行同形态浮卡兜底；收缩状态
插件按会话记住，有新内容只更新计数/摘要不自动弹开）；其余状态卡
（宠物等）摆在检查器运行页签状态卡段，检查器默认关、打开才看到。
它不是 `panel.right` 的卡。

### 消息级渲染（`message.renderer`）

宿主为**每条消息各挂一份独立实例**，画在那条助手消息下面；实例的根组件 `props`
就是这条消息自己的数据，不需要再向宿主查「当前是哪条消息」：

```json
{
  "messageId": 12,
  "role": "assistant",
  "review": { "action": "remember", "written": 2, "kinds": ["反思"], "reason": "用户纠正了做法" }
}
```

- `review` 为该轮的会话回顾结果；`null` 表示没有（普通消息、或回顾还没回来）。
  **没有内容时请让组件自己整块不渲染**——宿主每帧都会调 `Draw`，留空会多出一行空白。
- `props` 只在**稳定字段**变化时重建实例（目前是 `messageId` / `role` / `review`）；
  不要指望 `props` 里出现流式正文。
- 实例按消息 key 挂在 JS 运行时上，滚出视口闲置约 10 秒后自动卸载；插件卸载时
  宿主按 owner 一并回收。
- 目前只挂在助手消息下（用户消息没有回顾结果）；内置的 `review-row` 就是它。


### 独立窗口（`window.main`）

插件在 `ui.slots` 里贡献 `{"slot":"window.main","component":"...","title":"窗口标题"}`，
宿主从插件托盘点它时打开（或聚焦）一个原生 `mygo` 独立窗口，窗口里只画该插件自己的
窗口组件（不占主窗口的对话区，也没有页面/抽屉的 owner 抢占）。和 `page.main`/
`drawer.right` 一样，从托盘打开或再次聚焦窗口时会发 `ctx.on('open', …)` 事件；插件用
`ctx.on('open', …)` 刷新/重读数据。宿主为窗口使用系统标题栏、`StateKey` 记住位置尺寸，
主窗口的插件树更新也会让已开的独立窗口重绘。窗口关闭不卸载插件也不丢插件状态，重开
可以继续使用；`ctx.onCleanup` 只在插件被停用/卸载时触发。示例是 `pty-console`：
一个 `window.main` 窗口里管理多个 PTY 会话。需要「只在窗口可见时运行」的轮询/刷新
（如 `computer-use` 独立操作界面的实时预览）应在 `ctx.on('open', …)` 启动，在
`ctx.on('window.close', …)` 停止：宿主在原生独立窗口关闭时会给 owner 发
`EventWindowClose`（`window.close`），并在 `onUnmount` 随插件卸载一起清理；不要假设
关窗会自动 unmount 组件。

### 整页与抽屉（`page.main` / `drawer.right`）

这两种槽位都要**插件主动请求**才会显示，且同一时刻只允许一个插件占用：

| 槽位 | 形态 | 打开 / 关闭 | 宿主画的逃生入口 |
|---|---|---|---|
| `page.main` | 接管窗口右侧主区，侧栏保留 | `ctx.emitHost('page.open')` / `'page.close'` | 页顶「← 返回对话」 |
| `drawer.right` | 右侧滑出、不铺遮罩、不抢主区输入 | `ctx.emitHost('drawer.open')` / `'drawer.close'` | 抽屉标题栏「×」 |

规则：

1. **不抢占**：已被别的插件占用时，后到的 `open` 被拒（打日志），用户正在看的页不会被换掉。
2. **只有占用者能关自己**：`close` 发别人的槽位无效。
3. **宿主可强制收回**：用户点逃生入口时宿主直接收回，再给插件发一次 `close` 让它收尾。
4. **组件照常渲染，但开合由宿主决定**：组件收到 `close` 事件后应清掉内部 `open` 状态。
5. 与 `dialog.layer` 的分工：模态弹窗是「盖住一切、必须先处理」；整页/抽屉是
   「换一块区域、随时可返回」。需要用户在旁边继续对话的，用抽屉。
6. 从插件托盘打开 `page.main` / `drawer.right` 时，宿主另发一次 `open` 事件
   （`ctx.on('open', …)`）；已经挂载的组件可据此重连或刷新，`drawer.right` 也无需
   依赖组件反复 setup 才恢复内容。

- `ui.capabilities` 是桌面宿主服务白名单（`service.method`），**不进入** `caps`。
  纯 `kind:"ui"` 插件要另写 `caps:["ui"]`；带 `ui` 段、同时进入 rpc-release 的 TS
  全栈插件从磁盘装载时信任降为 `third-party`，不能声明要求 `verified` 的 `caps:["ui"]`
  （否则整个 agent 装配失败）；它的界面能力只由 `ui.capabilities` 表达（如 `pty-console`）。
- `kind:"ui"` 表示纯界面；它不能出现在 agent preset（计划期报 `ui-plugin`），
  但可以装进桌面安装根。
- 产物：`go run ./cmd/ada pack <dir> [-types]`（format 3：`ui/ui.moebc` +
  `ui/ui.manifest.json`，回写 `ui.digest`）；签名加 `-key <私钥> -key-id <名>`；
  校验：`go run ./cmd/ada verify <dir>`。发布包默认不带 `.tsx` 源码。
  ada 全部子命令与判读见 [plugin-api-reference.md](plugin-api-reference.md) §1。

### 3.2 信任等级与五级落点（原理）

**信任由来源决定，不由清单自述**：清单 `trust` 写什么都不提升信任，
`ada check` / 装配按来源重算。四级从低到高
`third-party` < `verified` < `official` < `builtin`：

| 来源 | 信任 | 为什么 |
|---|---|---|
| 磁盘上的 TS/UI 插件（扫描层、手动拷入） | `third-party` | 没经过签名与安装同意，代码可被任何能写该目录的人替换 |
| `ada install` 装入安装根 + 有效签名 | 密钥声明的 `verified` / `official` | 签名绑定清单原文与组合摘要，安装索引 `index.json` 回填信任；改任一文件验签失败（[install.md](install.md) §2/§3） |
| 未签名但要求签名（`-require-signature` / keyring 策略） | 拒绝装载 | fail-closed，不静默降级 |
| Go 插件（编译进宿主） | `builtin` | 与宿主同一二进制，没有 Artifact 可签；目录里出现签名文件反而拒绝 |

信任决定 caps 上限：声明高于自身信任的 caps（如 third-party 写
`caps:["ui"]` / `fs.write`）装配被拒——这就是全栈 TS 插件不能写
`caps:["ui"]` 的原因（§3.1）。caps 词表与最低信任的权威表在生成物
`../sdk/ts/reference.generated.md`，机制见 [caps.md](caps.md)；
作者侧合法值表在技能 `references/manifest.md` §3.2。

**五级落点决定给谁用、能不能覆盖、桌面扫不扫**（操作表与选择口径单源在
技能 `references/manifest.md` §6，契约本体见 `ada_chat/docs/plugin-levels.md`）：

| 级 | `level` | 目录 | 给谁用 | 桌面扫面板 | 信任序 |
|---|---|---|---|---|---|
| 系统内置 | （不能生成） | 随程序发布 / preset 指定 | 所有人 | 内置装载 | 最高，永不被覆盖 |
| 全局 | `global` | `<配置目录>/.ada/plugins` | 所有机器人 | ✅ | 用户自建 |
| 编排共享 | `shared` | leader 家目录 `orchestration/plugins` | 编排名单（共享开关开时注入） | ✅ | 用户自建 |
| 项目 | `workspace` | `<工作区>/.ada/plugins`，跟随仓库 | 这个项目 | ❌ 不扫 | 最低：可能来自他人克隆的仓库 |
| 机器人 | `private` | 机器人家目录 `plugins/` | 只给当前机器人（缺省） | ✅ | 用户自建 |

冲突先比信任再比优先级：内置永不被覆盖；项目层只能新增、不能影子
全局/编排/机器人/内置的同 id（克隆仓库不该能悄悄换掉用户自己的插件）；
同信任层内机器人 > 编排 > 全局。所有冲突显式报告，不静默吞。
四层外部目录由宿主以 `等级=路径` 注入 `ADA_RPC_PLUGIN_DIRS`
（无等级前缀的旧格式直接报错——等级决定信任，不猜）。
启停是全局默认 + 每机器人三态覆盖（跟随/仅此开/仅此关），
用户停用的插件 agent 不能自行重新启用。

## 4. 代码形状（TS）

```ts
export function apply(ctx, config) {
  ctx.log("装配完成")
  ctx.tool({ name: "my_tool", summary: "一句话", input: { type: "object" } }, (args) => {
    return { status: "ok", content: "结果" }
  })
}
```

- ESM only；`apply` 必须可重入、无模块级状态；状态进 `ctx.store`。
- 允许 `async`：`apply`、工具处理器、事件监听器都可以 `await`（由执行层事件循环驱动，
  见 [event-loop.md](event-loop.md)）。**不要靠遗留定时器做后台工作**，周期性任务用 `sched`。
- ctx 能力：`log` / `tool` / `provide` / `emit` / `on` / `effect` / `store` /
  `sessionStore` / `waterfall`。**没有 `ctx.inject(name)`**：取服务靠清单
  `inject` 声明 + `ada:*` 模块 import，模块可用性由 `host` 白名单与服务
  在场共同决定。`ctx.effect(label, cleanup)` 第一参是标签字符串
  （不是 `effect(fn)`），卸载时逆序调用 cleanup。签名全表在技能
  `references/ts-api.md` §2，类型源 `../sdk/ts/index.d.ts`。
  `ctx.on(event, handler, { background: true, timeoutMs })` 注册**后台监听**：事件到达时
  宿主只做一次 JSON 拷贝就返回，处理在插件自己的运行时里按任务预算执行（默认 30s，
  上限 120s），适合回顾、索引这类「由事件触发、但超过监听器 2s 上限」的工作；详见
  [ts-background.md](ts-background.md)。不传选项时仍是同步监听。
  `ctx.waterfall(event, handler, priorityOrOptions)` 的优先级越大越先执行（0 与省略等价）；
  第三参也可传 `{ priority, timeoutMs, mode }`：`timeoutMs` 覆盖默认 2s 监听上限（最大 10000）；
  `mode` 缺省 `mandatory`（worker 正忙时排队/超时失败，绝不跳过），只有提示词增强类改写才用
  `mode: "best-effort"` 允许忙时 `next(input)`。策略/门禁类监听器必须保持 mandatory。
  需要确定顺序的请求改写类插件应显式给 priority，内置顺序单一登记在 `seam/llm` 的 `RequestPriorities`，新插件先登记再引用。注册事件须在清单 `events.waterfall` 声明（见字段表），未声明装配期报错。
- 第三方依赖：纯 JS/TS 包可以走构建期打包（§4.0.4）；运行时没有 `node_modules`，
  未声明的裸说明符与 `.node` 一律拒绝。
- 可用模块：`ada:fs`（read/write/edit/search/list）、`ada:shell`（run/exec/open：`open(program, args, options)` 走 shell seam 返回交互式 `ShellSession`，带 `write/read/stderr/kill/close/wait`）、`ada:env`（expand：展开 `${VAR}`/`$VAR`，用于可信配置占位符；拒绝 `ADA_LLM_API_KEY`/`ADA_SECRET_*` 等密钥类变量）、
  `ada:secrets`（get）、`ada:plan`（get/set/update）、`ada:session`（current/append/history/recent）、`ada:brief`（amendBrief：契约修订写能力，独立命名空间，清单 host 声明 `brief` 后经同意面批准）、
  `ada:store`、`ada:tool`（errText/ok/fail/denied/clip/clipRunes 纯函数助手，核心模块不占 host 白名单）、`ada:prompt`（section(title, body, order, key?)：注册一条系统提示 section，key 省略时由宿主生成 `<plugin>/<title>`；hasSystemSection 判断；insertSystemSection 插在首条 system 之后（稳定内容）；appendSystemSection 追加到请求末尾、同名段原位替换（易变内容））、
  `ada:workspace`（info/list：当前工作区、会话绑定与已配置列表，只读，不含宿主路径）、`ada:tools`（list/invoke：可见工具枚举与按名调用，内层仍走 scope/审批/超时）、`ada:sched`（next：5 段 cron 的下一次触发，语义与桌面宿主共用 `platform/sched`）、`ada:subagent`（run：一次委派，父会话/工具范围/实时进度由宿主补全）、`ada:jobs`（run/get/list/wait/cancel/takeCompleted：后台命令，经 shell seam，按会话隔离）、`ada:host`（read/write/invoke/caps：宿主反向能力与扩展方法调用，invoke 方法须在清单 `hostMethods` 声明；`run` 与 terminal 能力已按 ADR 0026 删除）、`ada:ask`（ask/notify：向用户提问或发通知，走内置 ask seam，见 [seam-ask.md](seam-ask.md)）、
  `ada:llm`（complete：一次独立的模型调用，见 [retrospect.md](retrospect.md) §6）、
  `node:*`（宿主内置的 Node 兼容模块，见 [node-compat.md](node-compat.md)）。
- 可用全局：`fetch`/`Headers`/`Request`/`Response`/`URL`/`ReadableStream`/`AbortController`
  （执行层安装的 moejs `webapi`，见 [node-compat.md](node-compat.md) §5.4）；没有 `console`，
  日志用 `ctx.log`。`fetch` 与 `node:http` 一样是直连（无逐主机门禁），需要超时/取消时用
  `AbortSignal`。
- 环境变量：`process.env` 只暴露 bridge 白名单里的机器人身份变量
  （`ADA_BOT_NAME` / `ADA_BOT_MODEL` / `ADA_BOT_INSTRUCTION` / `ADA_BOT_WORKSPACE` /
  `ADA_BOT_PERMISSION` / `ADA_BOT_PLANNER_MODEL` / `ADA_BOT_EXECUTOR_MODEL` /
  `ADA_BOT_TURN_TOKEN_BUDGET`，
  单源在 `seam/control` 词表，批 4）；`ADA_LLM_API_KEY`、RPC/插件路径等一律不可见，且不可写。
  机器人自定义提示词由 `core/system-prompt`（TS）读取 `ADA_BOT_INSTRUCTION` 注入系统提示。
  需要引用配置里的 `${VAR}` 时用 `ada:env.expand(text)`（如 mcp-client 的 headers/args/env）；
  它只展开传入文本中显式出现的变量，不改变 `process.env` 白名单，但会读取宿主进程里
  普通变量的值：**只有声明 `host: ["env"]` 的插件能用**，且密钥类变量直接报错。
  不要把模型输入交给它展开。
- 工具 `input` 是 JSON Schema；`readOnly` 参与审批与并行判定，
  也决定机器人主轮默认工具面归类（见下）；
  `tags: ["write"|"validation"]` 是语义声明（批 4），宿主机器人汇报
  据此判定改动/验证段，未声明不猜（内置默认名单兜底）。
  启用 `policy/robot-tool-face` 插件时（见 [policy-robot-tool-face.md](policy-robot-tool-face.md)），
  机器人模式主轮默认工具面只含派发/计划/问答汇报/只读速查：
  声明 `readOnly:true` 的工具进默认面；派发/计划/问答类插件工具
  声明 `tags: ["dispatch"|"plan"|"ask"|"report"]` 进默认面；
  声明 `write`/`validation`/`confirm`/`approval` tag 或无任何
  只读声明的工具只在模型声明短任务（`declare_short_task`）展开
  本轮工具面后出现——未知副作用不进默认面，展开后全给不锁死。
  `validation` 是自报口径：汇报标来源列进验证段，不单独判契约
  验证条目完成、不抑制「有写入无验证」风险（宿主核对只认自己
  观察到的验证命令）；声明非 write 但 `readOnly:false` 的工具
  保守按有副作用记 run 日志，不因声明豁免；
  返回值可以是字符串，或 `{status, content, details}`。
- `ada:fs` / `ada:shell` 会经过策略装饰器链：沙箱、workspace、caps、审批仍然生效。
- 提供带 Go 接口的服务:目前 `control`、`compaction` 与 `session.projection` 支持 TS 侧 `ctx.provide`：
  - `control`:对象需暴露 `invoke(method, params)`，bridge 包装成 `control.Invoker`；
  - `compaction`:对象需暴露 `compact(req)`（`req={sessionId,events}`，返回 `null` 或
    `{upTo, source?, data}`），bridge 负责读事件并调用 `session.Compact` 追加
    `compact/summary`。
  - `session.projection`:对象需带 `name`、`version` 字段和 `apply(state, ev)` 方法
    （返回 `{state, changed}`）；可选 `applyMany(state, events)`（返回 `{state, changed}`，
    必须与逐条 `apply` 等价，成批时省掉逐事件 JSON 往返）；可选
    `tokenCount(state)`/`compactedToSeq(state)` 让 Go 侧视图实现
    `TokenCount()`/`CompactedToSeq()`。bridge 把它注册进 `seam/session` 的
    `ProjectionRegistry`，服务名本身不进入 kernel 服务表。

### 4.0.1 配置 schema 与类型检查

生成与 typecheck 说明以 [../sdk/ts/README.md](../sdk/ts/README.md) 为准；词表/类型权威表在生成物 `../sdk/ts/reference.generated.md`，勿手改。

### 4.0.2 宿主命名空间白名单（`host`）

`ada:*` 宿主模块与 `__adaHost` 的资源出口按清单 `host` 白名单裁剪。
**未声明 `host` 的插件拿不到任何宿主命名空间**（只剩核心机制）——
第三方插件必须显式声明它实际用到的命名空间：

```json
{ "id": "my-plugin", "kind": "ts", "entry": "plugin.ts", "host": ["fs", "prompt"] }
```

- 装配时未授权的 `ada:*` 模块不进入模块表——静态 `import` 会失败、插件无法装配；
  dispatch 入口再查一遍白名单，直调 `__adaHost.dispatch` 也不能绕过。
  `jsrt.Host` 只剩机制回调：网络出口（`net`）与子进程出口（`shell`，供
  `node:child_process`）仍按命名空间裁剪，未授权置 nil。
- 命名空间与模块/回调的对应：`fs`→`ada:fs`；`shell`→`ada:shell`；`env`→`ada:env`；`secrets`→`ada:secrets`；
  `plan`→`ada:plan`；`session`→`ada:session`；`llm`→`ada:llm`；`prompt`→`ada:prompt`；
  `tools`→`ada:tools`；`workspace`→`ada:workspace`；`sched`→`ada:sched`；
  `subagent`→`ada:subagent`；`jobs`→`ada:jobs`；`host`→`ada:host`（RPC 反向能力）；
  `ask`→`ada:ask`；`net`→`node:http`/`fetch` 的宿主出口（`HTTPDo`/`DNSLookup`/`NetDial`/`TLSDial`…）。
- **核心机制永远保留**：`ctx.tool`、`ctx.provide`/`emit`/`on`/`effect`/`waterfall`、`ctx.store`、
  `ctx.sessionStore`、`ctx.log`、`ada:store`。
- 默认收紧：字段缺省（`host` 不存在）= 零命名空间，与显式 `[]` 等价；
  `"*"` 表示全部开放。内置 TS 插件已全部显式声明（门禁
  `catalog.TestBuiltinTSPluginsDeclareHost` 静态扫描源码实际使用并核对覆盖）；
  未声明一律零命名空间，内置插件也不例外，没有兼容名单。
- `host` 命名空间只开放 `ada:host` 入口；`invoke` 的反向方法另由清单
  `hostMethods` 方法级授权（精确名或尾部通配，见 [seam-host.md](seam-host.md) §3.1），
  未声明的方法 `EDENIED` 拒绝。内置声明覆盖由门禁
  `catalog.TestBuiltinTSPluginsDeclareHostMethods` 静态扫描核对。
  `host` 只约束「脚本能调到哪些宿主入口」——具体的 `fs`/`shell`/审批
  安全边界仍由 `policy/*` 装饰器决定，两者不互相替代。
- 完备性由 `bridge.TestHostGateCoversHostFields` 守着：`jsrt.Host` 每新增一个导出字段都必须
  归到某个命名空间或「永远保留」表里，否则测试失败；命名空间词表与贡献者注册表
  由 `bridge.TestHostVocabularyAligned` 核对一致。

### 4.0.2.1 宿主模块反转注册（新增 `ada:*` 模块的准入）

宿主模块正在从「bridge 逐个接线」迁到反转注册：贡献者自带 shim 与方法实现，
注册进 `host.modules` 服务（`platform/hostmod` 基础设施插件提供，
`ada_jsrt/pluginhost` 是注册表/dispatch/门禁机制），bridge 只按白名单裁剪
shim 并把 `__adaHost.dispatch(namespace, method, payloadJSON)` 接到会话上，
不认识命名空间背后的业务。四批已全部迁移（第四批：mmnode 改用 pluginhost、guard 棘轮、preset 装 host-modules 后删 bridge 兜底）：第一批 `ada:env`（pluginhost 自带）、
`ada:sched`（`platform/sched` 自带，与桌面共用同一份 cron 实现）；第二批
无状态 seam 模块 `ada:ask`/`ada:plan`/`ada:workspace`/`ada:secrets`/
`ada:fs`/`ada:llm`/`ada:session`/`ada:prompt`；第三批有状态模块
`ada:shell`/`ada:jobs`（同住 `plugins/seam/shell/hostmod`，jobs 的执行链
就是 shell Chain）/`ada:tools`/`ada:subagent`/`ada:host`（各自住
`plugins/seam/<name>/hostmod` 子包，seam 包本身仍只放类型/错误/事件名）。
mmnode 同批改用 pluginhost：总线机制下沉 `pluginhost.Bus`、子进程出口接 `pluginhost.Exec`（`--allow-run` 才接、真正生效），注册表只放纯机制 `EnvModule` 且默认零命名空间，`ada:env` 需 `--allow-host env` 显式 opt-in。
bridge 已无业务模块，`jsrt.Host` 已清掉全部业务字段，只留机制回调
（provide/emit/on/effect/waterfall/tool/store/sessionStore、网络与子进程
出口、stdin）与 dispatch/dispatchAsync。

注册时机与 shim 收集（第二批定版，第四批收尾）：贡献者包在 `init` 里
**自注册**（`hostmod.MustRegister`），`platform/hostmod` 不再枚举贡献者
清单；组合根 `platform/host/builtins` 的 `contributors_gen.go` 以空白
import 拉入全部贡献者包（`scripts/tools/hostmod-gen` 扫描
`plugins/seam/*/hostmod` 生成，勿手改，门禁测试核对与目录一致）。
`hostmod.DefaultRegistry` 把已自注册贡献者装入注册表，由 `host-modules` 插件提供
`host.modules` 服务）。**preset 的 enable 清单必须包含 `host-modules`**：
第四批起 bridge 不再用默认注册表兜底，服务缺席时 TS 插件装配直接报错
（`host-modules` 清单声明 `mechanismFor:["ts"]`，装配计划据此给它到全部 TS 插件加顺序边；loader 给 TS 插件声明了该服务的可选 inject 只为内核排序）；shim 在消费 TS 插件 Apply 时按注册表快照收集，
经白名单与可用性（依赖服务是否在场，如 `ada:fs`/`ada:workspace`/`ada:ask`
服务缺席时静态 import 失败，与迁移前一致）裁剪。清单只声明 `host`、没写 `inject` 时，装配计划仍按 host 命名空间给同名服务提供者加顺序边、loader 补可选 inject 供服务后到时重载，不会因排序抢先整批回滚；`inject.required` 仍是「服务缺席就 pending」的强语义，推荐照写；dispatch 在调用时经
`CallInfo.Services` 动态查贡献者自己的服务链，服务后装/卸载如实反映
（缺席即报错），不留捕获旧链的僵尸引用。`ada:prompt.section` 只允许
apply 期调用（`CallInfo.Applying`），注册的 section 随消费插件卸载撤销。
已迁移命名空间不再挂 `__adaHost.<ns>` 对象：脚本只能用 `ada:<ns>` 模块
（或直调 `__adaHost.dispatch`，门禁同样生效）。有状态模块的状态按消费
插件实例持有（交互 shell 会话表、后台 job 表），卸载时 `Dispose` 终止
子进程/取消 job；等待型方法走 `__adaHost.dispatchAsync` 返回 Promise，不按住 worker：
`ada:shell.run/exec`、`ada:jobs.wait`、`ada:ask.ask`、`ada:llm.complete`、
`ada:subagent.run`、`ada:tools.invoke` 与 `ada:shell.open` 的会话操作。
同步 dispatch 会按住事件循环，CPU 预算探针跑不到，等待会被误计忙碌
（批 O1 前长命令 30s 必死）。快速方法（fs/plan/session 等）仍同步。嵌套调用归因
（外层调用 id/轮次/步骤/工具名/origin）经 `CallInfo.CallID/CallAttrs`
机制字段传递，pluginhost 不认识业务词汇。

新增宿主模块按此准入，**不碰 bridge、不给 `jsrt.Host` 加字段**：

1. 实现 `pluginhost.HostModule`：`Namespace()`（与清单 `host` 白名单同名）、
   `Shim()`（`ada:<ns>` 的 JS 源码，只能经 `__adaHost.dispatch` 回宿主）、
   `NewInstance(consumer)`（按消费 TS 插件实例化，状态随卸载 `Dispose`）。
   纯机制模块住 `ada_jsrt/pluginhost`；带业务语义的模块住对应 seam/provider
   插件（seam 模块住 `plugins/seam/<name>/hostmod` 子包，或其实现所在的包，
   如 sched），调用时经 `CallInfo.Services` 取自己的服务链，策略装饰器照常生效。
2. 在贡献者包的 `init` 里 `hostmod.MustRegister(HostModule())` 自注册，
   然后跑 `go generate ./platform/host/builtins/...` 更新发现生成物；
   不改任何中心清单。命名空间冲突在启动期报错。
   只有 Go 内置代码能注册，TS 插件不能——这是信任边界。
3. 新能力默认关闭：未显式声明 `host` 的插件零命名空间、不自动继承，
   内置插件也不例外，没有兼容名单；`host` 白名单语义（缺省零命名空间、显式列表、`"*"`）
   门禁在 dispatch 入口再查一遍，直调 dispatch 也不能绕过。
4. 方法 payload/返回值走 JSON；JS 侧 API 形状由 shim 决定，错误文本原样抛回 JS。

### 4.0.3 Worker 槽位（`runtime.pool` + `stateless`）

一个 TS 插件默认只有一个 moejs Runtime（单 worker），该插件的所有调用串行执行。
无状态的工具型插件可以声明多个 worker 槽位让**工具调用**真正并行：

```json
{ "id": "my-plugin", "kind": "ts", "entry": "plugin.ts",
  "stateless": true, "runtime": { "pool": 4 } }
```

- 每个 slot 是独立的 `jsrt.Runtime`（独立 JS 全局与堆），各自跑一遍 `apply(ctx, config)`；
  工具调用按**轮询**分派到某个 slot 自己的同名 handler。`pool` 上限 8。
- **只有 `stateless: true` 的 TS 插件能声明 `pool > 1`**（清单校验拒绝其它情况）：
  作者承诺没有模块级可变状态、不写 `ctx.store`、不用 `jobs`——每个 slot 的 JS 全局互不共享，
  而 Go 侧的 `ctx.store`/`jobs` 等宿主对象是插件级共享的，状态放 JS 全局会按槽位分裂。
- **工具 handler 与 waterfall** 走多槽位（按轮询分派）；**普通事件监听、`ctx.provide` 的服务方法固定走 slot 0**，
  顺序与生命周期语义不变。池化插件必须无状态，各槽位必须登记同一份工具/waterfall；
  登记不一致会让装配失败，不能带着半套并发能力运行。
- 每个 slot 有自己的 call 归因栈（`ada:tools.invoke` 等拿到的当前调用信息不串）；
  任一 slot 的运行时损坏都会触发整个插件重载（同 §4.0.1 的自动重载）。
  `bridge.TSStats().Busy` 是全部 slot 的合计。
- 验证：`bridge.TestPool*`（并行耗时、各槽位独立全局、waterfall 并行进入不同槽位、工具集/waterfall 不一致装配失败）。

### 4.0.4 第三方依赖（构建期打包）

纯 JS/TS 的第三方包可以进插件，但**只走构建期打包**，运行时不解析 `node_modules`：

```json
// 插件目录的 package.json：声明面（安装由你自己的包管理器在构建前完成）
{ "dependencies": { "tiny-greet": "^1.0.0" } }
```

```ts
// plugin.ts：按包名 import，子路径与 @scope/pkg 同理
import { greet } from "tiny-greet"
export function apply(ctx, config) { /* … */ }
```

```powershell
# 构建成自包含 artifact（清单写 "artifact": "app.artifact.json"），再按 §5 接入
go run ../ada_jsrt/cmd/mmnode build plugin.ts --root <插件目录> -o <插件目录>/app.artifact.json
```

规则（实现与细节见 `ada_jsrt/docs/mmnode-design.md` §4.6.2）：

- 包必须在 `package.json` 的 `dependencies` 里声明且已安装到 `node_modules`；
  未声明、未装、实际版本与声明不符（`^`/`~`/`>=` 等最小子集，`||`/`file:` 请改精确版本），构建直接拒绝。
- 每个裸说明符被 esbuild bundle 进产物，`Artifact.Deps` 锁定实际版本与内容 digest，
  产物 digest 覆盖清单；删掉 `node_modules` 产物仍可运行，内容被换掉校验会拒绝。
- `.node` 原生模块一律拒绝（直接或传递引用都算）；相对路径直达 `node_modules`、
  URL/`file:` 说明符同样拒绝；依赖里不能引用 `ada:*`/`mmnode:*`。
- **源码入口直装（`entry`）不解析裸说明符**：用了第三方依赖的插件必须以
  `artifact` 形态交付；没有依赖的插件两种形态都行。
- 示例：`ada_jsrt/examples/mmnode/deps/`。

### 4.0.5 资源限额（CPU 忙碌预算）

TS 插件的每次调用（`apply`、工具、事件/后台监听、`waterfall`）有 **CPU 忙碌
预算**：默认 30s，只计同步占用事件循环的时间，`await` 等待（模型调用、文件/
网络 IO、定时器）不计入，所以等待型长任务不会被误杀；纯计算死循环或分片累计
忙碌超过预算会被看门狗中断，调用以 `jsrt.ErrCPUBudgetExceeded`（文本含
「CPU 预算超限」）失败，运行时作废并自动重载。它与工具/监听的墙钟超时
（`timeoutMs` 等，等待也计入）是两种限额：墙钟管「等太久」，CPU 预算管
「烧太多」。限额是**宿主策略**（`bridge.Options.CPUBudget` /
`loader.Options.CPUBudget`，负值不限），不进插件清单，插件不能自报放宽；
确实需要长计算的插件把工作分片并让出循环也救不了累计超限，应改走后台任务
（`ada:jobs`）或 Go 插件，并与宿主协商预算。机制细节见
`ada_jsrt/docs/mmnode-design.md` §4.3.2。

### 4.0.6 流式 IPC（mmnode serve 形态）

进程内 TS 插件的 `ctx` 没有流式增量面；需要长任务进度、token 流或大载荷
分块传输时，把这段工作放到 **mmnode serve sidecar** 形态：脚本用
`mmnode:ipc` 的 `handle(name, async (params, ctx) => {...})` 注册 handler，
`await ctx.emit(data)` 发 JSON 增量块（进度/token），
`await ctx.emitBytes(uint8array)` 发原始字节（自动切成 ≤64 KiB 分帧，
总量不限、不撞 8 MiB 单行上限、线格式无 base64 膨胀）；父侧 Go 用
`Worker.CallStream` 按序消费。机制细节见
`ada_jsrt/docs/mmnode-design.md` §4.11.2，要点：

- **背压是真的**：信用窗口（默认 16 块）——父侧消费慢，`await emit`
  就停住。生产循环里必须 `await emit`，不要攒一大批再发。
- **最终返回值必须自包含完整结论**：旧父侧用普通 `Call` 调进来时增量
  被丢弃（`emit` 立刻成功），只能拿到返回值；新父侧对旧子侧也会自动
  退回普通 `Call`。增量是进度/加速，不是唯一数据源。
- **取消是协作式的**：父侧取消/超时会 abort `ctx.signal` 并让阻塞中的
  `emit` 以 `-32003` 失败；handler 应据此尽快收尾。`Timeout` 是含流式
  全程的总预算，长流要把预算给够。
- 能力协商走握手 `capabilities:["stream/1","binary/1"]`，协议版本不变；
  `params` 与最终返回值仍受单行 8 MiB 上限，大载荷放增量块。

### 4.1 注入上下文（以及怎么让用户看见）

规范见 [context-inject.md](context-inject.md)，可照做的模板见技能 `ada-context-injection` 与 plugin-helper 技能 references；本文不复述。

### 4.2 全栈数据通道（工具 → bus → 面板）

全栈插件两侧没有直连：工具不能调面板、面板不能调工具（`host.tools.*`
未实现）。现行通道是宿主消息总线，结论如下，照做配方（主题命名、订阅
限制、四处声明、`pluginId` 口径、落点排查）单源在技能
`references/fullstack.md`，最小示例与脚手架同源在
`examples/fullstack-check`，本文不复述代码：

- 工具经 `ada:host` invoke `bus.publish` 发 `topic/<插件 id>/result`
  （正文 JSON 字符串）；面板订阅 `topic/<插件 id>/#`，宿主推
  `bus.event` 通知（不带正文）后 `host.bus.poll` 拉取渲染。
  `topic/*` 是唯一给插件通道用的命名空间，`sys/*` 与
  `bot/<id>/inbox|outbox` 不是。
- 清单四处声明缺一不可：`inject.required` 含 `host`、`host:["host"]`、
  `hostMethods:["bus.publish"]`、`ui.capabilities` 含
  `host.bus.subscribe`/`host.bus.poll`；漏声明分别在装配期、
  import 期、`EDENIED`、桌面拒绝处断开，`ada check <目录>` 会先点名。
- 面板订阅的 `pluginId` 固定写插件 id（subscribe/poll 同值），订阅归它
  所有、只走 pull、不落盘；发布失败（headless/冒烟无桌面宿主，
  `EUNIMPLEMENTED`）工具必须降级、结论照常返回。
- 落 `workspace`（项目层）桌面不扫，面板不出现；要看面板落
  `global`/`shared`/`private`。总线契约本体见
  `ada_chat/docs/message-bus.md`，工具面见 [tool-bus-helper.md](tool-bus-helper.md)。

## 5. 接入并生效

1. 新建插件第一步必须 `plugin_scaffold` 生成骨架（四形态
   `shape=tool|fullstack|ui|assets`，缺省 `tool`），只改生成物；
   禁止手写目录/清单新建，尤其禁止工作区根 `plugins/<id>/` 等非扫描层
   （项目级正确路径 `<工作区>/.ada/plugins/<id>` 也经 `level=workspace`
   生成）。落点 `level` 缺省 `private`
   （机器人家目录），另有 `global`（所有机器人）/`shared`（编排名单，
   需共享开关开）/`workspace`（跟随仓库，桌面不扫、面板不出现）；
   五级全表与冲突/启停规则见技能 `references/manifest.md` §6 与
   `ada_chat/docs/plugin-levels.md`。已存在目录不覆盖；某层本会话
   不可用时工具明示报错并列可选落点，不猜路径。assets 形态的资产
   参数与占位声明口径见 §3 字段表与技能 `SKILL.md` §四。
2. 落点四层由宿主注入（`ADA_RPC_PLUGIN_DIRS`），生成即可装配、
   **不用改 preset**。只有把插件目录写进某份 preset 时才用
   `plugin_preset` / 手改 preset 的 `plugins`+`enable`/`disable`。
3. 改完先校验（命令见下）：`ada check <目录>`，有工具的再
   `--smoke`；UI/全栈发布打包另跑 `ada pack` + `ada verify`。
4. **调 `plugin_activate(dir=<目录>)` 生效**（§5.2）：运行中的机器人
   进程内动态装配，不用重启、不用改 preset；返回 `pending_consent`
   时把权限面告诉用户，等桌面插件列表行内同意后再调一次续跑
   （§5.3，agent 不能自己批准）。带面板的桌面收到激活通知后自动
   重扫挂载（通知未达时插件列表手动刷新或重启桌面也可，重启不是
   必需步骤；目录留在扫描层，重启后仍会被重新发现）。
5. 下一轮对话验证：工具下一轮可见（不在直接暴露名单时经
   `tool_find`/`tool_exec`），面板在右侧信息栏。校验命令：

```powershell
go run ./cmd/ada check <插件目录>                                  # 清单 + 声明诊断 + 编译 + 自动最小 preset 计划/能力
go run ./cmd/ada check <插件目录> --smoke <工具名> --args '<JSON>' # 真实装配并驱动一次工具调用(隔离临时工作区)
go run ./cmd/ada check <插件集合目录>                              # 逐个编译 + 整集计划(打包自检)
go run ./cmd/ada check --preset <preset>                           # 整份组合计划/能力(不拼最小集,不能冒烟)
go run ./cmd/ada plan --preset <preset>      # 清单与顺序
go run ./cmd/ada inspect --preset <preset>   # fiber / 服务 / effect / 装饰器链
go run ./cmd/ada pack <插件目录> -types                   # format 3 打包并写 ui.digest + 生成 d.ts
go run ./cmd/ada verify <插件目录>                        # 校验产物/摘要/签名
```

单目录 `ada check` 按清单 `inject`/`host` 自动拼最小 preset（必需
seam/provider + `host-modules`），并静态核对声明与源码对齐
（`host`/`hostMethods`/`ui.capabilities` 漏声明、caps 与信任不符、
技能文件缺失），问题一次汇总、给出补法；纯 UI 插件只校验清单/ui
段/能力、跳过计划。`--smoke` 用回放模型驱动一次工具调用，`--args`
必须是 JSON 对象；冒烟没有桌面宿主、也不装审批等策略插件，bus
发布失败在结果里注明属预期。退出码 0=通过、1=计划不可执行/校验
失败、2=用法错误。

## 5.1 懒激活与热重载（均已进生产宿主；文件监听未接线）

**懒激活**：清单 `activation:"on-demand"` 的插件进程启动时不挂载，
生产宿主（`platform/host/lazy`）在第一次真正消费前整批激活：
`ada agent` 在跑轮次前、`ada rpc` 在首个 `session.prompt` /
`session.inject` 前（hello 与只读查询不激活，闲置机器人只付 startup
成本）。为什么整批而不是按工具逐个：清单没有工具声明字段，宿主在插件
挂载前不知道它注册哪些工具，逐工具存根只能手抄工具名/摘要/超时，
必然漂移；整批激活保证工具索引、llm/request 注入与暴露 schema 与
全量挂载时一致，代价是首轮承担全部懒插件的挂载成本。

空闲回收保守默认：空闲满 1 小时回收、每 5 分钟检查一轮；控制请求与
工具结果会刷新活动时间，长轮次只要还在调工具就不会被回收。回收即
卸载（状态重置，见下），下一次消费自动重新激活。`ada up` /
`ada inspect` / server `/api/inspect` 只看启动形态，明示未挂载的
懒插件，不替它们付挂载成本；hello 的插件明细包含待激活插件，但其
工具明细要激活后才有。

选型红线：被 startup 插件 `inject` 依赖的服务提供者不能标
on-demand（启动会 pending 到就绪超时）；有启动期副作用（定时器、
后台 job 生命周期、投影注册）或每轮注入的插件保持 startup。内置
名单与门禁见 `platform/host/lazy` 的 `TestBuiltinOnDemandSelection`。
旧的全量挂载路径 `assemble.Up` 已删除：唯一入口是
`assemble.UpLazy`，「全部挂上」等于 UpLazy 后立刻 `Deferred.EnsureAll`。

**热重载**：`assemble.Reloader` 在同一进程内把受管插件换成新清单重装配
（`Mount` 首次挂载、`Adopt` 接管已挂载 fiber、`Reload` 换版），已由
`plugin_activate` 接线进机器人进程（批 G1，§5.2）：改完插件显式调
`plugin_activate` 即热重载。文件监听未接线，保存不自动热载。顺序固定：门禁 →
构造新版（TS 在此编译）→ 导出状态 → 拆旧装新；前三步失败旧版原样
保留，装新失败自动按旧清单回滚旧版，错误（`ReloadError`）明示失败
阶段与回滚结果。未挂载的懒插件换版走 `Deferred.ReplaceManifest`，
下一次激活按新清单装配。

**状态处置（默认重置）**：回收与重载都是「卸载旧 fiber + 挂载新 fiber」——
内存状态、监听器、effect 全部清掉，`apply` 必须可重入、无模块级状态
（§4 已有此要求）；依赖者会随之重新 `apply`，状态同样重置。
`ctx.store` / `ada:store` / `ctx.sessionStore` 是**进程内 KV，不落盘**：
随 fiber 卸载（回收/重载）一并丢弃，重启即空，不要当数据库
（限额与三者区别见技能 `references/ts-api.md` §2）。
真正跨重启持久化只有磁盘文件与 session 事件，格式变更由插件自己迁移。
Go 插件可实现可选接口 `assemble.StateExporter/StateImporter` 保留内存状态
（拆旧前导出、装新前导入）；回滚不承诺恢复拆旧前的内存状态。

**门禁不绕过**：重载走与安装/装配相同的校验——清单形状与 `host` 命名空间
词表、`caps` 与 `trust` 相容性，consent 不能覆盖校验失败。权限面
（`caps`/`host`/`hostMethods`/`ui.capabilities`/`command`/`waterfall`/`emit`）相对旧版扩大或 `trust` 变化时需要重新
consent：宿主注入的 `Gate` 必须放行，未注入时一律拒绝（fail-closed），
与安装期「声明权限需 `-yes`」同口径；权限不变/缩小免重新同意。
新版 `host` 白名单在重装配时由 loader/bridge 重新裁剪，旧白名单不残留。

## 5.2 动态装配 plugin_activate（批 G1/G2/G3）

`plugin_activate` 是独立工具（与 `plugin_preset` 分离：preset 是数据
编辑，activate 是运行时动作），登记在 tool-expose 名单。链路：

1. agent 调 `plugin_scaffold` 生成（或改完已有插件）；
2. `plugin_activate(dir=<scaffold 返回目录>)`（或 `id=`，宿主在五级
   扫描层里找；多层同名报错改传 dir）；
3. 工具经 `ada:host` invoke `plugin.activate`（plugin-helper 清单
   `host` 含 `host`、`hostMethods: ["plugin.activate"]` 方法级授权）
   到机器人进程，rpc 宿主**同进程拦截执行**（装配状态在机器人进程，
   不转发桌面）；
4. 宿主校验：落点必须在五级扫描层内（复用 placement 判定，不在层
   内拒绝并列出层目录）、清单校验、目录名与 id 一致、caps/hostMethods
   门禁与启动装配同源（`assemble.GrantManifests`）、依赖计划
   （`assemble.Plan`）；
5. 装配：新插件 adopt 进运行中装配（on-demand 登记懒激活表，空闲
   回收/再激活同口径）；已装配插件走 `Reloader` 热重载，失败回滚
   旧版保留；启动集合里未受管的先 Adopt 再 Reload；懒插件未挂载的
   换清单后 Ensure；
6. 结果状态机（`plugin_activate` 返回的 `status`，共六态）：

   | 状态 | 含义 | 谁下一步做什么 |
   |---|---|---|
   | `activated` | 新插件已 adopt 挂载（on-demand 的登记懒激活表） | 工具**下一轮对话可见**（不在 expose 名单时经 `tool_find`/`tool_exec`）；本轮不要假装能调 |
   | `reloaded` | 已装配插件经 Reloader 热重载换版（§5.1） | 同上；旧版状态已重置 |
   | `pending_consent` | 权限面相对已同意基线扩大，未装配，已落盘待同意记录 | agent 把扩大明细告诉用户，等桌面插件列表行内同意后**再调一次**续跑；不能自批、不要反复重试（§5.3） |
   | `rejected` | 用户已拒绝该权限面，未装配 | 不要再次请求；权限面变化后才可重新请求 |
   | `pending_dependency` | `inject.required` 提供者缺失，未装配、未请求同意 | 先激活缺失的提供者或修正 inject/provide，再调一次 |
   | `ui_only` | 纯 UI 插件不进 agent 装配，只登记 | 桌面收到激活通知自动重扫后出现面板；agent 侧没有工具可调 |

   校验类失败（落点不在扫描层、清单不合法、caps/hostMethods 门禁不过）
   不进状态机：直接报错并列问题，consent 不能覆盖校验失败。
   返回形状 `{status, pluginId, name, version, dir, scope,
   generation, fiberId, expansion, surface, consentPath, problems,
   warnings, notified, persistedVia, message}`（无值字段缺席；
   `expansion`/`consentPath` 是 pending/rejected 时给用户看的依据）；
   普通作者用 `plugin_activate` 工具，不要直调反向方法
   `plugin.activate`（登记机制见
   [plugin-api-reference.md](plugin-api-reference.md) §3）。

持久化口径（动态 ≠ 临时）：**不写 preset**。机器人 preset 是全机器人
共享的发布数据，外部插件本来就靠 `ADA_RPC_PLUGIN_DIRS` 注入的五级
扫描层在重启时重新发现——插件目录留在层内即重启后仍在。落点等级
决定可见范围：private 只给当前机器人，global 所有机器人，shared
编排名单，workspace 跟随仓库。用户在桌面停用的插件 agent 不能
自行重新启用（`ADA_RPC_DISABLE_PLUGINS` 停用集优先）。

通知（事件只通知、不做门禁，门禁在宿主服务方法里）：激活成功发
`topic/plugin/activated`，待同意发 `topic/plugin/consent-pending`，
正文是 JSON（pluginId/name/version/dir/scope/status/generation/
expansion/consentPath/sessionId），attrs 带 `plugin`、`status`。
桌面宿主在 bus publish 处理里识别这两个主题（批 G3，不依赖 UI 插件订阅）：activated 后重扫插件目录挂载面板、刷新插件列表并重新 hello 刷新工具明细；项目层桌面不扫，面板不挂载并明示。

已知限制（skills 不动态注入、assets 不由激活触发、文件保存不自动
热载、caps-static 未启用时新授权不灌入等）统一见 §5.4。

## 5.3 consent 记录与桌面契约（批 G2/G3）

安全红线：agent 不能自己批准自己的新插件权限。权限面 =
`caps` / `host` / `hostMethods` / `ui.capabilities` / `assets` /
`command` / `waterfall` / `emit`（事件改写与广播，下沉批0：
waterfall 能改请求/工具调用、emit 能伪造观察事件，第三方新增
任一事件触发重新同意；无记录存量插件新声明不 grandfather，
启动 gate 建 pending 禁用。内置可信件豁免口径：builtin/preset
来源随宿主发布、由 preset 分档决定装载，不走启动 gate 与动态
激活 consent；但 bridge 注册校验对一切 TS 插件生效，内置件
同样须在清单声明。Go 插件编译进宿主属可信代码，不声明 events）
（与 install consent 的 `-yes`、Reloader Gate 同一口径，三处不许漂移：
只看 caps 会让 `host:["shell"]` 或 assets 下载绕过同意）。
**扩大**指相对已同意基线（`approvedSurface`）任一类新增条目，
或 `trust` 变化；不变/缩小免问；无权限面（如纯 tool 骨架）直接
激活。扩大判定与装配同源，不靠 agent 自报。未同意时不装配，`plugin_activate` 返回 `pending_consent`
+ 扩大明细，并落盘待同意记录；用户拒绝后返回 `rejected`，
同一权限面不重复请求，权限面变化后才可重新请求。

记录文件（每机器人一份）：桌面口径
`BotDataDir(botID)/plugin-consent.json`。机器人进程推导顺序：
`ADA_RPC_PLUGIN_CONSENT_FILE`（绝对路径，桌面可显式注入）→
`ADA_RPC_SCHEDULES_FILE` 同目录 → private 层
`<botHome>/plugins` 推导 `<botHome>/data/plugin-consent.json` →
global/workspace 层 `<...>.ada/plugin-consent.json`。推导不出
位置时权限扩大 fail-closed（无权限面插件不受影响）。global/
shared 插件在不同机器人可能各问一次（记录按机器人）。

schema（version=1，records 以 pluginId+dir 为键）：

```json
{
  "version": 1,
  "records": [{
    "pluginId": "fullstack-check",
    "dir": "/abs/path/fullstack-check",
    "scope": "private",
    "name": "检查面板示例",
    "pluginVersion": "0.1.0",
    "status": "pending",
    "surface": {"host": ["host"], "hostMethods": ["bus.publish"],
                "uiCapabilities": ["host.bus.poll", "host.bus.subscribe"]},
    "approvedSurface": null,
    "expansion": ["host:host", "hostMethods:bus.publish",
                  "ui:host.bus.poll", "ui:host.bus.subscribe"],
    "requestedAt": "2026-12-25T16:37:59+08:00",
    "decidedAt": "", "decidedBy": "", "note": ""
  }]
}
```

桌面同意/拒绝只改对应记录并原子写回同一文件（临时文件+rename）：
同意写 `status:"approved"`、`approvedSurface=surface`、
`decidedAt`、`decidedBy:"desktop"`、清空 `expansion`；拒绝写
`status:"rejected"`、`decidedAt`、`decidedBy`，保留
`approvedSurface` 与被拒绝的 `surface`。不需要新传输通道：
agent 再次调 `plugin_activate` 时机器人进程重读记录续跑。
桌面 UI 是插件列表行内确认（弹窗深度 0、行内二次确认），逐条展示
`expansion` 明细而不只是插件名；待同意项读记录文件展示，桌面重启
后仍在。consent pending/rejected 的外部插件桌面不挂载面板（启动、
重扫、手动刷新同口径）：激活通知可被 agent 自己伪造，记录才是桌面
装载的门禁依据。supervisor 显式注入
`ADA_RPC_PLUGIN_CONSENT_FILE=BotDataDir(botID)/plugin-consent.json`。

启动 gate：有记录且当前权限面未被 `approvedSurface` 覆盖的
外部插件，启动装配时禁用并告警（pending/rejected 留在扫描层
不能被重启自动装配绕过；已同意后扩大同理，记录刷新为
pending）。无记录的存量外部插件（手动放置）首见面捕获为
已同意基线落盘（`decidedBy:"startup-baseline"`），本次照常
装配，此后任何权限面扩大都走 pending——手动放置即信任只认
首见面。例外：无记录且声明 `host:["brief"]`（契约修订写
能力）的插件永不 grandfather，建 pending 并禁用，桌面同意
后重启或 `plugin_activate` 续跑；新声明 brief 不能靠重启
不经同意生效。记录损坏/版本未知 fail-closed：外部插件全部
禁用并明示，文件不被静默覆盖。

桌面得知与重扫：`topic/plugin/consent-pending` 到达时重读记录
文件、在对应机器人插件列表行内展示待同意项；
`topic/plugin/activated` 到达时重扫插件目录、刷新插件列表与
工具明细，带 ui/fullstack 时装载面板。事件只是通知，门禁已在
机器人进程的 Activator 内完成，桌面不能靠事件做门禁。

## 5.4 已知限制（明示边界，不要逆向绕过）

- **新插件自带 skills 不动态注入**：`plugin_activate` 不把新插件的
  `skills` 声明注入技能表，重启机器人进程后随装配注入；桌面重扫只挂面板。
  激活成功不等于它的技能本轮可见。
- **assets 不由激活触发**：动态激活不触发 assets 下载/物化（与重启同
  口径，通用下载接线见 [install.md](install.md) §4.1）；声明了资产的
  插件在资产就位前应明确报错，不要猜宿主路径。
- **`workspace` 层桌面不扫**：项目层跟随仓库、可能来自他人，桌面不把
  仓库代码自动装进 UI；ui/fullstack 落项目层面板不出现（agent 侧工具
  照常装配）。要看面板落 `private`/`global`/`shared`。
- **procplugin 内部不对外**：无 `kind:"proc"`，sidecar 协议是宿主内部
  契约（§2），第三方进程插件未开放。
- **文件保存不自动热载**：无文件监听，改完显式 `plugin_activate`；
  Reloader 语义（门禁→构造新版→导出状态→拆旧装新、失败回滚、
  状态默认重置）见 §5.1，它已生产接线但未进内核契约 v1 冻结
  （[kernel-contract.md](kernel-contract.md) §3）。
- **面板不能直调工具**：`host.tools.*` 未实现，全栈两侧只走 bus
  通道（§4.2）；`ada:host` 的 `read`/`write`/`caps` 是宿主文件与
  能力探活面，签名见技能 `references/ts-api.md` §4。
- **preset 未启用 caps-static 时新 caps 授权不灌入**（与重启同口径），
  激活结果 `warnings` 明示；这不是激活失败。

## 6. 测试与文档（缺一不算完成）

| 交付物 | 要求 |
|---|---|
| 契约测试 | seam 提供 `seamtest`；provider 全绿 |
| 插件测试 | 行为用例（含失败/拒绝路径）+ golden（事件序列、Plan/Report） |
| 文档 | 范围、配置、事件、错误码、已知边界；内置仓插件写 `ada_go/docs/<插件 id>.md`，扫描层外部插件写插件目录自带 `README.md`（没有仓库 docs/） |
| 清单 | `plugin.json` 由 builtins-dump 生成，一致性测试通过 |
| 预算 | 单插件生产代码 ≤ 800 行（.go/.ts/.tsx 生产代码，不含测试/文档/清单；guard 自动统计的只是内置插件非测试 .go，TS 靠评审，见 ADR 0013；例外见 AGENTS §5.3） |

## 7. 硬约束（评审直接拒）

- 插件之间不 `import` 彼此的包，协作走服务或事件；
- 强制逻辑不许走事件：拒绝只能是装饰器 / guard；
- secret 不进 config、日志、事件、工具结果，按名走 `ada:secrets`；
- 不在 kernel / host 加业务特判，产品差异写进 preset；
- 禁止 `eval`、运行时 `node_modules` 解析、`.node`、`require`；第三方纯 JS 依赖只能
  在 `package.json` 声明后构建期打包进 artifact（§4.0.4）；
- 注释与文案用中文，标识符用英文；注释写「为什么」，不写「做了什么」。

## 8. 常见错误

症状表见 plugin-helper 技能 `references/pitfalls.md`（超集，含计划不可执行 `EASSEMBLEPLAN` 各类、字段非法、`EDENIED`、缺服务/pending 的对照）；本文不复述。先跑 `ada check <目录>`，它的诊断措辞就是修法。
