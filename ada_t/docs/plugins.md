# 插件最小闭环(ada_t 作为宿主侧运行时)

> 目标:在**同一个进程**里,让第三方 `.tsx` 组件包安全地嵌进宿主界面(如 ada_chat),
> 而宿主仍然掌控布局、尺寸、主题、服务能力与事件边界。

## 0. 边界先说清楚

| 维度 | 本层提供 | 本层**不**提供 |
|---|---|---|
| 代码执行 | 编译期受限表达式、`DisableDynamicCode`(无 `eval`/`Function`)、标签/属性白名单 | 进程级沙箱、系统调用拦截 |
| 能力 | `plugin.json` 的 capabilities 白名单,`ctx.api.call` 默认拒绝 | 运行时权限弹窗/授权 UI |
| 文件/网络 | 插件 JS 没有任何文件/网络 API,只能经宿主暴露的服务 | 插件自带的 Go 代码(插件只是编译好的组件包) |
| 隔离 | 模块名按插件前缀命名、组件名全局唯一、事件名加 `plugin.<id>.` 前缀 | 地址空间/内存隔离 |
| 信任 | sha256 摘要(内部)、ed25519 签名(第三方)、宿主自定义信任策略 | 证书链/商店分发 |

一句话:**编译期安全 + 能力白名单 + 命名空间,不等于运行时权限隔离**。
插件与宿主同进程同 loop,宿主暴露的每个服务都是插件的潜在攻击面,服务实现必须自己校验输入。

## 1. 插件目录结构

```
examples/plugins/hello/
  plugin.json          # 清单(与 ada_go 共用形状)
  ui/                  # 组件(entry 与 slot 组件)
    HelloCard.tsx
    HelloSide.tsx
    util.ts            # 可选的相对导入模块
```

旧布局(组件与 `plugin.json` 同目录、没有 `kind`、`entry` 写在顶层)仍然可用:
`plugin.Load` 会把它归一成 `ui` 段(`Legacy=true`),已有插件不需要改文件。
新布局以 `kind` 是否存在为分界:带 `kind` 的清单,顶层 `entry` 是**后端入口**
(如 `plugin.ts`),组件入口在 `ui.entry`。

`plugin.json`(纯 UI 插件,最小):

```json
{
  "id": "hello",
  "name": "Hello 插件",
  "version": "0.1.0",
  "kind": "ui",
  "caps": ["ui"],
  "ui": {
    "apiVersion": 2,
    "dir": "ui",
    "entry": "HelloCard",
    "slots": [
      { "slot": "sidebar.item", "component": "HelloSide", "order": 10 },
      { "slot": "composer.action", "component": "HelloCard", "order": 10 }
    ],
    "capabilities": ["host.greet"],
    "digest": "sha256:…"
  }
}
```

全栈插件(同时有 agent 后端)用 `kind: "ts"|"go"` + 顶层 `entry` + 同一段 `ui`;
宿主侧只消费 `ui` 段,后端由 ada_go 装配。

| 字段 | 必填 | 说明 |
|---|---|---|
| `id` | ✅ | kebab-case(与 ada_go 一致),运行时用它做模块前缀与事件前缀 |
| `version` | ✅ | semver;宿主展示/升级判断用 |
| `kind` | 新清单 ✅ | `ui` / `ts` / `go`;缺省视为旧清单 |
| `ui.apiVersion` | ✅ | 目前只接受 `2`（ada_tsx 运行时；`1` 已失效） |
| `ui.dir` | 否 | 组件目录,缺省 `ui`;旧清单为 `.` |
| `ui.entry` | ✅ | 入口组件名(编译后的名字) |
| `ui.slots` | 否 | 槽位贡献:只声明 `slot` + `component`(+ 建议尺寸/order) |
| `ui.capabilities` | 否 | 宿主服务白名单 `service.method`,支持 `*`/`host.*`;**不是** ada_go 的 caps |
| `ui.digest` | 否 | `ui.manifest.json` 摘要;发布工具写,存在即校验 |
| `sha256` / `signature` | 否 | 旧清单的产物摘要与内嵌签名(兼容保留,新清单用 `plugin.sig.json`) |
| `publisher` | 否 | 发布者标识(展示/审计) |
| `deps` | 否 | 旧字段:依赖的其它插件 id(只记录,不自动解析加载顺序) |

清单解析是**严格**的:`DisallowUnknownFields`,拼错字段直接报错。

## 2. 宿主 API

```go
hostPkg, _ := adat.CompileDir("examples/plugin-host/host", "")

b := embed.New(embed.Options{Theme: tokens})
app, _ := adat.NewApp(hostPkg, adat.AppOptions{
    Backend:  b,
    SlotMode: true,          // LoadPlugin 时自动挂载槽位贡献
    Theme:    tokens,        // 插件 ctx.theme() 可读
    PluginTrust: adat.PluginTrust{
        RequirePrebuilt: true,                       // 生产:只收 ui.manifest.json
        RequireSignature: true,                      // 生产:验 plugin.sig.json
        Keys: map[string]ed25519.PublicKey{"k1": pub},
    },
})

// 1) 注册插槽(插件只能投放到已注册的槽位)
app.RegisterSlot(plugin.SlotSidebarItem)
app.RegisterSlot(plugin.SlotComposerAction)

// 2) 暴露宿主服务(插件需在 ui.capabilities 里声明 host.<method>)
app.ExposeHost("host", "bots.list", func() []Bot { ... })
app.ExposeHost("host", "chat.append", func(text string) error { ... })

// 3) 装载目录:先读 plugin.json;有 ui.manifest.json 就用预编译产物,
//    没有才按 ui.dir + entry 现场编译(仅本地开发)。
info, err := app.LoadPluginAt("examples/plugins/hello")
```

`CompilePlugin(dir)` 同样自动选择「预编译/源码」;`ParseBuilt(uiDir)` 只做产物复原,
宿主在需要自己控制编译时机时用。**随宿主二进制内置的组件包**用
`app.LoadBuiltinPlugin(pkg, man)`(跳过签名/预编译信任,仍校验清单、槽位与组件冲突);
它只适用于宿主信任的内置组件(如 ada_chat 的任务面板 `todo-panel`)。
公开类型:`PluginInfo`、`SlotView`、`PluginStats`、`PluginTrust`。
`CompileDir` / `CompilePlugin` / `PluginDigest` / `ParseBuilt` 让宿主**不必** import `internal/*`。

```go
// 4) 宿主挂槽位(在自己的 view 里挂载一次,retained)
for _, v := range app.SlotViews(plugin.SlotSidebarItem) { b.View(v.ID) }

// 5) 宿主 → 插件事件
app.EmitTo("hello", "message", map[string]any{"text": "hi"})

// 6) 插件 → 宿主事件(回调在独立 goroutine)
app.OnPluginEvent(func(pluginID, event string, payload any) { ... })

// 7) 卸载:视图回收、组件注销、实例/订阅清理
app.UnloadPlugin("hello")
```

### 状态与生命周期

```go
go func() { _ = app.Run() }()   // embed.Run 阻塞到 App.Stop;宿主主线程留给 mygo 窗口
...
_ = app.Stop()                  // 关窗时停止 JS 世界
```

`SlotMode` 与 `backend/embed`:

- `embed.Backend` 不创建原生窗口,只维护「视图 id → widget 树」;
- 宿主在**自己的** view 里调 `b.View(viewID)` 挂载一次(retained),之后树更新自动对账;
  槽位视图增删由宿主用 signal + `ui.For` 管理,`Options.OnTree` 通知树变化;
- 输入事件由控件回调经 `Dispatch → rt.Fire` 回 JS;
- `App.Apply` 的树来自 rt 的渲染 pass,经 Post 回主线程对账;
- 插件 `ctx.toast` 入队的提示由宿主经 `b.DrainToasts(viewID)` 取出并自行展示
  (embed 不会自动画,避免替宿主决定提示样式)。

## 3. 槽位(slot)

插件**只声明**投放到哪个槽位,位置/尺寸/主题/顺序由宿主决定。

标准槽位常量(`plugin` 包,宿主可注册也可自定义):

| 常量 | 值 | 典型位置 |
|---|---|---|
| `SlotSidebarItem` | `sidebar.item` | 侧栏列表条目 |
| `SlotChatHeader` | `chat.header_action` | 会话头部动作按钮 |
| `SlotComposerAction` | `composer.action` | 输入框旁动作 |
| `SlotMessageRenderer` | `message.renderer` | 消息级实例（按 key 挂载，props 携带消息数据） |
| `SlotSettingsTab` | `settings.tab` | 设置页签 |
| `SlotCommand` | `command` | 命令面板条目 |
| `SlotWindowMain` | `window.main` | 宿主另开原生窗口（由 ada_chat 注册并实现） |

`SlotViews(slot)` 返回该槽位的视图(按 `slot`、`order`、`id` 排序),宿主逐条 `Draw`。
贡献里的 `width`/`height` 只是**建议**,宿主可忽略。

需要「一条数据一个实例」的槽位（消息级渲染）用 `MountSlotInstance(slot, key, props)`：
同一个组件的每个 key 是独立实例，`props` 作为根组件属性，由宿主决定画在哪；
这些实例**不进 `SlotViews`**，调用方持有 ID 并用 `UnmountSlotInstance` 回收，
插件卸载时按 owner 自动清理。

宿主也可以注册自己的扩展点位;ada_chat 目前有 `panel.right`、`dialog.layer`、`composer.above.left` / `.center` / `.right` / `.row`(输入框上方浮动区,
不占布局)、`message.renderer`(按消息挂实例,props 带 `messageId` / `role` / `review`)、
`chat.overlay.top_right`(对话消息区右上角浮动卡,不占布局)
与 `bot.menu`(机器人右键菜单项,选中后以同名事件把机器人摘要交给插件)。

### 自绘模态弹窗(宿主的常驻槽位)

宿主可以注册一个**常驻**槽位(例如 ada_chat 的 `dialog.layer`)并常驻挂载;插件组件
在里面直接用 `<Modal>` 包住自己的弹窗:

```tsx
<Modal a-model={state.open} width="560" gap="0" padding="0" radius="12"
       background={theme.elevated}>
  <Column gap="0">
    <Row height="48" padding="0,16">
      <Text font-size="14" font-weight="600">MCP 服务器</Text>
    </Row>
    ...标题栏、表单、底部按钮都归插件...
  </Column>
</Modal>
```

- `open` 与 `AlertDialog` 一样双向:组件置 `true` 打开;用户按 Esc 或点遮罩关闭时由
  mygo 写回 `false`,经 `change` 事件回到组件(不会被尚未回传的旧值重开)。
- 遮罩、居中、焦点与关闭手势由 mygo 提供;标题/内容/按钮/主题全归插件。
- `Modal` 的布局属性与 `Column` 相同。面板默认是 mygo 素样式,插件用
  `background`/`radius`/`padding`/`gap` 调成宿主对话框的外观(例如
  `padding="0" radius="12" background={theme.elevated}`),与宿主对话框保持一致。
- 宿主必须**常驻挂载**这个槽位(不能只在“打开时”挂),否则插件没有渲染入口;组件没打开时
  只产出零尺寸占位。
- 插件树更新后宿主要在 UI 线程请求重绘;`backend/embed` 可用 `Options.OnTree` 收到通知。
- 同一窗口的多个插件弹窗没有统一 z-order/单实例约束,由宿主与插件约定(见 ada_chat
  `chat-mcp`)。

## 4. 能力白名单(默认拒绝)

- 插件组件里的 `ctx.api.call(service, method, ...)` 先查 `plugin.json` 的 `capabilities`;
- 命中规则:精确 `host.bots.list`,或通配 `host.*` / `host.*.append` / `*`;
- 未命中直接抛异常(JS 侧 `try/catch`;事件处理器里的越权会进运行时日志):

  ```
  surface: 插件 hello 无能力调用 host.secret(需在 plugin.json 的 capabilities 声明)
  ```

- `app.HostCapabilities()` 返回已暴露的 `service.method`,宿主可据此生成插件文档或校验清单。

宿主服务在 **JS loop** 上同步执行:只适合内存级快速操作;慢任务在服务内部立即返回,
再用 `app.EmitTo` 把结果推回插件。

## 5. 事件命名空间

| 方向 | 写法 | 实际事件名 |
|---|---|---|
| 宿主 → 插件 | `app.EmitTo("hello", "ping", p)` ↔ 插件 `ctx.on('ping', fn)` | `plugin.hello.ping` |
| 插件 → 宿主 | 插件 `ctx.emitHost('command', p)` ↔ 宿主 `OnPluginEvent` | `plugin.hello.command` |

- 插件里的 `ctx.on` **自动**只订阅自己命名空间的事件,宿主 `app.Emit("ping", ...)` 不会串到插件;
- 插件之间默认不能通信(各自前缀不同);需要协作时由宿主做中转;
- `ctx.emit`(父组件)→ 用于插件内部组件树,不出插件。

## 6. 主题

宿主通过 `SetTheme(tokens)` 下发设计令牌,插件用 `ctx.theme()` 读取:

```js
const theme = ctx.theme()      // { bg:'#f5f5f6', panel:'#ffffff', fg:'#1b1b1e', ... }
ctx.theme('fg')                // 单个令牌;缺失返回 ''
return { theme, state }        // 模板里 color={theme.fg} / background={theme.panel}
```

`ctx.theme()` 返回的是**实时只读视图**(Proxy),不是拷贝:组件在 `setup` 里保存的
`theme` 在后续 `SetTheme`(首帧同步、明暗切换)之后仍能读到新值。`SetTheme` 会顺带
触发一次重渲染,所以明暗切换后已经挂载的组件(包括打开的弹窗)立即按新令牌换色,
不必等下一次状态写入。宿主应在创建 `adat.App` 时通过 `AppOptions.Theme` 注入初始令牌;
只在启动后 `SetTheme` 的话,组件首帧拿到的仍是空表,背景/边框这类绑定会渲染成透明。

```tsx
<Column background={theme.panel} radius="6">
  <Text color={theme.fg}>…</Text>
</Column>
```

ada_chat 可把 ada_t/lobe 的令牌直接映射成扁平表,插件就不需要自带一套配色。
`export const style` 仍然可用(令牌按组件隔离)。

ada_t 自带该映射:`ada_t/lobe`.`Theme.FlatTokens(dark)` 产出完整令牌表,
`ApplyFlat(app, dark)` 下发到 `adat.App.SetTheme`;原生渲染同源应用 lobe 主题(令牌自维护于 ada_t/lobe)。

完整键集合:

| 类别 | 键 | 说明 |
| --- | --- | --- |
| 表面 | `dark` `bg` `panel` `elevated` `fillHover` `fillSelected` `border` `divider` `controlBorder` `controlBorderHover` | `dark` 是布尔,其余为 `#rrggbb`。`bg`=侧栏/凹面,`panel`=主区,`elevated`=浮层;`fillHover`/`fillSelected` 是行悬停/选中一档灰;`border`/`divider` 是发丝线;`controlBorder*` 是输入框等控件边界(比发丝线深,皮肤感知) |
| 实心 | `solid` `solidHover` `solidActive` `solidText` | 中性实心主按钮组:主操作用实心,不用强调色块;`solidText` 是实心底上的前景 |
| 文字 | `fg` `muted` `tertiary` | 正文 / 次级 / 三级;小字优先用 `muted` |
| 强调 | `accent` `accentHover` `accentBg` `accentText` `accentInk` `accentInkHover` `accentInkActive` | 当前主色调(默认靛蓝,可在设置里选赤陶/蓝/紫罗兰/青碧/松绿/琥珀/玫红;皮肤包为作者色)。`accentBg` 是主色淡底,`accentText` 是 accent 填充上的前景,`accentInk*` 是强调色作文字/链接/图标时的可读档——链接与行内动作文字用 `accentInk`,不要拿 `accentText` 当文字色 |
| 语义 | `error` `errorText` `errorBg` `success` `successText` `successBg` `warning` `warningText` `warningBg` `info` `infoText` `infoBg` | 标签/错误文字用 `*Text`,`*Bg` 是容器底;状态色只表语义 |
| 间距 | `spaceXS` 2 · `spaceSM` 4 · `spaceMD` 6 · `spaceLG` 8 · `spaceXL` 12 · `space2XL` 16 | 数值,用于 `gap`/`padding` |
| 字号 | `fontCaption` 12 · `fontLabel` 13 · `fontBody` 14 · `fontPageTitle` 15 · `fontTitle` 16 · `fontHeading` 18 | 数值。插件界面:标题 15/600(`fontPageTitle`),正文 13(`fontLabel`),次要 11–12 |
| 圆角 | `radius` `radiusSM` `radiusMD` `radiusLG` `radiusDialog` 12 | 前四项是主题值(原生外观上限 6);`radiusDialog` 12 只给 Modal 弹窗 |

**不要在 `.tsx` 组件里硬编码颜色,也不要写回退色**:宿主保证整表下发
(首帧注入 + 明暗/皮肤切换重下发),错误用 `theme.errorText`、警示用
`theme.warningText`、信息/宿主态用 `theme.info`/`theme.accentInk`。
`theme.x || '#……'` 这类回退只会掩盖令牌缺失并在暗色下串色,评审直接打回:

```tsx
<Text a-if={state.error !== ''} color={theme.errorText}>
  {state.error}
</Text>
```

### 插件界面共享样式约定(与主页面同一套令牌)

- **骨架**:整页(`page.main`)页头与返回栏由宿主画,插件不要再画同名大标题;
  内容区直接铺在 `panel` 上,分区靠发丝线(`divider`)与留白,不套卡片、
  不出现「外框卡 → 分区卡 → 行卡」三层嵌套。
- **列表**:行式列表——一行一个条目(状态点 + 13/600 名称 + 次要说明 +
  右侧行内动作),行间发丝线;悬停 `fillHover`,选中 `fillSelected`,
  不用描边卡片逐行装框。动作文字用 `accentInk`,危险动作才用语义色。
- **表单**:字段标签 13/600,说明 12 `tertiary`;二选一/模式切换用
  `Segmented` 分段控件,不用 `Tabs`;主操作 `PrimaryButton`(中性实心),
  次操作 `Button`。令牌/密码类输入用 `TextInput password` 掩码,
  旁置「显示/隐藏」切换。
- **圆角与阴影**:控件/行/浮层圆角 ≤6,Modal 弹窗 12;阴影只给浮层
  (弹窗、悬浮面板、宠物),整页与行内元素不加阴影。宠物是唯一保留
  大圆角观感的例外。
- **颜色纪律**:中性灰阶 + 单一强调色;强调色只绑链接/选中/进行中等
  小信号,不整行染色、不做大面积底。状态点/状态文字用语义色。

## 7. 信任与安装

### 内部插件(随宿主发布)

```sh
adat plugin build examples/plugins/hello -write   # 编译 ui/ + 写 ui.digest
adat plugin show  examples/plugins/hello          # 查看清单
adat plugin verify examples/plugins/hello/ui      # 校验预编译产物摘要
```

`plugin build` 对新清单会把 plan/module/style/i18n 与 `ui.manifest.json` 写进 `ui/`,
发布包可以只带产物;旧清单仍只写回 `sha256`。

宿主侧:

```go
adat.AppOptions{PluginTrust: adat.PluginTrust{RequirePrebuilt: true}}
```

摘要不符/缺失会在 `LoadPlugin` 阶段被拒绝(不进入 JS 世界)。

### 第三方插件(签名)

```go
// 发布端(ada_go install / 发布工具):
//   原文 = "ada-plugin-v2\n" + plugin.json 原文 + "\n" + sigDigest
//   sigDigest = ada_plugin.PayloadDigest(backendDigest, uiDigest, extrasDigest)
//   plugin.sig.json = { keyId, algo, signature, digest: sigDigest }

// 宿主:keyring + 生产信任策略
adat.AppOptions{PluginTrust: adat.PluginTrust{
    RequirePrebuilt:  true,
    RequireSignature: true,
    Keys:             map[string]ed25519.PublicKey{"k1": pub1},
}}
```

- 纯 UI 插件与全栈插件都用同一条消息;桌面不重算后端摘要,只信签名里的 `digest`(纯 UI 插件另重算 UI+附加文件分量核对)。附加文件定义见 ada_go/docs/install.md §2。
- 旧清单的内嵌 `signature`(对 `sha256` 字符串签名)仍支持(`PublicKeys`),逐步弃用。
- 签名覆盖清单原文与组合摘要,所以**能力白名单也随摘要一起受保护**——改清单必须重算摘要并重新签名。

### 安装索引(桌面信任的优先来源)

`ada install` 会把安装期验签结论写进安装根的 `index.json`(trust/signed/digest)。
桌面用 `adat.ReadInstallIndex(root)` 读它,填进 `PluginTrust.Index`:

```go
recs, found, err := adat.ReadInstallIndex(installRoot) // found=false:该根没有索引
adat.AppOptions{PluginTrust: adat.PluginTrust{Index: recs}}
```

- 有索引时**直接采信**:不再读 keyring 自己推 rank(桌面本来也没有发布者公钥),
  但仍做一次摘要交叉核对——索引与清单对同一条安装记录给出不同摘要就拒绝。
- 未列入索引的插件仍走 `RequireSignature`/`Keys`/`PublicKeys` 规则(手工投放的开发模式)。
- 没有 `index.json` 的根退化为原策略,宿主应打一条日志说明「未经安装索引验签」。
- `PluginInfo` 增加 `Trust`/`Signed`,取自索引结论;内置包(`LoadBuiltinPlugin`)标 `builtin`。

### 默认拒绝清单

- 插件没有文件/网络 API(JS 侧不存在 `require('fs')`/`fetch`);
- 未声明的宿主服务一律拒绝;
- 未注册的槽位拒绝装载;
- 组件名与已装载组件冲突拒绝装载;
- `RequirePrebuilt`/`RequireSignature` 下:没有 `ui.manifest.json`、`ui.digest` 不符或验签失败都拒绝(不回退源码)。

## 8. 嵌入 ada_chat(宿主侧接入清单)

ada_chat 是独立的 Go module,接入步骤:

1. **统一依赖版本**:ada_t 使用 `mygo v1.0.0-beta.17`(retained API);ada_chat 必须同一版本(否则 `go mod` 只能选一个,`ui` API 可能不兼容)。
2. `go.mod` 加 `require github.com/issueye/ada_t <version>` 与 `require github.com/issueye/ada_plugin <version>`;
   同仓库开发时用 `replace ... => ../ada_t`、`../ada_plugin`(ada_chat 当前就是这样接的)。
3. 在 ada_chat 的 `internal/plugins` 里建 `*adat.App`:
   - `backend/embed` + `SlotMode: true`;`PluginTrust` 来自 `ADA_CHAT_PLUGIN_KEYS`(可选);
   - 注册槽位:`sidebar.item`、`chat.header_action`、`composer.action`、`settings.tab`、
     `command`、`message.renderer`(消息级实例见 `MountSlotInstance`);
   - 暴露服务(命名空间化,而不是共享一个 `Expose`):
     `host.bots.list` / `host.bots.get`、`host.sessions.list`、
     `host.messages.history` / `host.chat.append`、`host.settings.get`。
   - 扫描根:`ADA_CHAT_PLUGINS` → 安装根(`ADA_CHAT_INSTALL_ROOT` 或包内 `data/plugins`)→
     用户配置 → cwd/`plugins` → exe 旁`plugins`;没有 `ui` 段的目录直接跳过。
4. 把 ada_chat 现有 `ui.Context` 的绘制点改成:
   原生控件(侧栏/输入框/标题)照旧,插件贡献的位置调 `embed.View(view.ID)` 挂载;
   侧栏列表项、输入框旁动作、设置页签都可以这样插入。
5. 主题:把 ada_t/lobe 的令牌映射成扁平表,`adat.NewApp(..., Theme: tokens)`;
   或直接用 `ada_t/lobe`.`Default().ApplyFlat(app, dark)` / `FlatTokens(dark)`。
6. 生命周期:ada_chat 关闭时 `app.Stop()`;插件变化时 `UnloadPlugin` + `LoadPluginDir` 重装
   (插件不参与主包 HMR)。

过渡方案(如果暂不想改主窗口):先用 ada_chat 已有的子窗口/浮动面板承载插件窗口
(`mygoui.New()` + `App.Window`),槽位能力先不接;等主窗口改造完再切 `embed`。

## 9. 已知限制(本层承诺之外)

- **组件名全局唯一**:插件组件不能与宿主或其它插件重名(模板按标签名查注册表);
  需要命名冲突时,用 `<meta name="HelloCard">` 手工前缀。
- **插件不能 Expose 自己的服务**:插件 → 宿主只走 `ctx.emitHost` 或宿主暴露的服务;
  插件之间无直接调用。
- **`deps` 不自动解析**:宿主决定装载顺序;循环依赖由宿主负责。
- **旧清单迁移**:没有 `kind` 的清单按旧布局(组件与 `plugin.json` 同目录)处理;
  要换成新布局,把组件移进 `ui/`、加 `kind` 与 `ui` 段即可。
- **预编译优先**:目录里有 `ui.manifest.json` 就只信产物,`RequirePrebuilt`/`RequireSignature` 下不回退源码;
  产物被改即 `EUIARTIFACT`。
- **插件 HMR 不支持**:改插件后 `UnloadPlugin` + `LoadPluginDir`(主包 HMR 不受影响)。
- **无运行时权限隔离**:见 §0;宿主暴露的服务必须自己做输入校验与限流。
- **`LoadPlugin` 失败回滚是尽力而为**:组件注册表会清理,但 JS 侧已创建的实例由
  `unregisterComponents` 兜底。

## 10. 验收(仓库内测试)

用例在代码中。
