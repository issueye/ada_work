# TS 插件 API(agent 侧)

> **签名权威源**:仓库 `ada_go/sdk/ts/`——`index.d.ts`(ctx/工具类型)、
> `modules.d.ts`(`ada:*` 模块签名)、`shims.d.ts`(node:* 最小声明)、
> `generated.d.ts` + `reference.generated.md`(host 词表/caps/信任/错误码,
> 生成勿手改)。本文件是照做配方;签名对不上时以 SDK 类型为准。
> 发行包/机器人工作区里没有 SDK 时,本文件自带全部常用签名,不要去逆向宿主。

## 1. 代码形状与多文件边界

```ts
export function apply(ctx, config) {
  ctx.log("装配完成")
  ctx.tool({ name: "my_tool", summary: "一句话", input: { type: "object" } }, (args) => {
    return { status: "ok", content: "结果" }
  })
}
```

- **ESM only**;`apply` 必须可重入、**无模块级状态**(状态放 `ctx.store`,§2);
  同一 runtime 跨会话共享,模块级变量会串话。常量表(只读)可以放模块级。
- 允许 `async`:`apply`、工具处理器、事件监听器都可以 `await`;
- **不要靠遗留定时器做后台工作**——未 await 的定时器会在调用结束时被清掉;
  周期性工作用 `ada:sched` 算下一次、宿主调度;
- 导出即可,不需要注册表;编译是装配时用内置 esbuild 做的(没有 Node 环境)。
- **多文件**:插件目录内的相对 import 会被打包——`import { x } from "./rules.ts"`
  (带扩展名写全),子目录模块同理。收集范围是目录下全部
  `.ts/.tsx/.js/.jsx/.mjs`(跳过 `node_modules`、隐藏目录、`ui/`)。
- **数据文件读不到**:`.json`/`.txt` 等非源码文件**不会**被打包,运行时
  `ada:fs` 的虚拟根里也没有插件目录,所以 `read("./data.json")` 必失败。
  数据表写成 TS 常量(`export const RULES = [...] as const` 放独立模块);
  大文件走清单 `assets` 声明(见 `references/manifest.md` §3);
  用户数据写 `/workspace/.ada/<id>/...`(§4 路径口径)。
- 第三方纯 JS 依赖走构建期 artifact 打包,运行时无 `node_modules`
  解析(见 `references/manifest.md` §3.3)。

## 2. ctx 能力

| 能力 | 签名 | 说明 |
|---|---|---|
| `ctx.log(msg, ...args)` | `(message, ...args) => void` | 写宿主日志(没有 `console`) |
| `ctx.tool(spec, handler)` | 见 §3 | 注册一个给模型用的工具;只在 apply 期间 |
| `ctx.provide(name, value)` | `(name, value) => void` | 提供服务;有 Go 适配的只有 `control`/`compaction`/`session.projection`,其余服务名只进服务表(原理见仓库 `ada_go/docs/plugin-authoring.md` §4) |
| `ctx.emit(event, payload?)` | — | 广播事件(观察点);运行期也可调用。事件须在清单 `events.emit` 声明,未声明被拒(consent 维度) |
| `ctx.on(event, handler, opts?)` | `opts={background?, timeoutMs?}` | 监听事件;`background:true` 走后台队列(预算默认 30s、上限 120s),适合回顾/索引类长活 |
| `ctx.waterfall(event, handler, priorityOrOptions?)` | `(input, next) => result` | 请求改写类;priority 越大越先执行(0 与省略等价);选项 `{priority, timeoutMs(≤10000), mode:"mandatory"\|"best-effort"}`。事件须在清单 `events.waterfall` 声明,未声明被拒(consent 维度);`llm/request` 优先级先查 `seam/llm` 登记表 |
| `ctx.effect(label, cleanup)` | `(label: string, cleanup: () => void\|Promise<void>)` | 登记卸载清理,卸载时逆序调用;**第一参是标签字符串**,不是 `effect(fn)` |
| `ctx.store` | `get/set/delete/list(prefix?)` | 插件私有 KV,见下表 |
| `ctx.sessionStore` | 同上 | 会话级 KV,见下表 |

**没有 `ctx.inject(name)`**——旧文档写过,是错的。取服务靠清单 `inject`
声明 + `ada:*` 模块 import;模块可用性由 `host` 白名单与服务在场共同
决定(§4)。

状态放哪(三者都不落盘,重启/重载即空,不要当数据库):

| | `ctx.store` | `ada:store` | `ctx.sessionStore` |
|---|---|---|---|
| 作用域 | 插件实例(全会话共用) | 与 ctx.store **同一实例** | 当前会话 |
| 方法 | get/set/**delete**/list | get/set/**remove**/list | get/set/delete/list |
| 限额 | key ≤128B、value ≤64KiB、≤1000 键 | 同左 | 单会话 ≤256 键;最多保留 64 个会话作用域(LRU 淘汰) |
| 无会话时 | 正常 | 正常 | **抛错**(不回落全局,防串话) |
| 生命周期 | 进程内,随 fiber 卸载丢弃 | 同左 | 同左 |

需要跨重启持久化:写 `/workspace/.ada/<id>/` 下的 JSON 文件(`ada:fs`),
或用宿主记忆/会话事件(`ada:session.append`)。waterfall 优先级参考:
bus 注入 260、context-inject 200、后台结果 150、记忆 120、技能 100。

## 3. 工具定义与返回语义

```ts
ctx.tool(
  {
    name: "read_many",              // 全局唯一,snake_case
    summary: "一句话说明(模型会读)",   // 工具索引/系统提示用
    description: "更长的说明",        // 可选,模型选工具时读
    readOnly: true,                 // 只读才可能并行;也参与审批判定
    tags: ["write"],                // 语义声明,见下;只读工具不写
    timeoutMs: 15000,               // 可选,缺省由策略决定
    input: {                        // JSON Schema 子集,见下
      type: "object",
      required: ["paths"],
      properties: { paths: { type: "array", items: { type: "string" } } },
    },
  },
  (args) => ({ status: "ok", content: "…", details: { n: 2 } }),
)
```

- `input` 是 JSON Schema **子集**:只支持
  `type/properties/required/items/additionalProperties/enum/const/default/
  minimum/maximum/minLength/maxLength/pattern/minItems/maxItems/oneOf/
  $defs/$ref`(仅文档内 `#/...`)/`title/description`;写了不支持的关键字
  (如 `format`、`anyOf`)注册期直接报错。`type` 只许
  object/array/string/boolean/null/integer/number。
- args 不符合 schema 时**处理器不会被调用**:模型收到
  `ESCHEMA: 参数不符合 schema: ...` 的失败结果,自己改参数重试。
  所以处理器里仍要做类型兜底(schema 管形状,管不了业务合法性)。
- 返回:字符串(= `{status:"ok", content: 字符串}`),或
  `{status, content, details?, terminate?, usage?}`;`content` 是模型
  看到的文本(或内容块数组),`details` 给界面折叠/结构化展示,
  `terminate:true` 表示本轮到此结束,`usage` 是用量记账。
- `status` 合法值:`ok` / `error` / `denied` / `timeout`(缺省 ok)。
  抛异常等价于 `error`,错误信息要可读、不要抛 JS 栈。
- `tags` 是工具语义声明(批 4):`"write"`=会落盘改动,
  `"validation"`=跑验证。宿主机器人汇报据此判定改动/验证段
  (改动段取参数里的 `path`/`file`/`to` 等文件字段,验证段取
  `command` 与结局)——第三方工具声明后与内置工具同口径进汇报,
  不再靠工具名猜。**未声明不猜**:没写 tags 的工具不进改动/验证段
  (只有内置 edit_file/write_file/run_shell 跑验证命令等默认名单
  兜底);声明了就以声明为准。形状只许小写字母/数字/`-`/`_`,
  写错注册期报错,不静默丢弃。Go 插件在 `tools.ToolDef.Tags` 声明,
  取值同 `tools.TagWrite`/`tools.TagValidation`。
  **validation 是自报口径**:汇报把该次调用标来源(插件 id)列进
  验证段,但不单独判契约验证条目完成、不抑制「有写入无验证」
  风险、不清先前验证失败——宿主核对只认自己观察到的验证(如
  内置 shell 跑已知验证命令)。声明非 write 但 `readOnly:false`
  的工具保守按有副作用记 run 日志,中断未等到结果恢复时先核对
  现状,不因 tag 声明豁免。

### status=error 的语义(检查类插件必读)

**业务结论不是错误。** 检查发现违规、查询无结果、校验不通过——这些是
工具成功产出的结论,用 `status:"ok"` + content 写明结论。`error` 只给
「调用本身失败」:参数业务非法、文件读不到、下游不可用。

原因:agent 循环对同一工具的同类失败计数,连续第 2 次起在错误结果里
附「换策略」提示(不停轮)。把「检查不通过」写成 error,模型修一次再查、
结论相同,会反复收到换策略提示并可能空转。全栈示例
`ada_go/examples/fullstack-check` 就是 ok+items 里标 warn/error 的写法。

`denied` 给权限/策略拒绝(宿主未声明扩展、越权主题等),`timeout` 一般
由宿主超时产生,插件自己很少主动返回。

## 4. 可用模块(ada:*)

模块可用性 = 清单 `host` 白名单声明了该命名空间 **且** 对应服务在场。
未声明 → 模块被裁掉、静态 import 直接失败、整个插件装配失败;
声明了但服务缺席(如无桌面宿主时 `host` 服务不在)→ 同样 import 失败。
所以:**可选能力不要静态 import**。降级模式:清单把服务放
`inject.optional`,代码里动态 `await import("ada:host")` 并 try/catch,
或用 `caps()` 探活(见 `references/fullstack.md` §2)。
`globalThis.__adaHost.dispatch` 是内部通道,不是作者面,不要直调
(它同样走 hostMethods 门禁,绕不过去)。

| 模块 | 方法(签名) | 说明 |
|---|---|---|
| `ada:fs` | `read(path): string`;`write(path, content, createDirs?)`;`edit(path, oldText, newText, all?): number`(替换处数);`search(query, path?, limit?)`;`list(path?, recursive?, limit?)` | 走 fs seam 装饰器链(沙箱/workspace/审批照常)。search 是字面量、大小写敏感;list/search 返回条目数组 |
| `ada:shell` | `run(program, args?, dir?): string`(stdout);`exec(program, args?, dir?, options?)` 返回结构化结果;`open(program, args?, options?): Promise<ShellSession>`;`platform(): string` | 走 shell seam。ShellSession:`write(data)/read({maxBytes,timeoutMs})→{data,eof}/stderr()/kill()/close()/wait({timeoutMs})→{exitCode,durationMs,truncated}`,全是 Promise。审批/沙箱拒绝以异常形态回来,文案带原因 |
| `ada:jobs` | `run(spec)`;`get(id)`;`list(includeDone?)`;`wait(id, timeoutMs?)`;`cancel(id)`;`takeCompleted()` | 后台命令,按会话隔离。spec:`{command 或 program+args, label?, cwd?, timeoutMs?, maxConcurrent?}`;结果:`{id,label,command,status,exitCode,stdout,stderr,error,started,durationMs}` |
| `ada:secrets` | `get(name): string`;`has(name): boolean` | 按名取密钥;不存在时 get 抛错,先 has 探活。secret 不进日志/结果/config |
| `ada:plan` | `get(): Plan\|null`;`set(plan)`;`update(index, status)` | 会话计划。Plan=`{title?, steps:[{content, status, priority}]}`;status=`pending/in_progress/completed`,priority=`high/medium/low`;≤50 步 |
| `ada:session` | `current(): {id,title,workspace,execMode?,kind?,brief?}\|null`;`append(kind, data?): number`(seq);`history(from?, limit?)`;`recent(limit?)` | append 的事件类型由宿主加前缀 `plugin:<id>/<kind>`,不能伪造模型可见事件;插件 id 落在宿主保留事件命名空间(`brief`/`plan`/`subagent-local`)时 append 一律拒绝(防伪造契约修订/计划/子会话范围等宿主事件),取这些 id 请换名;kind ≤64B 只许 `[a-z0-9._/-]`,data ≤64KiB。无会话时 current 返回 null,其余抛错;history limit ≤200。模式投影:`execMode`=`robot`/`agent`、`kind`=`main`/`side`/`task`(宿主未声明模式的会话两字段缺省,子代理会话亦缺省,不伪造);`brief` 是本轮任务契约只读投影 `{goal,kind,deliverables:[{id,text}],acceptance:[{id,text}],boundaries,decisions}`(限长口径同 ui-plugin.md §3.1),AGENT 模式/无契约缺省,条目带 `supersededBy` 表示已被修订取代、契约带 `amendments` 修订留痕。按模式分流只读这些字段,不要解析 preamble 文案嗅探。契约修订不在本命名空间,见 `ada:brief` |
| `ada:brief` | `amendBrief({section,text,supersedes?,reason})` | 契约修订(append-only):只能新增交付/验收条目或以新条目 supersede 同段现行条目(带 reason),不能删改已有验收;返回新条目 id(与宿主复核分配一致),写 `plugin:brief/amended` 事件由宿主落契约并在汇报明示;无契约/非法修订抛错且被拒尝试留痕进汇报风险。独立命名空间:清单 host 须声明 `brief`,权限面扩大走 consent,只声明 `session` 拿不到契约写能力 |
| `ada:prompt` | `section(title, body, order?, key?)`;`hasSystemSection(messages, marker)`;`insertSystemSection(messages, marker, text)`;`appendSystemSection(messages, marker, text)` | section 只在 apply 期注册系统提示段(key 省略时宿主生成 `<plugin>/<title>`);insert 插首条 system 后(稳定内容),append 追加末尾同名替换(易变内容,保前缀缓存) |
| `ada:workspace` | `info()`;`list()` | 当前工作区/会话绑定与已配置列表,只读,不含宿主路径 |
| `ada:tools` | `list()`;`invoke(name, args?, {timeoutMs?})` | 可见工具枚举与按名调用;内层仍走 scope/审批/超时;结果形状同工具返回。不要递归调用自己 |
| `ada:sched` | `next(cron, from?): string` | 5 段 cron 的下一次触发时刻(ISO 字符串);from 缺省为现在 |
| `ada:subagent` | `run(spec)` | 一次委派;父会话/工具范围/进度由宿主补全,深度与工具范围受宿主限制 |
| `ada:host` | `read(path, line?, limit?)`;`write(path, content)`;`caps()`;`invoke(method, params?, {progress?})` | read/write 是经宿主读/写**宿主侧文本文件**(需宿主声明 fs.read/fs.write 能力,否则抛「宿主未声明」;与 ada:fs 的虚拟根不同,普通插件用 ada:fs)。caps/invoke 见 `references/host-methods.md` |
| `ada:env` | `expand(text): string` | 展开配置里的 `${VAR}` 占位符;需 `host:["env"]`;**密钥类变量直接报错**;不要把模型输入交给它展开 |
| `ada:ask` | `ask(spec)`;`notify(spec)` | ask spec:`{questions:[{id?,question,options?:[{id,label,description?}],allowFreeText?,multiple?}], timeoutMs?}`(≤10 题,timeout 缺省 5 分钟);返回回答数组。notify:`{title?, text, level?}`。等待用户回答期间工具调用阻塞,注意任务 CPU 预算与超时关系:超时抛 ETIMEOUT |
| `ada:llm` | `complete(messages, {model?, maxTokens?, temperature?})` | 一次独立模型调用,返回 `{text, model, usage?, finish?}`;计费走宿主模型配置 |
| `ada:store` | `get/set/remove/list` | 核心模块,免 host 白名单;与 ctx.store 同实例(§2) |
| `ada:tool` | `errText(err)`;`ok(text)`;`fail(text)`;`denied(text)`;`clip(s, max, marker?)`;`clipRunes(s, n)` | 纯函数助手,核心模块免白名单。clip 按字符数截断并加标记,clipRunes 按 rune 截断 |

### ada:fs 路径口径

| 路径 | 含义 |
|---|---|
| `/workspace/...` | 会话工作区(相对路径也按它解析);插件自己的持久数据放 `/workspace/.ada/<id>/` |
| `/tmp/...` | 临时区 |
| `/host/<宿主绝对路径>` | 如 `E:\x` → `/host/E:/x`;**默认关闭**,仅「完全权限」档位打开;插件/运行时目录只可读不可写 |
| 宿主绝对路径(`E:\x`、`/home/...`) | 不是虚拟路径:读/列目录命中宿主白名单时放行,写不放行;其余报「不支持的虚拟根」 |
| 插件目录 | **不在虚拟根里**,读不到(数据文件边界见 §1) |

越界(`..`、NUL、反斜杠、未知虚拟根)是拒绝不是「找不到」;读默认上限
1MiB(截断有标记),写默认 4MiB 原子写;`edit` 必须先 read、多处命中
需 `all=true`。错误码:`EDENIED`(带 source=sandbox/cap/approval)/
`ENOENT`/`EISDIR`/`ECONFLICT`/`EBINARY`/`ETOOLARGE`/`EINVALID`。
`ada:host.read/write` 与 `ada:fs` 的区别:前者是宿主替你读写宿主文件
(能力声明门禁),后者是虚拟根+策略链;新插件一律用 `ada:fs`。

## 5. 全局与 node:* 模块

全局:`fetch` / `Headers` / `Request` / `Response` / `URL` /
`ReadableStream` / `AbortController` / `Buffer` / `process`。

- **没有 `console`**:日志用 `ctx.log`;
- `fetch` 与 `node:http` 是**直连**(无逐主机门禁),超时/取消自己用
  `AbortSignal`;`net` 命名空间只裁剪出口授权,不提供模块(§4 前注);
- `process.env` 只暴露白名单七变量:`ADA_BOT_NAME` / `ADA_BOT_MODEL` /
  `ADA_BOT_INSTRUCTION` / `ADA_BOT_WORKSPACE` / `ADA_BOT_PERMISSION` /
  `ADA_BOT_PLANNER_MODEL` / `ADA_BOT_EXECUTOR_MODEL`,且不可写;
  API Key、RPC/插件路径一律不可见。变量名/反向方法名/对话模式
  枚举的单源在 `seam/control` 词表(批 4),TS 类型见 @ada/sdk 生成的
  `BotEnvName`/`HostReverseMethod`/`ExecMode`/`ToolTag`——写字面量时
  对着类型写,拼错在类型层就能发现。

`node:*` 已实现:`fs/path/os/events/buffer/crypto/http/https/net/dns/
zlib/stream/string_decoder/querystring/readline/timers/perf_hooks/
process/tty/assert/child_process/url`。边界:

- `node:fs` 只挂 `/workspace`,且有策略装饰器时可能不安装
  (import 明确失败);要策略保护用 `ada:fs`,不要用 node:fs 绕;
- `node:child_process` 只有 `execFile/execFileSync`(参数数组,不经
  shell 解析,走 shell seam);`spawn/fork/exec` 调用即抛
  `ERR_NOT_SUPPORTED`;cwd 必须在 `/workspace` 下,options.shell/env 拒绝;
- 未实现(链接期失败):`worker_threads/inspector/async_hooks/
  trace_events/tls/dgram/http2/cluster/module/vm/wasi/v8/domain/
  punycode/constants/console/stream/web`。完整矩阵见仓库
  `ada_go/docs/node-compat.md`。

## 6. 事件表

`ctx.on` 观察、`ctx.waterfall` 改写、`ctx.emit` 广播。**事件不是门禁**:
拒绝只能用装饰器/guard。没有 `turn/before` 事件(那是设计稿旧名)。

| 事件 | 方式 | payload 要点 |
|---|---|---|
| `llm/request` | waterfall | 请求对象(含 messages/sessionId/turnId),改写后 `next(req)`;注入上下文走这里(§7) |
| `llm/stream` | waterfall | 流式增量 delta,可过滤/改写 |
| `llm/response` | on | 模型响应(观察) |
| `llm/error` | on | 模型调用失败 |
| `tools/pre-execute` / `tools/execute` / `tools/post-execute` | waterfall | 工具调用前后;改写参数/结果,不是拒绝通道 |
| `tools/result` | on | `{call, result}` |
| `tools/progress` | on | 执行中进度;监听失败不影响工具 |
| `agent/turn-end` | on | 一轮结束(文本已截断);回顾/统计从这里起步,全文用 ada:session.history 分页读 |
| `agent/delta` / `agent/usage` | on | 增量/用量快照 |
| `control/update` | emit | 控制层更新;上下文注入上报用它(§7) |
| `fs/observe` / `shell/observe` | on | 文件/命令观察 |
| `workspace/changed` / `workspace/denied` | on | 工作区变更/拒绝 |
| `approval/requested` | on | 审批请求(观察,不是审批本身) |
| `prompts/assemble` / `prompts/assembled` | waterfall / on | 系统提示组装 |
| `plugin:plan/updated` | on | 计划更新 |

会话事件类型(`ada:session.history` 里读到的)是另一套:
`tool/result`、`assistant/message`(单数)等,不要与总线事件混用。

## 7. 注入上下文(以及怎么让用户看见)

「上下文注入」= 在模型调用前把一段内容并入请求,不是发一条用户消息。它默认**隐形**:
只改请求、不写会话,界面上没痕迹。所以注入类插件应当**上报**(上报只是展示,不阻断本轮)。
位置按稳定性选:稳定内容插在首条 `system` 之后,每轮易变的内容追加到请求末尾(前缀缓存)。

| 插件形态 | 上报方式 | 效果 |
|---|---|---|
| 桌面 UI 插件 | `await host.dispatch('host.context.insert',{sessionId,text,source})`(host 从 mygo/go 导入),清单 `ui.capabilities` 声明 `host.context.insert` | 真的插进当前回合,并留一行注入记录 |
| agent 侧插件 | `ctx.emit('control/update',{sessionId,turnId,kind:'context/injected',data:{source,text}})` | 控制层 → 自研 RPC `ev:'update'`(`control.Update` 零映射)→ 宿主只记录展示,不再二次注入 |

```ts
ctx.waterfall("llm/request", (req, next) => {
  if (req && Array.isArray(req.messages)) {
    req.messages = mergeSystem(req.messages, body)          // 真正注入
    if (typeof req.sessionId === "string" && req.sessionId !== "") {
      try {
        ctx.emit("control/update", {
          sessionId: req.sessionId, turnId: req.turnId ?? "",
          kind: "context/injected", data: { source: title, text: body },
        })
      } catch (_err) { /* 上报失败不影响注入 */ }
    }
  }
  return next(req)
}, 50)
```

约定:`source` 为空则整条忽略;`text` 的宿主侧上限只是防护(当前 128 KiB),正常长度
必须完整可回看,限高交给界面滚动区;**同一轮同一 source 只保留一行**
(多步循环重复上报只更新正文);宿主侧上报不会再 `session/inject`。

## 8. 验证

命令与输出判读的单源在 SKILL §六(ada check 单目录/集合/--preset、
--smoke、-json 字段、ada pack 打包)。要点:

- 不要自建 preset/replay 文件验证工具——`--smoke` 已替代;
- 冒烟没有桌面宿主,反向方法(`bus.publish` 等)会 `EUNIMPLEMENTED`,
  工具应降级而不是失败;冒烟结果里出现这条注记是预期;
- 改完调 **plugin_activate** 热重载:保存不自动热载(无文件监听),
  显式激活才换版,失败回滚旧版;落等级目录生成即可装配,不用改 preset。
