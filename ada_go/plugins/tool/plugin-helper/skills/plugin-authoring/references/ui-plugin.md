# UI 插件(桌面侧)

UI 插件把 `.tsx` 组件（ada_t 路线 A 受限 TSX）放进桌面宿主(`ada_chat`)的**具名槽位**。宿主掌控布局、尺寸、主题、
可用服务与事件边界;插件只声明「放哪个槽位、用哪个组件」。

> 常规 UI 插件落地：从下面第 1 节和第 5 节的表中选最近槽位与主题令牌，按 `SKILL.md` 的 TSX 示例写
> `plugin.json` + `ui/<Entry>.tsx`，在 `ada_t` 下跑 `go run ./cmd/adat plugin build <插件目录> -write`
> 和 `verify`。本文件就是宿主契约，不需要再读 `ada_chat`/`ada_t` 源码或包内编译产物。
> `adat render` 是 headless 组件渲染，不注册 `host.*` 服务；它的“服务未注册”不是装载失败。
> 装载/重装发生在桌面宿主启动、插件列表点【启用】/手动刷新，或 agent 调 `plugin_activate` 后桌面收到激活通知自动重扫时（口径单源见仓库 `ada_go/docs/plugin-authoring.md` §5.2/§5.3）；文件保存不自动热载，改完显式调 `plugin_activate`，不要为找热重载继续翻宿主实现。

## 0. 边界先说清楚

| 维度 | 本层提供 | 本层**不**提供 |
|---|---|---|
| 代码执行 | 编译期受限表达式、无 `eval`/`Function`、标签与属性白名单 | 进程级沙箱、系统调用拦截 |
| 能力 | `ui.capabilities` 白名单,`ctx.api.call` 默认拒绝 | 运行时授权弹窗(用户看到的是安装同意页) |
| 文件/网络 | **插件 JS 没有文件/网络 API**,只能经宿主暴露的服务 | 插件自带 Go 代码 |
| 隔离 | 模块名按插件前缀、组件名全局唯一、事件名加 `plugin.<id>.` 前缀 | 地址空间/内存隔离 |

一句话:**编译期安全 + 能力白名单 + 命名空间,不等于运行时权限隔离**。插件与宿主同进程同 loop。

## 1. 槽位

`ada_chat` 已注册的槽位:

| 槽位 | 位置 | 说明 |
|---|---|---|
| `panel.right` | 右侧信息栏 | 与能力面板同栏堆叠(按 `order`) |
| `chat.overlay.top_right` | 对话消息区右上角 | 浮动卡(**不进布局**,不随能力栏收起;内容宽度 288) |
| `dialog.layer` | 窗口 overlay 层 | 插件自绘模态弹窗的**常驻**槽位,每帧都画 |
| `page.main` | 主区整页 | 接管对话区,侧栏保留;需插件主动 open |
| `drawer.right` | 右侧抽屉 | 滑出、不铺遮罩、不抢主区输入;需插件主动 open |
| `sidebar.item` | 侧栏底部「插件」抽屉的「插件入口」 | 不在机器人/会话列表里 |
| `composer.action` | 输入框按钮行 | 一行动作按钮 |
| `composer.stats` | 输入框下的用量行 | 一行统计 |
| `composer.above.row` / `.left` / `.center` / `.right` | 输入框上方浮动区 | **不进布局**,浮在对话上 |
| `chat.header_action` | 会话头部 | 动作按钮 |
| `settings.tab` | 设置页 | 插件自己的页签内容 |
| `command` | 命令面板 | 命令条目 |
| `bot.menu` | 机器人右键菜单 | 声明 `{slot, component, title}`;宿主拿 `title` 画菜单项,选中后发同名事件 |

规则:**只声明槽位,不控制位置/尺寸/主题**;`width`/`height` 只是建议,宿主可忽略。
未注册的槽位会让装载失败。

## 2. 三种特殊形态

### 2.1 自绘模态弹窗(`dialog.layer`)

宿主注册一个**常驻**槽位并每帧画一次,组件在里面直接用 `<Modal>` 包住自己:

```tsx
<Modal a-model={state.open} width="560" padding="0" radius="12" background={theme.elevated}>
  <Column gap="0">
    <Row height="48" padding="0,16"><Text font-size="14" font-weight="600">我的面板</Text></Row>
    ...
  </Column>
</Modal>
```

- `open` 双向:组件置 `true` 打开;Esc / 点遮罩关闭时由 mygo 写回 `false`;
- 遮罩、居中、焦点、关闭手势由 mygo 提供;标题/内容/按钮/配色全归插件;
- 组件没打开时只产出零尺寸占位,**不要**在打开时才去注册槽位。

### 2.2 整页 / 抽屉(`page.main` / `drawer.right`)

| 槽位 | 形态 | 开 / 关 | 宿主给的逃生入口 |
|---|---|---|---|
| `page.main` | 接管右侧主区,侧栏保留 | `ctx.emitHost('page.open')` / `'page.close'` | 页顶「← 返回对话」 |
| `drawer.right` | 右侧滑出 | `ctx.emitHost('drawer.open')` / `'drawer.close'` | 抽屉标题栏「×」 |

1. **不抢占**:已被别的插件占用时,后到的 open 被拒(只打日志),用户正在看的页不会被换掉;
2. **只有占用者能关自己**:对别人的槽位发 close 无效;
3. **宿主可强制收回**:用户点逃生入口时宿主直接收回,再给插件发一次 close 让它收尾;
4. 组件照常渲染,开合由宿主决定:收到 close 要清掉内部 open 状态;
5. 与 `dialog.layer` 的分工:模态是「盖住一切、必须先处理」,整页/抽屉是「换一块区域、随时可返回」。

宿主从「插件」面板里点图标进入插件时也是这套协议:`page.main` → open page,
`drawer.right` → open drawer,**弹窗类插件**(只声明 `dialog.layer`)由宿主发 `open` 事件。

### 2.3 右侧信息栏(`panel.right`)与消息区浮动卡(`chat.overlay.top_right`)

- 宿主把卡片放进**宽度 238** 的列里:插件应让卡**填满该宽度**(`fill`),不要自定宽度;
- **没有内容时请整卡不渲染**(如 `total > 0` 才画)。宿主不会替你判断「该不该显示」;
- 一个插件最多一张卡;要多张就拆成多个插件,或在卡内自己分区。

`chat.overlay.top_right` 的卡浮在消息区右上角,不占布局、不挤动消息与输入框,
也不在右侧能力栏里(能力栏默认收起时它仍显示)。任务面板 `todo-panel` 使用这个槽位,
宿主给的浮列宽 288；组件同样应在没有内容时整卡不渲染。

## 3. 能力白名单(默认拒绝)

- `ctx.api.call(service, method, ...)` 先查 `plugin.json` 的 `ui.capabilities`;
- 命中规则:精确 `host.bots.list`,或通配 `host.*` / `host.*.append` / `*`;
- 未命中直接抛异常(JS 侧 try/catch;事件处理器里的越权进运行时日志):

```
surface: 插件 hello 无能力调用 host.secret(需在 plugin.json 的 capabilities 声明)
```

`ada_chat` 当前暴露的服务:

| 服务 | 说明 |
|---|---|
| `host.bots.list` / `host.bots.templates` | 机器人摘要、机器人模板摘要 |
| `host.sessions.list` / `host.sessions.current` | 会话摘要、当前会话 |
| `host.chat.append` | 往当前会话追加一条助手消息 |
| `host.settings.get` | 设置(脱敏,不含 API Key) |
| `host.context.insert` | 往当前回合插一段上下文(留一行注入记录) |
| `host.todo.get` | 会话计划 |
| `host.usage.get` | 本轮用量 |
| `host.mcp.get` / `host.mcp.save` / `host.mcp.test` | MCP 服务器配置与连通性探测 |
| `host.ask.pending` / `host.ask.answer` / `host.ask.cancel` | 队首提问与作答 |
| `host.schedule.get` / `.add` / `.delete` / `.toggle` / `.run` | 定时任务 |
| `host.bus.subscribe` / `host.bus.poll` | 订阅总线主题 / 拉取队列正文(全栈通道,见 `references/fullstack.md`) |
| `host.bus.publish` / `host.bus.unsubscribe` / `host.bus.list` | 发到 `topic/*` / 取消自己的订阅 / 总线诊断快照 |

宿主服务在 **JS loop 上同步执行**:只做内存级快操作。慢任务在服务内部立即返回,
再用事件把结果推回插件。

## 4. 事件

| 方向 | 写法 | 实际事件名 |
|---|---|---|
| 宿主 → 插件 | `app.EmitTo("hello", "ping", p)` ↔ 组件 `ctx.on('ping', fn)` | `plugin.hello.ping` |
| 插件 → 宿主 | 组件 `ctx.emitHost('page.open', p)` ↔ 宿主 `OnPluginEvent` | `plugin.hello.page.open` |

- `ctx.on` **自动**只订阅自己命名空间的事件;插件之间默认不能通信(需要协作由宿主中转);
- `ctx.emit` 只用于插件内部组件树(父组件),不出插件。
- **全栈数据通道**:agent 侧工具与面板之间没有直连,走宿主总线——工具
  `bus.publish` 到 `topic/<id>/result`,面板 `host.bus.subscribe` 订
  `topic/<id>/#`、收到 `bus.event` 通知后 `host.bus.poll` 拉正文。
  `pluginId` 固定写插件 id,四处声明缺一不可,完整配方见
  `references/fullstack.md`,不要另创一套。

## 5. 主题

宿主通过 `SetTheme(tokens)` 下发扁平令牌,组件用 `ctx.theme()` 读:

```ts
const theme = ctx.theme()   // { bg, panel, elevated, fg, muted, tertiary, accent, accentHover, accentBg, border, radius }
ctx.theme('fg')             // 单个令牌;缺失返回 ''
return { theme, state }
```

- 返回的是**实时只读视图**(Proxy),明暗切换后已挂载的组件立刻按新令牌换色;
- 模板里绑定：`background={theme.panel}`、`color={theme.fg}`（或显式 `a-bind:`）；
- 不要自带一套配色；`export const style` 样式令牌仍可用，令牌按组件隔离。

## 6. 已知限制

- **组件名全局唯一**:不能与宿主或其它插件重名(模板按标签名查注册表);需要前缀时用 default export 的
  `name: 'HelloCard'` 命名并在文件名/清单中保持一致（组件名必须是合法标识符，不能含点号）；
- **插件不能 Expose 自己的服务**:插件 → 宿主只走 `ctx.emitHost` 或宿主暴露的服务;
- **无运行时权限隔离**:宿主暴露的每个服务都是潜在攻击面,服务实现要自己校验输入;
- **不支持插件 HMR**:改完要 `UnloadPlugin` + 重新装载(重开窗口最省事);
- **`deps` 不自动解析**:装载顺序由宿主决定;
- 同一窗口的多个插件弹窗没有统一 z-order,由宿主与插件约定。
