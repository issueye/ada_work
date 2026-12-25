# 全栈插件:工具 → bus → 面板(数据通道配方)

全栈插件 = 一份 `plugin.json`(kind `ts` + `ui` 段),agent 侧跑工具、桌面侧
跑面板。两侧**没有直连通道**:工具不能调面板函数,面板也不能调工具。
现行通道只有一条——**宿主消息总线(bus)**:工具把结果发布到一个主题,
面板订阅这个主题渲染。仓库里有与脚手架同源的最小示例
`ada_go/examples/fullstack-check`,新插件必须先 `plugin_scaffold shape=fullstack`
生成后改生成物,不要从零手抄声明、不要手写目录新建。

## 1. 通道形状(照抄,别自创)

```
agent 侧 plugin.ts                          桌面侧 ui/<Entry>.tsx
  工具产出结果                                setup 里订阅:
  invoke("bus.publish", {                     ctx.api.call('host','bus.subscribe',
    topic: "topic/<id>/result",                 { pluginId: "<id>",
    text: JSON.stringify({...}),                  topic: "topic/<id>/#" })
    attrs: { plugin: "<id>" } })              宿主推 bus.event(只带通知,不带正文)
                                              → ctx.api.call('host','bus.poll',
                                                  { pluginId: "<id>", limit: 20 })
                                              → 取最后一条,JSON.parse(m.text) 渲染
```

- **主题命名**:`topic/<插件 id>/result`。`topic/*` 是自定义公共主题,
  agent 与 UI 插件都可发布/订阅;主题段只许 `[a-z0-9_.-]`、最多 8 层、
  整串 ≤128 字符,发布主题不许含通配符。不要用 `sys/*`(宿主专属,发布
  一律 `EDENIED`)、`bot/<id>/inbox|outbox`(机器人私信/公告,不是插件通道)。
  一个插件多类结果就多开子主题(`topic/<id>/progress` 等),面板用
  `topic/<id>/#` 一并订阅(`#` 必须是最后一段且独占一段,`+` 是单层通配)。
- **正文约定**:`text` 放 JSON 字符串,形状由插件自己定、两侧对齐
  (示例是 `{title, items:[{label,status,detail}]}`);面板解析失败时原样
  展示,不吞消息。`attrs` 放可过滤的标量(如 `{plugin:"<id>"}`),不要塞正文。
- **发布失败不拖垮工具**:没有桌面宿主(headless、`ada check --smoke`)时
  `bus.publish` 抛 `EUNIMPLEMENTED: host: 没有控制连接`——这是预期,不是
  插件 bug。工具必须 try/catch 发布、结论照常返回给模型,只在结果里注明
  面板没发出去。

## 2. 四处声明,少一处就断(清单)

```json
{
  "kind": "ts", "entry": "plugin.ts",
  "inject": { "required": ["tools", "host"] },
  "host": ["host"],
  "hostMethods": ["bus.publish"],
  "ui": {
    "apiVersion": 1, "dir": "ui", "entry": "<Entry>",
    "components": ["<Entry>"],
    "slots": [{ "slot": "panel.right", "component": "<Entry>", "order": 30, "title": "<展示名>" }],
    "capabilities": ["host.bus.subscribe", "host.bus.poll"]
  }
}
```

| 声明 | 管什么 | 漏了的症状 |
|---|---|---|
| `inject.required` 含 `host` | 依赖宿主反向服务 | 装配期 pending/缺服务 |
| `host: ["host"]` | 开放 `ada:host` 入口(命名空间白名单) | `import "ada:host"` 被裁掉,插件装配失败 |
| `hostMethods: ["bus.publish"]` | 方法级授权:只许调这一个反向方法 | invoke 被 `EDENIED` 拒绝(文案列已声明条目) |
| `ui.capabilities` 含 `host.bus.subscribe`/`host.bus.poll` | 桌面宿主服务白名单 | 面板调用被拒:`无能力调用 host.bus.*` |

- `hostMethods` 条目是精确名或尾部通配(`bus.*`),裸 `*` 非法;**未声明 =
  零反向方法**,内置插件也不例外。声明了 `hostMethods` 却没在 `host` 里开
  `host`,清单校验期直接报错。只声明实际调用的方法,冗余声明会被
  `ada check` 警告、内置门禁报错。
- 全栈 TS 插件**不要**写 `caps: ["ui"]`:从磁盘装载是 third-party,而
  `caps` 里的 `ui` 要求 verified 信任,写了整个 agent 装配失败。界面存在性
  由 `ui` 段本身表达(安装同意页读 `ui` 段);只有纯 `kind:"ui"` 插件才写
  `caps: ["ui"]`。细节见 `references/manifest.md` §4。
- 面板还要发消息回总线时,`ui.capabilities` 再加 `host.bus.publish`
  (只能发 `topic/*`);要取消订阅加 `host.bus.unsubscribe`。

## 3. 面板侧订阅的口径

- **`pluginId` 固定写插件自己的 id**,subscribe 与 poll 用同一个值。订阅
  归 `pluginId` 所有:别的 `pluginId` 读/取消返回 `EDENIED`;`pluginId`
  由插件自报(UI 插件与宿主同进程可信),写错就等于订阅挂在别人名下、
  poll 永远空。
- **只走 pull**:消息入插件自己的队列,宿主发 `bus.event` 通知(只带订阅
  id 与队列深度,不带正文),面板收到后 `host.bus.poll` 拉取;setup 时也
  先 poll 一次,捡面板打开前已到的结果。订阅不落盘,随插件卸载/宿主停机
  回收;每个插件最多 8 条订阅,同主题重复订阅会被宿主拒绝——setup 里只
  订阅一次,不要在渲染/事件里反复 subscribe。
- **订阅限制**:UI 插件可订阅任意合法过滤器(同进程可信),但全栈通道只
  订自己的 `topic/<id>/#`;不要订 `sys/#`、`bot/#` 这类大通配去「顺便
  看看」——agent 侧这类过滤器会被 ACL 拒绝,面板侧虽放行也会把别人的
  消息灌进队列。发布侧两侧都只许 `topic/*`(agent 另可发机器人
  inbox/自有 outbox,那是机器人通信,不是插件通道)。
- 面板没有结果时整卡给出空状态文案(如「还没有结果:让机器人跑一次
  <工具>」),不要空白占位;`panel.right` 卡片根节点 `fill` 填满宿主列宽。

## 4. 落点与生效(面板看不见先查这里)

- `plugin_scaffold shape=fullstack` 默认落 `private`(机器人家目录);
  `global`/`shared`/`private` 三层桌面宿主都扫;调 plugin_activate 动态装配工具(权限面需用户同意时先等桌面插件列表同意再调一次),面板由桌面收到激活通知后自动重扫挂载,不用改 preset。
- **`workspace`(项目层)桌面不扫**:落这一层 agent 侧工具能跑、面板永远
  不出现。要看面板改落 `global` 或 `private` 重新生成。等级选择见
  `references/manifest.md` §6。
- 工具跑了面板没动静,按序查:① 面板在不在(落点/槽位/桌面收到通知重扫过没,没出现先在插件列表手动刷新);
  ② `pluginId` 与主题两侧是否逐字一致;③ `ui.capabilities` 与
  `hostMethods` 声明齐没;④ 工具结果里有没有「面板发布失败」注记
  (有 = 宿主没连上或被拒,注记里是原因)。

## 5. 反向(面板 → agent)没有现成通道

面板不能直接调用工具,也没有 `host.tools.*`。面板往 `topic/<id>/*`
发布、让机器人用总线工具订阅,是会话级订阅(归会话、要机器人主动订),
不是插件级通道——不要把「面板点按钮触发工具」设计成默认成立。需要
面板触发动作时,先把需求收敛成「工具产出、面板展示」;确实要反向,先
与用户确认走哪条已存在的路(宿主服务、机器人订阅),不要自创协议。
