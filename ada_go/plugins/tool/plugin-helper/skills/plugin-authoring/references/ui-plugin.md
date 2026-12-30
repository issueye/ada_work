# UI 插件(桌面侧)

UI 插件把 `.tsx` 组件（ada_tsx 真 TSX，`ui.apiVersion: 2`）放进桌面宿主(`ada_chat`)的**具名槽位**。宿主掌控布局、尺寸、主题、
可用服务与事件边界;插件只声明「放哪个槽位、用哪个组件」。

> 常规 UI 插件落地：**先 `plugin_scaffold shape=ui`(或 `fullstack`)生成骨架再改生成物**，
> 禁止手写目录/`plugin.json` 新建(落点与形态选择见 `SKILL.md` §一/§四)；
> 从下面第 1 节和第 5 节的表中选最近槽位与主题令牌，改生成物里的
> `ui/<Entry>.tsx` 与清单。`ada check` 静态校验作者面与能力对齐；
> 发布打包用 `ada pack` 产 format 3 产物（可签名），源码形态靠
> `plugin_activate`+桌面重扫按源码装载（口径单源见 `SKILL.md` §六.3）。
> 本文件就是宿主契约，不需要再读 `ada_chat` 源码或包内编译产物。
> 装载/重装发生在桌面宿主启动、插件列表点【启用】/手动刷新，或 agent 调 `plugin_activate` 后桌面收到激活通知自动重扫时（口径单源见仓库 `ada_go/docs/plugin-authoring.md` §5.2/§5.3）；文件保存不自动热载，改完显式调 `plugin_activate`，不要为找热重载继续翻宿主实现。

## 0. 边界先说清楚

| 维度 | 本层提供 | 本层**不**提供 |
|---|---|---|
| 代码执行 | 完整 TS/JSX,安全面 deny-by-default:内存/超时限额(按信任等级)、`eval` 关、能力开关(toast/shortcut/theme/clipboard/openURL 按信任裁剪)、模块路径根包含 | 进程级沙箱、系统调用拦截 |
| 能力 | `ui.capabilities` 白名单,`host.dispatch` 逐调用复核、默认拒绝 | 运行时授权弹窗(用户看到的是安装同意页) |
| 文件/网络 | **插件 JS 没有文件/网络 API**,只能经宿主暴露的服务 | 插件自带 Go 代码 |
| 隔离 | 每插件独立运行时 realm、事件名加 `plugin.<id>.` 前缀、dispatch 调用方 Go 侧绑定不可伪造 | 地址空间/内存隔离 |

一句话:**限额 + 能力白名单 + 命名空间,不等于运行时权限隔离**。插件与宿主同进程。

## 1. 槽位全集(18 个)

`ada_chat` 已注册的槽位(声明未注册的槽位会让装载失败):

| 槽位 | 位置 | 形态 / 打开方式 |
|---|---|---|
| `panel.right` | 右侧信息栏 | 卡片堆叠(按 `order`);根节点填满宿主列宽,**不要写死宽度**(列宽随窗口形态变);一插件一卡;空状态分工见 §2.3 |
| `chat.overlay.top_right` | 对话消息区右上角 | 浮动卡(不进布局,宿主浮列宽 360、窄窗收窄);无内容整卡不渲染(ambient 卡,见 §2.3) |
| `dialog.layer` | 窗口 overlay 层 | 自绘模态常驻槽位,每帧都画;`onEvent('plugin.<id>.open')` 打开自己(§2.1) |
| `page.main` | 主区整页 | 接管对话区;`hostEvents.emit('page.open'/'page.close')`,单占用(§2.2) |
| `drawer.right` | 右侧抽屉 | 滑出;`hostEvents.emit('drawer.open'/'drawer.close')`,单占用(§2.2) |
| `window.main` | 独立原生窗口 | 托盘点开/聚焦;收到 `open` 刷新,`window.close` 停轮询;关窗不卸载 |
| `window.pet` | 桌面宠物窗口 | 宠物组件;与浮卡实例经 `host.pet.get/set` 共享状态(专用) |
| `message.renderer` | 每条助手消息下方 | 每消息一实例,props=`{messageId, role, review, execMode, kind, brief?}`(模式投影见 §3.1);无内容整块不渲染(见 §2.3) |
| `sidebar.item` | 侧栏底部「插件」抽屉的「插件入口」 | 入口行;不在机器人/会话列表里 |
| `composer.action` | 输入框按钮行 | 一行动作按钮 |
| `composer.above.row` | 输入框上方浮动区整行 | 不进布局,浮在对话上 |
| `composer.above.left` / `composer.above.center` / `composer.above.right` | 输入框上方浮动区左/中/右段 | 同上 |
| `chat.header_action` | 会话头部 | 动作按钮(注意不是 `chat.header`) |
| `settings.tab` | 设置页 | 插件自己的页签内容 |
| `command` | 输入区「+」指令面板 | 声明 `{slot, component, title, description?, order?}`;宿主与内置指令统一画菜单,选中后发 `command` 事件(§2.4) |
| `bot.menu` | 机器人右键菜单 | 声明 `{slot, component, title}`;选中后宿主发 `bot.menu` 事件 |

规则:**只声明槽位,不控制位置/尺寸/主题**;`slots[].width/height`
只是建议,宿主可忽略;`order` 决定同槽位内排序,`title` 是展示名。
组件约束:组件名全局唯一且是合法标识符(不能带点);无模块级状态
(状态放组件函数内的 reactive/signal);样式用主题令牌(§5),不自带配色;
字号不小于 12。语法细节见 `references/tsx.md`。

## 2. 三种特殊形态

### 2.1 自绘模态弹窗(`dialog.layer`)

宿主注册一个**常驻**槽位并每帧画一次,组件在里面直接用 `<Modal>` 包住自己:

```tsx
<Modal open={state.open} onChange={(open) => { state.open = open }}
  style={{ width: 560, padding: 0, borderRadius: 6, background: theme().elevated }}>
  <Column style={{ gap: 0 }}>
    <Row style={{ height: 48, padding: "0,16" }}>
      <Text style={{ fontSize: 14, fontWeight: 600 }}>我的面板</Text>
    </Row>
    ...
  </Column>
</Modal>
```

- `open` 双向:组件置 `true` 打开;Esc / 点遮罩关闭时由 mygo 写回 `false`;
- 遮罩、居中、焦点、关闭手势由 mygo 提供;标题/内容/按钮/配色全归插件;
- 组件没打开时只产出零尺寸占位,**不要**在打开时才去注册槽位;
- **全局单开排队**:宿主弹窗与全部插件 `Modal`/`AlertDialog` 同一队列,
  同一时刻只开一个(深度≤1)。已有弹窗开着时置 `open=true` 不会叠加,
  而是排队,当前关闭后依次打开;排队期间 `onChange(true)` 已回调、
  面板稍后出现,置回 `false` 可撤下排队申请。破坏性确认/审批/提问
  排队优先于普通弹窗,但不抢占已打开的弹窗。不要靠叠第二层弹窗做
  确认——同弹窗内页内展开或先关再开。

### 2.2 整页 / 抽屉(`page.main` / `drawer.right`)

| 槽位 | 形态 | 开 / 关 | 宿主给的逃生入口 |
|---|---|---|---|
| `page.main` | 接管右侧主区,侧栏保留 | `hostEvents.emit('page.open')` / `'page.close'` | 页顶「← 返回对话」 |
| `drawer.right` | 右侧滑出 | `hostEvents.emit('drawer.open')` / `'drawer.close'` | 抽屉标题栏「×」 |

1. **不抢占**:已被别的插件占用时,后到的 open 被拒(只打日志),用户正在看的页不会被换掉;
2. **只有占用者能关自己**:对别人的槽位发 close 无效;
3. **宿主可强制收回**:用户点逃生入口时宿主直接收回,再给插件发一次 close 让它收尾;
4. 组件照常渲染,开合由宿主决定:收到 close 要清掉内部 open 状态;
5. 与 `dialog.layer` 的分工:模态是「盖住一切、必须先处理」,整页/抽屉是「换一块区域、随时可返回」。

宿主从「插件」面板里点图标进入插件时也是这套协议:`page.main` → open page,
`drawer.right` → open drawer,**弹窗类插件**(只声明 `dialog.layer`、无
page/window/drawer)由宿主统一发 `plugin.<id>.open` 事件,组件收到后打开
自己的 `<Modal>`(无内容可开时应 toast 明示,不要让点击无反应)。
入口不止抽屉一条:插件列表行内「打开」与输入区指令面板「打开<插件名>」
走同一进入协议;随对话类(overlay/renderer 等无直达落点)磁贴念
「查看详情」进列表行。命名三处统一:清单 `name`、槽位 `title` 与
抽屉/列表展示名应是同一个用户能认的名字,`description` 写一句用途。

**Esc 与停用去向**:Esc 优先级为启动器抽屉 > 右侧插件抽屉 >
插件整页/插件列表返回对话,弹窗开着时 Esc 归弹窗。停用单个槽位或
整体停用时,正占整页/抽屉的宿主同步收回 owner 并发 close 事件,
`window.main` 独立窗口一并关掉,`window.pet` 隐藏且展开态归零;
未声明/已停用槽位的插件发 `page.open`/`drawer.open` 会被宿主拒绝,
不造空白页。`message.renderer` 多插件按 `order`+插件 id 稳定排序,
单插件高度预算 160px,超高宿主裁剪。`ada check` 查槽位名(不在
18 槽全集内拦截)、`window.pet` 第三方声明(专用槽,拦截)、
page/window/drawer/command/bot.menu/settings.tab 缺 `title`(警告)、
清单 width/height 超槽位预算(overlay 360/drawer 600/renderer 高
160/dialog 宽 760,警告)。

### 2.3 右侧信息栏(`panel.right`)与消息区浮动卡(`chat.overlay.top_right`)

- 宿主列宽随窗口形态变(停靠列/覆盖侧页):插件应让卡**填满宿主宽度**(不写死 width),不要写死任何像素宽度;
- 一个插件最多一张卡;要多张就拆成多个插件,或在卡内自己分区。
- **空状态分工(单源,别把两种口径混用)**:宿主不会替你判断「该不该
  显示」,按插件性质二选一——

  | 性质 | 没内容时 | 例 |
  |---|---|---|
  | 随数据出现的 ambient 提示:有数据才有意义,没数据出现就是噪声 | **整卡不渲染**(用 `<Show when={total > 0}>` 包住内容) | `chat.overlay.top_right` 任务浮卡、`message.renderer` 回顾行、只在非零时有意义的统计徽标 |
  | 用户显式安装的面板/入口:用户要靠它知道功能在、怎么触发、结果在哪看 | **整卡常驻+空状态文案**(写清怎么产生第一份内容) | 全栈检查面板(scaffold 生成,「还没有结果:让机器人跑一次 <工具>」)、纯 ui 卡片、整页/抽屉里的列表空态 |

  判断句:没内容时用户需不需要知道它在、怎么触发?需要 → 常驻空
  状态;不需要、只会占地方 → 整卡不渲染。`panel.right` 两种都可能,
  按上表选,不是槽位一刀切。

`chat.overlay.top_right` 的卡浮在消息区右上角,不占布局、不挤动消息与输入框,
也不在右侧能力栏里(能力栏默认收起时它仍显示)。任务面板 `todo-panel`、回顾
`review-panel` 与第三方 ambient 卡同列按 `order` 绘制,宿主浮列宽 360(窄窗
收窄);ambient 卡没有内容时整卡不渲染。唯一例外是内置宠物 `pet-buddy` 的
主窗卡随轮次详情状态卡段展示(桌面宠物独立窗常驻),第三方不要照它预期落点。

### 2.4 输入区指令(`command`)

插件往输入框附件旁「+」指令面板贡献一条指令,声明形态与
`bot.menu` 一致(清单声明 + 事件回调),宿主统一画菜单:

```json
"ui": { "slots": [
  { "slot": "command", "component": "ExportCmd",
    "title": "导出当前会话", "description": "把当前会话导出为 Markdown", "order": 10 }
] }
```

```tsx
import { onEvent } from "mygo/go"

export default function ExportCmd() {
  onEvent("plugin.<插件 id>.command", (payload: any) => {
    // payload = { component: 'ExportCmd', session: {id, botId, execMode, kind, brief?} }
    if (payload.component !== "ExportCmd") return
    // 执行:开自己的 dialog.layer/page.main,或 host.dispatch 调 host.* 服务
  })
  return null
}
```

规则:

- `title` 是菜单文案(≤60 字,缺省用组件名),`description`
  是说明行(≤120 字,缺省宿主用「插件 <id>」兜底;有说明时
  宿主仍在行尾标来源插件);`order` 决定插件指令之间排序,
  内置指令恒在前,插件不能改序/抢位;
- 组件本身**不渲染**(占位,同 `bot.menu`):真正界面放
  `dialog.layer`/`page.main`/`drawer.right`,回调里打开;
  一个插件多条指令就声明多个 `command` 槽位(组件可共用,
  靠 `payload.component` 分流);
- 键盘上下/回车/Esc、窄窗、单层浮层都由宿主面板统一处理;
  触发失败宿主 toast 明示,成功 toast 报已触发——执行结果
  由插件自己的界面或收件箱(§3.2)反馈,不要指望面板替你
  展示进度;
- `hostEvents.emit('command', …)` **不受支持**(command 是宿主
  →插件的回调,不是插件→宿主事件),发了只会在宿主日志里被明示拒绝;
- 指令贡献是权限面:新增/改标题相对已同意基线算扩大,
  consent 重新问(见 SKILL §六.4),agent 不能自批。

### 2.5 状态与确认口径(带页面插件统一)

- **首帧不假空**:数据回来前显「正在读取…」,空态文案只在确认空时出现;
  `loaded` 前主控件 `disabled`,不让用户点到靠报错兜底的按钮。加载中/
  加载失败/宿主未建实例是三态,文案分明,失败给重试入口。
- **busy/disabled 防重复**:每个异步动作有 busy 键,入口先守卫重入,
  触发控件同步 `disabled={busy}` 并改文案(「保存中…」);行内文字动作
  同样带 `disabled`。连点不重复添加/发布/发送/触发。
- **错误贴触发点**:校验与动作错误就地贴表单或该行,不只报页顶;
  页顶只留读取失败。结果本身是内容时(测试结果、试搜命中)行内展示。
- **成功反馈统一 toast**:动作成功 `toast(...)` 一份,不与行内绿字/
  状态行双份;刷新等结果回来才报成功,失败不假报。
- **危险动作内联确认**:删除/发布/结束进程/关窗/跑含写操作脚本等
  先原地武装「确认X/取消」(写明后果,约 15 秒过期,改输入即解除),
  不一击落盘、不叠弹窗(深度 ≤1);已有确认弹窗时按钮用动作动词,
  不用泛称「确定」。
- **提问类弹窗**:打开落焦首选项或自由输入框(`autoFocus` 支持动态
  布尔,如 `autoFocus={opt.id === opts[0].id}`);已答时 Esc/遮罩先
  内联确认放弃;超时显倒数秒数,排队期间照走。

## 3. 能力白名单(默认拒绝)

- `host.dispatch("host.<服务>.<方法>", ...)` 先查 `plugin.json` 的 `ui.capabilities`(宿主逐调用复核,调用方身份 Go 侧绑定不可伪造);
- 命中规则:精确 `host.bots.list`,或通配 `host.*` / `host.*.append` / `*`;
- 未命中 Promise reject(JS 侧 `.catch`/`try await`;事件处理器里的越权进宿主日志)。`ada check` 静态核对 dispatch 字面量与声明对齐,漏声明在校验期就点名。

`ada_chat` 当前暴露的服务全集。分级:**通用**=普通插件可声明使用;
**专用**=内置插件的通道,声明了能调但形状随内置插件演进,新插件不要
依赖(登记在这里是为了声明时能查合法值、拼错能对照)。调用写法:
`await host.dispatch("host.sessions.current")`——dispatch 一律异步,
初始状态为空、数据到了再填;方法名即能力名。

通用:

| 服务 | 参数 | 返回 |
|---|---|---|
| `host.bots.list` | — | `[{id,name,state,workspace,resolved,model,defaultExecMode}]`(模式投影见 §3.1) |
| `host.bots.templates` | — | `[{key,name,description,permission,model}]` |
| `host.sessions.list` | — | `[{id,title,preview,unread,botId,execMode,kind,brief?}]`(模式投影见 §3.1) |
| `host.sessions.current` | — | `{id,title,preview,unread,botId,execMode,kind,brief?}`(无会话时 id=0) |
| `host.chat.append` | `text: string` | bool;往当前会话追加一条助手消息,空文本报错 |
| `host.chat.send` | `{botId, text}` | 发送结果;给指定机器人发消息 |
| `host.chat.read` | `{botId, sessionId?, allSessions?}` | 最近消息;sessionId=0 取最近会话 |
| `host.settings.get` | — | `{name,enterToSend,provider,model,endpoint}`(脱敏,不含 API Key) |
| `host.context.insert` | `{sessionId, text, source}` | bool;往当前回合插上下文并留注入记录 |
| `host.inbox.record` | `{pluginId, kind, key?, title, detail?}` | `{recorded, kind, key}`;里程碑进收件箱(§3.2) |
| `host.report.section` | `{pluginId, title, lines}` | `{recorded, sections, turn}`;本轮汇报加一段(§3.3) |
| `host.preamble.register` | `{pluginId, name, band, modes, order?}` | bool;注册 preamble 段声明(§3.4) |
| `host.preamble.set` | `{pluginId, name, sessionId?, text}` | bool;预提交 preamble 段文本(§3.4) |
| `host.todo.get` | — | `{sessionId,title,done,total,steps:[{content,status,...}]}` |
| `host.usage.get` | — | `{active,sessionId,inputTokens,outputTokens,cacheRead,lastInputTokens,lastCacheRead,contextUsed,contextWindow,model}` |
| `host.review.get` | — | `{sessionId,botId,botName,known,available,latest?}` |
| `host.bus.subscribe` | `{pluginId, topic, where?, expiresSec?}` | 订阅结果;全栈通道见 `references/fullstack.md` |
| `host.bus.poll` | `{pluginId, subscriptionId?, limit?}` | 队列消息(正文截断 4000 rune,见 fullstack 限额表) |
| `host.bus.publish` | `{pluginId, topic, text, attrs?}` | 只能发 `topic/*` |
| `host.bus.unsubscribe` | `{pluginId, subscriptionId}` | bool |
| `host.bus.list` | — | 总线诊断快照 |
| `host.schedule.get` | — | `{workspace,path,hasBot,error?,tasks:[...]}` |
| `host.schedule.add` | `{title, cron, prompt}` | 更新后的 ScheduleInfo |
| `host.schedule.delete` / `.run` | `id: string` | ScheduleInfo |
| `host.schedule.toggle` | `id: string` | 开关结果 |
| `host.ask.pending` | — | 队首提问表单 `{id,botId,items,timeoutMs}`(无则空) |
| `host.ask.answer` | `id, [{id,optionId?,optionIds?,text?}]` | bool |
| `host.ask.cancel` | `id: string` | bool |
| `host.a2ui.pending` | — | 队首 A2UI 界面 `{id,botId,surfaceId,title,components,dataModel,timeoutMs}`(无则空) |
| `host.a2ui.action` | `id, {name,sourceComponentId?,context?}, dataModel` | bool |
| `host.a2ui.cancel` | `id: string` | bool |
| `host.mcp.get` | — | `{workspace,path,servers,error?,available}` |
| `host.mcp.save` | `servers: [{name,command,args,env,url,headers,timeoutMs,enabled}]` | MCPInfo |
| `host.mcp.test` | 单个 server 对象 | 连通性探测结果 |
| `host.processes.list` / `.stop` | — / 进程标识 | 后台进程列表 / 停止结果 |

专用(内置插件通道,不要新依赖):

| 服务 | 归属 |
|---|---|
| `host.indexPanel.get/setModel/retryModel/search/rebuild/closeRoot/openCacheDir/copyPath` | index-panel 索引面板 |
| `host.pet.get` / `host.pet.set` | pet-buddy 桌面宠物状态 |
| `host.window.showMain` / `host.window.setPetPanel` | 宠物窗口控制 |
| `host.rpclink.get` / `.start` / `.stop` | rpc-link 面板 |
| `host.pty.methods` + `host.pty.*` | pty-console 终端(动态方法族) |
| `host.computer.*` | computer-use 操作界面(动态方法族) |

宿主服务只做内存级快操作;慢任务在服务内部立即返回,再用事件把结果
推回插件。dispatch 有按信任等级的调用频率限额,轮询类调用自己节流。

### 3.1 模式感知只读投影(execMode / kind / brief)

会话分两种对话模式与两种类型,插件按模式分流**只读这些字段**,不要解析
preamble/汇报文案嗅探(文案会变,字段是契约):

- `execMode`:`"robot"` 机器人模式(先回复→后台执行→汇报)/
  `"agent"` AGENT 模式(全展开对话)。创建时定性、之后固定;
  `host.sessions.*` 给的是折算后的有效模式(恒非空)。
  `host.bots.list` 的 `defaultExecMode` 是机器人默认模式,空串=按会话
  类型默认(主会话 robot、旁聊 agent),不等于某条会话的实际模式——
  判断具体会话用它自己的 `execMode`。
- `kind`:`"main"` 主会话 / `"side"` 旁聊 / `"task"` 编排托管任务会话。
- `brief`:机器人模式最近一轮的任务契约只读投影,AGENT 模式与无契约时
  **缺省**(字段不存在,不是空对象,不伪造)。只认最近一轮:最近一轮
  无契约时缺省,不回扫展示更早轮次的过期契约。形状:
  `{goal, kind, deliverables:[{id,text,kind,supersededBy?}],
  acceptance:[{id,text,kind,supersededBy?}], boundaries:[string],
  decisions:[string], amendments?:[{id,section,text,supersedes?,reason,rejected?}]}`;
  条目 `supersededBy` 非空表示已被契约修订取代(原文留痕,核对以新
  条目为准),`amendments` 是修订留痕(含被拒尝试),展示时不要把
  被取代条目当现行验收;`kind` 是契约分类
  `change`/`analysis`/`answer`,条目 id(`D1`/`A1`…)与 plan 的
  `briefRefs`、汇报核对同源。条目 `kind` 是核对类别(批 4):
  `change`/`validation`/`conclusion`/`disclosure` 宿主以客观证据
  核对,`custom` 只认关联 plan 步证据——按它分流展示,不要解析
  条目文案猜类别。限长:goal ≤200 字、条目文本 ≤120 字、
  交付/验收各 ≤16 条(与契约每段上限同数,修订新增不被截掉)、边界/需拍板各 ≤4 条、修订留痕 ≤16 条,超限截断。只读:改它不回写
  宿主,契约真相在宿主。

出现位置:`host.sessions.list/current` 每条会话(brief 为该会话最近一轮
契约)、`message.renderer` props(该条消息那一轮的 execMode 快照与
brief,无契约时 props 无 brief 键)、宿主 `session` 事件(当前会话切换
或其模式/契约变化时推 `{id,title,execMode,kind,brief?}`)。agent 侧
工具插件用 `ada:session.current()` 拿同一投影(见 `references/ts-api.md`
§4);总线 turn 事件 attrs 带 `execMode/kind/briefKind` 可用
where 过滤(契约目标内容不广播,见 `references/fullstack.md`)。

### 3.2 里程碑进收件箱(`host.inbox.record`)

把插件自己的里程碑报进后台任务收件箱:宿主去重、合并汇报到
主会话、静默时段只攒不弹、通知可关——策略全留宿主,插件只供
内容。与 toast 的区别:toast 瞬时消失,收件箱留痕且合并。

```ts
await host.dispatch("host.inbox.record", {
  pluginId: 'my-plugin',      // 写自己的 id(可省略):宿主以分发绑定的调用方身份为准核对,不一致拒绝
  kind: 'export-done',        // 本地 kind,宿主落成 plugin:my-plugin/export-done
  key: 'job-42',              // 去重键:同插件同 key 只记一次;缺省不去重
  title: '导出完成',           // 必填,≤120 字
  detail: '共 3 个文件',       // 可选,≤300 字
})
// 返回 { recorded: true, kind: 'plugin:my-plugin/export-done', key: 'plugin:my-plugin:job-42' }
// recorded:false = 同 key 已记过(去重命中,不是失败)
```

边界(违反明示报错,不静默丢弃):

- `kind` 只报本地 kind(小写字母开头、字母/数字/连字符、≤32):
  带 `plugin:` 前缀或 `/` 直接拒绝——报不出宿主种类
  (done/failed…),也报不了别的插件的 kind;
- 身份以分发绑定的调用方插件为准:`pluginId` 与调用方不一致
  (冒充别的已装载插件)或调用方未装载都拒绝,缺省按调用方记;
  归属当前会话的机器人,不能选目标机器人跨投;
- 标题/正文超限报错不截断,换行/控制字符剥成单行;`key` ≤64
  (字母/数字/._-)。速率配额:每插件每分钟带键 ≤20 条、无键
  ≤5 条,单插件收件箱条目 ≤40,超限明示拒绝——只报里程碑,
  收到速率错误要退避。
- 声明:`ui.capabilities` 加 `host.inbox.record`(权限面
  扩大,consent 重新问)。agent 侧对应面是反向方法
  `inbox.record`(见 `references/host-methods.md` §5)。

### 3.3 汇报段(`host.report.section`)

机器人模式每轮收尾宿主拼结构化汇报(结论/契约核对/改动/产物/
验证/未完成/风险/成本)。插件可以在 **turn-end 前**给本轮汇报
贡献一段自己的内容,排在宿主判定段之后、恒标「· 插件 <id>」:

```ts
await host.dispatch("host.report.section", {
  pluginId: 'my-plugin',       // 写自己的 id(可省略),宿主以调用方身份核对
  title: '导出明细',            // ≤40 字,不能用宿主段名
  lines: ['共 3 个文件', '耗时 2 秒'],
})
// 返回 { recorded: true, sections: 1, turn: 42 }
```

边界(违反明示报错,不静默丢弃):

- **判定字段不开放**:入参只有 `title/lines`,结论/契约核对/
  改动/产物/验证/未完成/风险/成本写不进去——达成与否由宿主
  按证据判定,插件不能自报。标题撞宿主段名(结论/契约核对/
  改动/产物/验证/未完成/风险/成本/模型用量/汇报)直接拒绝;
- 归属当前会话生成中的机器人轮次,不能选会话/轮次;AGENT 轮
  不生成汇报、turn-end 后提交,都明示报错——要在本轮工具执行
  期间或面板收到进度时就提交;
- 限长:每轮 ≤6 段、每插件 ≤3 段、标题 ≤40 字、每段 ≤8 行、
  每行 ≤200 字,超限报错不截断;空行过滤,全空段拒绝;
- 同一插件同标题重交是**更新**(替换旧段),适合进度刷新;
- 声明:`ui.capabilities` 加 `host.report.section`(权限面
  扩大,consent 重新问)。agent 侧对应面是反向方法
  `report.section`(见 `references/host-methods.md` §5),工具
  插件在工具执行里提交最自然。

### 3.4 preamble 段(`host.preamble.register` / `host.preamble.set`)

桌面每轮发送前拼 preamble(编排/记忆/待注入,机器人模式再加
契约/工作台/验证/模型分工/任务图,共 8 段)随用户消息进模型
上下文。插件可以注册自己的段,拼在内置 8 段**全部之后**:

```ts
// 1) 先注册声明(常驻槽位组件挂载时做一次即可)
await host.dispatch("host.preamble.register", {
  pluginId: 'my-plugin',
  name: 'project-ctx',   // kebab-case,插件内唯一
  band: 'context',       // 顺序带:context(内置段后) / tail(最后)
  modes: 'robot',        // 适用模式:robot / agent / both
  // order: 0,           // 同带排序,缺省 0
})
// 2) 预提交文本(内容变化时再 set;空文本=撤回)
await host.dispatch("host.preamble.set", {
  pluginId: 'my-plugin', name: 'project-ctx',
  // sessionId: 123,     // 缺省/0=全部会话;>0 只对该会话(优先)
  text: '项目约定:提交前跑全量测试',
})
```

宿主每轮拼 preamble 时按模式过滤、按顺序带取文本,段头恒为
`【插件上下文 · <name>（插件 <id>）】`。为什么是注册+预提交
而不是轮次开始回调插件:UI 插件的 host 服务要经 UI 线程,
beginTurn 正在 UI 线程同步回调必然死锁;agent 侧反向通道也
只有插件→宿主。所以文本提前交,宿主取用。

边界:

- **顺序带只许 `context`/`tail`**:插件段插不到契约/验证等
  判定段之前冒充宿主说明;内置 8 段顺序不变。易变内容用
  `tail`(放最后),相对稳定用 `context`;
- 未注册先 `set` 明示报错;文本 ≤2000 字超限报错不截断;
  每插件 ≤4 段、全宿主 ≤16 段、每段文本作用域 ≤32;同名
  重注册是更新声明(已提交文本保留);插件卸载/停用后登记
  回收,不残留注入;
- `sessionId>0` 时会话必须存在且归属当前会话的机器人,跨
  机器人塞注入拒绝;无当前会话只许全局段(sessionId=0);
- 文本不随轮消费:每轮都带,发送失败下一轮仍在(与内置段同
  一注入确认/回滚口径);内容过期要自己 `set` 新文本或撤回;
- 缓存:preamble 随用户消息以 **user 角色**拼在历史尾部,插件
  段永不进 system 头部;文本不变逐字稳定,不要把时间戳/随机数
  放进 `context` 带;
- 摘要压缩轮不带 preamble,插件段也不带;
- 声明:`ui.capabilities` 加 `host.preamble.register` 与
  `host.preamble.set`(权限面扩大,consent 重新问)。agent 侧
  对应面是反向方法 `preamble.register`/`preamble.set`(见
  `references/host-methods.md` §5;文本只作用于绑定会话,
  在工具执行里注册/更新,下一轮生效)。

**与 agent 侧 `ada:prompt` 的两层边界**(别混用):

| | 桌面 turn 层(本节) | agent 层(`ada:prompt.section`) |
|---|---|---|
| 谁拼 | 桌面宿主 beginTurn,每轮一次 | agent 运行时 prompts 引擎,会话装配时 |
| 位置/角色 | 历史尾部,user 角色(易变段口径) | 首条 system 头部,按会话冻结 |
| 感知 | 模式 robot/agent、契约 brief、本轮文本 | 无模式/契约概念,只有会话 |
| 适用 | 按模式/契约分流的轮次说明、项目约定、实时状态 | 工具用法、角色规则等会话内稳定说明 |
| 变化 | 每轮可变(set 更新下一轮生效) | 会话中途改了要等新会话(头部冻结) |

同理:`llm/request` waterfall 是 agent 层每次模型调用的请求
改写(派生提醒/截断),粒度比轮次细、拿不到桌面模式投影;
`host.context.insert` 是一次性往当前回合插一段并留注入记录,
不是常驻段。需要「每轮都带、按模式分流」用本节;「会话内
稳定、进 system」用 `ada:prompt.section`;「就这一次」用
`host.context.insert`。

## 4. 事件

| 方向 | 写法 | 实际事件名 |
|---|---|---|
| 宿主 → 插件 | 组件 `onEvent('plugin.<id>.ping', fn)`(从 `mygo/go` 导入) | `plugin.<id>.ping` |
| 插件 → 宿主 | 组件 `hostEvents.emit('page.open', p)` | `plugin.<id>.page.open`(宿主按绑定身份加前缀) |

- 宿主 → 插件的已知事件(订阅名一律带 `plugin.<自己的 id>.` 前缀):
  `open`(托盘/入口打开:弹窗类自己弹、整页/抽屉/独立窗口刷新)、
  `close`(整页/抽屉被收回,清内部 open 状态)、`window.close`
  (独立窗口关闭,停轮询)、`command`(输入区指令被选中,带
  `{component, session}`,见 §2.4)、`bus.event`(总线有新消息,只带
  订阅 id 与队列深度,正文用 `host.bus.poll` 拉)、`bot.menu`
  (右键菜单选中,带机器人信息)、`session`(当前会话切换,或其模式/
  契约变化;载荷 `{id,title,execMode,kind,brief?}`,见 §3.1)、
  `todo`/`usage`/`review`(当前会话计划/用量/回顾变化,载荷同
  `host.todo.get` 等);`chat.result`/`pet.style` 是宠物专用事件。
- 插件 → 宿主的已知事件(`hostEvents.emit`,只写事件名):
  `page.open`/`page.close`、`drawer.open`/`drawer.close`;其余事件
  宿主不处理,不要自创(`command` 尤其不是 emit 事件,见 §2.4)。
- 插件之间默认不能通信(事件名空间按插件隔离,需要协作由宿主中转);
  组件树内父子通信用回调 prop,不走事件。
- **全栈数据通道**:agent 侧工具与面板之间没有直连,走宿主总线——工具
  `bus.publish` 到 `topic/<id>/result`,面板 `host.bus.subscribe` 订
  `topic/<id>/#`、收到 `bus.event` 通知后 `host.bus.poll` 拉正文。
  `pluginId` 固定写插件 id,四处声明缺一不可,完整配方见
  `references/fullstack.md`,不要另创一套。

## 5. 主题

宿主经 theme 信号下发扁平令牌 JSON,组件用 `useSignal("theme")` 读:

```tsx
import { useSignal } from "mygo/go"
const [themeRaw] = useSignal("theme")
const theme = () => JSON.parse(themeRaw() || "{}")
// 样式里读 theme() 自动跟踪明暗切换:
<Column style={{ background: theme().panel }}>
  <Text style={{ color: theme().fg }}>标题</Text>
</Column>
```

- 不要自带一套配色;语义色用令牌,明暗切换后已挂载组件自动换色。
- 令牌全集:颜色 `dark`(bool)/`bg`/`panel`/`elevated`/`fg`/`muted`/
  `tertiary`/`accent`/`accentHover`/`accentBg`/`accentText`/
  `accentInk`/`solid`/`solidHover`/`solidActive`/`solidText`/
  `disabledBg`/`disabledText`/`fillHover`/`fillSelected`/`border`/
  `divider`/`controlBorder`/`controlBorderHover`/
  `error`/`errorText`/`errorBg`/`success`/`successText`/`successBg`/
  `warning`/`warningText`/`warningBg`/`info`/`infoText`/`infoBg`;
  间距 `spaceXS/SM/MD/LG/XL/2XL`;字号 `fontCaption/fontLabel/fontBody/
  fontTitle/fontHeading`;圆角 `radius/radiusSM/radiusMD/radiusLG`。
  语义色用 `errorText/warningText/infoText/successText` 当文字色、
  对应 `*Bg` 当底色,不要硬编码红黄绿。

## 6. 已知限制

- **组件名在清单内唯一**:`ui.components` 声明的组件名对应同名 `.tsx` 文件(default export 函数组件),必须是合法标识符,不能含点号;同名多份源码打包/装载报错;
- **插件不能 Expose 自己的服务**:插件 → 宿主只走 `hostEvents.emit` 或宿主暴露的服务;
- **无运行时权限隔离**:宿主暴露的每个服务都是潜在攻击面,服务实现要自己校验输入;
- **没有文件监听热载**:保存 `.tsx` 不自动生效,改完显式调
  `plugin_activate`,桌面收到激活通知后自动重扫换新版(宿主内部先
  预编译校验再卸载旧版装新版,编译失败保留旧面板),不用手动
  Unload、不用重开窗口;通知未达时插件列表手动刷新。重扫是卸载
  重装,不要依赖组件状态跨换版保留;
- **`deps` 不自动解析**:装载顺序由宿主决定;
- 同一窗口的多个插件弹窗没有统一 z-order,由宿主与插件约定。
