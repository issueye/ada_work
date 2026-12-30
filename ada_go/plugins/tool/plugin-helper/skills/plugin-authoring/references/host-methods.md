# hostMethods 反向方法全集(ada:host.invoke)

`invoke(method, params, options?)` 是 agent 侧插件调宿主(桌面/网关)的反向
通道。方法名全集的单源在 `seam/control` 词表(批 4),@ada/sdk 生成类型
`HostReverseMethod` 与之同源;桌面 hello 登记表只引用词表常量,
内置插件的 invoke 字面量有门禁扫描核对——新增方法先加词表再接线。
前置声明三件套,少一处就断:

```json
{ "inject": { "required": ["tools", "host"] }, "host": ["host"],
  "hostMethods": ["bus.publish"] }
```

- `hostMethods` 只声明实际调用的:精确名(`bus.publish`)或尾部通配
  (`bus.*` 放行任意深度下级,不放行 `bus` 本身);裸 `*` 非法;
  未声明 = 零反向方法,调用报 `EDENIED` 并列出已声明条目。
- **params 里不要带 `sessionId`**:身份由宿主按当前会话绑定注入,
  自带会被拒绝(「扩展参数不能自带 sessionId」)。没有会话上下文时
  invoke 抛「缺少会话上下文(sessionId)」。
- 没有桌面宿主(headless/`ada check --smoke`)时抛
  `EUNIMPLEMENTED: host: 没有控制连接`——工具必须 try/catch 降级,
  结论照常返回。先探活:`caps()` 返回 `{readTextFile, writeTextFile,
  extensions:[...]}`,`extensions` 含 `"bus"`/`"bot"` 等才说明宿主声明了
  该扩展(只是信息性判断,调用仍可能因权限/参数失败)。
- `options.progress` 是阻塞等待期间给用户看的进度文案(宿主每 20s 发
  心跳),长等待方法(bot.task.assign、ask.request)建议传。
- **优先用现成工具面**:下表多数方法已有内置 helper 工具
  (bot_*/bus_*/memory_*/search_code 等)供模型直接用。普通插件只在
  「工具内部需要编程调用」时才直调 invoke,不要为了转发一层再包一个工具。

## 1. bus.*(全栈通道与 agent 侧订阅)

配方与限额见 `references/fullstack.md`;这里只列签名。

| 方法 | params | 返回 |
|---|---|---|
| `bus.publish` | `{topic, text, attrs?, replyTo?, correlationId?}` | `{id, topic, matched, dropped}` |
| `bus.subscribe` | `{topic, mode?, where?, expiresInSec?, allowSelf?}` mode=`pull`(缺省)/`auto`/`digest` | `{id, topic, mode, expiresAt?}` |
| `bus.unsubscribe` | `{id}` | `{ok}` |
| `bus.list` | `{}` | `{botId, subscriptions:[{id,topic,mode,where,queue,dropped,expiresAt}], topics, limits}` |
| `bus.drain` | `{subscriptionId?, limit?}` | `{messages:[{id,topic,from,at,text,replyTo?,correlationId?}], dropped, more}` |

## 2. bot.* / bot.task.*(机器人与编排;身份绑定,只能选目标不能冒充)

| 方法 | params | 返回要点 |
|---|---|---|
| `bot.list` | `{}` | `{bots:[{id,name,state,...}]}` |
| `bot.templates` | `{}` | `{templates:[{key,name,description,permission,model}]}` |
| `bot.send` | `{to, text, newSession?, await?, note?}` to=id 或唯一名字 | `{to:{id,name,state}, sessionId, queued, waiting?}` |
| `bot.wake` | `{to, text?, targetSessionId?}` | 同 bot.send 形状 |
| `bot.read` | `{to, targetSessionId?, limit?}` | `{to, sessionId?, messages:[...]}` |
| `bot.search` | `{query, to?, targetSessionId?, role?, limit?, includeArchived?}` | 命中消息列表 |
| `bot.add` | `{name, template?, instruction?, permission?, model?, workspace?, ...}`(显式字段覆盖模板) | `{bot:{...}}`;重名/权限高于发起方报错 |
| `bot.update` | `{to, ...要改的字段}` | `{bot:{...}}` |
| `bot.task.create` | `{workspace?, isolation?, members?, createWorkspace?}` | 编排快照(BotTaskInfo) |
| `bot.task.info` | `{}` | 编排快照 |
| `bot.task.assign` | `{to, title, brief, wait?, timeoutSeconds?, key?, writeSet?, readOnly?, itemId?, reuseSessionId?, branchFromSessionId?}` | 任务对象;wait 时阻塞到完成,传 `options.progress` |
| `bot.task.list` | `{status?, bot?, limit?}` | 任务列表 |
| `bot.task.progress` | `{taskId}` | 任务进度 |
| `bot.task.steer` | `{taskId, level?, message}` | 纠偏结果 |
| `bot.task.result` | `{taskId, offset?, maxChars?}` | 任务结果(可分页) |
| `bot.task.cancel` | `{taskId}` | 任务对象 |
| `bot.task.resolve` | `{taskId, decisions:{...}}` | 裁决结果 |
| `bot.task.stopSession` | `{botId, targetSessionId?, reason?}` | 停止结果 |

## 3. ask.request / notify(与 ada:ask 的关系)

普通插件用 `ada:ask` 的 `ask/notify`(见 `references/ts-api.md` §4),
不要直调这两个反向方法——`ada:ask` 就是它们的作者面包装
(ask.request 是桌面提问通道,notify 是通知通道)。

`a2ui.render` 同理不要直调:它是 `a2ui-helper` 的 `a2ui_render`
工具下层(A2UI v1.0 声明式界面,桌面弹窗渲染并等待用户动作;
params `{surfaceId,title?,components,dataModel?,timeoutMs?}`,
返回 `{outcome: action|cancelled|timeout, action?, dataModel?}`;
组件/函数白名单与限额见 `ada_go/docs/a2ui.md`)。

## 4. memory.* / skill.* / index.*(已有工具面,直调需自担形状)

| 方法 | params | 说明 |
|---|---|---|
| `memory.search` | `{query, limit?}` | 记忆检索 |
| `memory.write` | `{text, tags?, importance?, scope?}` | 写一条 |
| `memory.read` | `{id}` | 读一条 |
| `memory.update` | `{id, text?, tags, importance?}` | 更新 |
| `memory.forget` | `{id}` | 删除 |
| `memory.list` | `{scope?, limit?, offset?}` | 列表 |
| `memory.stats` | `{}` | 统计 |
| `skill.write` | `{name, id?, description?, body}` | 写技能 |
| `skill.touch` | `{id}` | 标记技能已用 |
| `skill.list` | `{}` → `{skills:[{id,name,description,scope}],total}` | 列当前机器人可见技能(只读,回顾判定前注入已有清单防同主题重复生成;无正文/路径) |
| `index.search` | `{root, query, limit?, mode?, paths?}` | 代码索引检索(search_code 的下层) |
| `index.touch` | `{root, paths}` | 写后通知索引增量更新 |
| `index.status` | `{root}` | 索引状态 |

## 5. 插件贡献(inbox.record / report.section / preamble.*)

把插件自己的里程碑(关键产出/阶段完成/需用户知道的结果)报进
桌面后台任务收件箱,宿主按收件箱策略去重、合并汇报、静默时段
只攒不弹——与 `notify`(只弹一条 toast、不落收件箱、不合并)
的区别就在这里:要留痕、要合并汇报用 `inbox.record`,瞬时
提示用 notify。普通工具流水不要报,只报里程碑。

| 方法 | params | 返回 |
|---|---|---|
| `inbox.record` | `{pluginId, kind, key?, title, detail?}` | `{recorded, kind, key}`(kind/key 是命名空间化后的全名) |

- `pluginId` 写插件自己的 id,且必须在该机器人已装载插件
  清单里并有效启用(未装载/已停用/进程未报告清单都明示
  拒绝,不能任意占用 id);`kind` 只报**本地 kind**(小写
  字母开头、字母/数字/连字符、≤32),宿主落成
  `plugin:<pluginId>/<kind>`——报不出宿主种类(done/failed…),
  带 `plugin:` 前缀或 `/` 的 kind 直接报错;
- `key` 是去重键(≤64,字母/数字/._-):同一插件同 key 只记
  一次,重复调用返回 `recorded:false`(不是失败);缺省不去重,
  每次一条(仍受合并汇报与收件箱上限约束)。同一里程碑可能
  被报多次时务必给稳定 key;
- `title` 必填 ≤120 字,`detail` ≤300 字,超限明示报错不截断,
  换行剥成单行;速率配额每插件每分钟带键 ≤20、无键 ≤5,
  单插件条目 ≤40,超限明示拒绝要退避;
- 归属当前会话绑定的机器人(任务会话归 leader),params 不能
  选目标机器人;本轮内报的条目会被本轮汇报覆盖标记(仍进
  收件箱未读,不再单独合并汇报);
- 只在桌面声明(收件箱是桌面状态):headless/网关会话 invoke
  会失败,工具必须 try/catch 降级,结论照常返回。声明:
  `"host": ["host"], "hostMethods": ["inbox.record"]`(权限面
  扩大,consent 重新问,agent 不能自批)。UI 插件对应面是
  `host.inbox.record`(见 `references/ui-plugin.md` §3.2)。

### 5.1 report.section(本轮汇报加一段)

机器人模式汇报的插件段(agent 侧面,UI 面见 `ui-plugin.md`
§3.3):工具执行期间(turn-end 前)提交,宿主按绑定轮次归集,
排在宿主判定段之后、恒标来源插件。

| 方法 | params | 返回 |
|---|---|---|
| `report.section` | `{pluginId, title, lines}` | `{recorded, sections, turn}` |

- 入参只有内容字段:**判定字段(契约核对/验证/改动/结论等)
  多带会严格解码报错**,写不进去,防自报达成;标题撞宿主段名
  (契约核对/验证/改动/结论/未完成/风险/成本等)拒绝;
- 归属绑定会话生成中的机器人轮次,不能选目标;AGENT 轮/
  turn-end 后提交明示报错;
- 限长:每轮 ≤6 段、每插件 ≤3 段、标题 ≤40 字、每段 ≤8 行、
  每行 ≤200 字,超限报错不截断;同插件同标题重交是更新;
- 只在桌面声明:headless/网关 invoke 会失败,工具 try/catch
  降级。声明:`"host": ["host"], "hostMethods": ["report.section"]`
  (权限面扩大,consent 重新问,agent 不能自批)。

### 5.2 preamble.register / preamble.set(桌面 preamble 段)

桌面 turn 层 preamble 的插件段(agent 侧面,UI 面与两层边界表
见 `ui-plugin.md` §3.4):先注册声明,再预提交文本,宿主每轮
beginTurn 按模式过滤、按顺序带拼在内置 8 段之后(user 角色
尾部,不进 system 头部)。同步回调插件不可行(反向通道只有
插件→宿主),故注册+预提交;在工具执行里注册/更新,下一轮
生效。

| 方法 | params | 返回 |
|---|---|---|
| `preamble.register` | `{pluginId, name, band, modes, order?}` | `{registered, name}` |
| `preamble.set` | `{pluginId, name, text}` | `{set, name}` |

- `band` 只许 `context`/`tail`(内置契约/判定段之后,插不到
  它们之前);`modes` 为 `robot`/`agent`/`both`;`name`
  kebab-case 插件内唯一;
- 未注册先 `set` 报错;文本 ≤2000 字、每插件 ≤4 段;空文本
  撤回;文本只作用于**绑定会话**(不串别的会话/机器人),
  每轮都带,过期自己更新/撤回;登记归属机器人进程,进程
  退出/停止/停用插件时宿主回收,重启后需重新 register/set;
  `pluginId` 同样须在已装载清单且有效启用;
- 与 `ada:prompt.section`(agent 层 system 头部、会话冻结、
  无模式感知)的分工见 `ui-plugin.md` §3.4 两层边界表;
- 只在桌面声明,声明:`"hostMethods": ["preamble.register",
  "preamble.set"]`(权限面扩大,consent 重新问)。

## 6. plugin.activate(不要直调)

`plugin.activate` 参数 `{dir, id}`,返回
`{status, pluginId, name, version, dir, scope, generation, fiberId,
expansion, surface, consentPath, problems, warnings, notified,
persistedVia, message}`(带 `omitempty` 的字段无值时缺席);
`expansion` 是相对已同意基线扩大的权限面明细、`consentPath` 是
consent 记录文件路径,两者在 `pending_consent`/`rejected` 时是给
用户看的依据。status 六态:`activated`/`reloaded`/
`pending_consent`/`rejected`/`pending_dependency`/`ui_only`,
操作表见 SKILL §六.4,原理见仓库
`ada_go/docs/plugin-authoring.md` §5.2。普通作者用
`plugin_activate` 工具(它处理落点解析与 consent 提示),不要自己
invoke 它。

## 7. host.pty.* / host.computer.*(内部/专用,不对外)

动态方法族,由 sidecar 的 hello.methods 决定,随版本变。普通插件不要
声明、不要调用;需要终端/电脑操作时用宿主已有的工具面。
