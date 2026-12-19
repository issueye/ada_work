# tool-helper:工具发现与按名调用

> 目录:`plugins/tool/tool-helper`(TS 插件)。它不实现任何具体能力,只是把
> `tools` 注册表本身暴露成两个模型工具:`tool_find` 与 `tool_exec`。
> 脚本侧入口是 `ada:tools`(`list` / `invoke`),见
> [plugin-authoring.md](plugin-authoring.md)。

## 0. 随包技能（模型侧说明）

`tool-helper` 自带一份技能 `tool-guide`（`skills/tool-guide/SKILL.md`，清单里用
`${PLUGIN_PATH}` 声明）。它给模型讲三件事：工具索引是什么、`tool_find` 怎么问
（`query`/`limit`/`verbose`）、`tool_exec` 怎么调（`name`/`args`/`timeoutMs`），
以及失败怎么读（`denied` / `timeout` / 结果被 32 KiB 预算截断时改用分页读）。

为什么让插件自带而不是写进系统提示：这份说明只在**工具很多、需要两段式访问**的
产品里才有意义，跟着插件走才不会在没装 `tool-helper` 的产品里白占上下文。正文
由 `platform/host/cli` 的 `TestToolHelperShipsGuideSkill` 守着（声明、文件、关键边界
缺一就红）。

## 1. 目的

工具变多以后,把全部工具塞进模型请求既贵又容易选错。`tool-helper` 提供两段式用法:

1. `tool_find` 按名字/摘要/标签过滤,先看有哪些工具、参数长什么样;
2. `tool_exec` 按名字调用其中任意一个,参数放在 `args` 对象里。

这不是第二条执行路径:两个工具都通过同一个 `tools.Registry`。目标工具的
**guard、审批、沙箱、超时、caps、事件**全部照常执行,`tool_exec` 只负责转发。

## 2. 文件

```text
plugins/tool/tool-helper/
  plugin.ts             插件与两个工具的实现(ada:tools)
examples/tool-helper/
  toolhelper.preset.json  agent 栈 + tool-helper + text-helper
  replay.jsonl           find → exec(write_file) → 汇总
  workspace/a.txt        只读示例文件
```

实现是 TS:不再注册进 `platform/host/builtins`;`ada:tools.list/invoke` 由 bridge
按调用作用域提供,内层调用仍走同一个 `tools.Registry.Invoke`。

## 3. 工具

| 工具 | 参数 | 行为 |
|---|---|---|
| `tool_find` | `query`(可空)、`limit`、`verbose` | 列出可见工具;`query` 对名字/摘要/标签做不区分大小写的子串匹配;`verbose` 附带输入 schema |
| `tool_exec` | `name`(必填)、`args`(对象,默认 `{}`)、`timeoutMs`(可选,最大 600000) | 通过 `tools.Registry.Invoke` 调用目标工具,并把目标的结果/状态原样返回 |

`tool_find` 只列未被 `Restrict` 隐藏的工具;`tool_exec` 即使按名字命中被限制的工具,
`Registry.Invoke` 仍会返回 `denied`。

### 3.1 结果与状态

- `tool_exec` **透传**目标工具的结果状态(`ok`/`error`/`denied`/`timeout`),不把失败改写成成功;
- 目标工具的 `Content` 原样回到模型(没有内容时补一句「目标工具没有输出」);
- 目标工具自己的 `tool/result` 事件照常发出,这次嵌套调用在审计里可见。
- 目标工具的**运行期进度**沿用外层 `tool_exec` 的调用 id 与轮次/步骤坐标(`Origin` 仍为 `tool_exec`):前端只渲染外层卡片,所以经 `tool_exec` 委派的子代理在运行中也能从这张卡片打开实时子会话抽屉;进度细节与直接调用时相同,结束后再由最终结果替换为完整回放。

## 4. 执行语义

1. **同一注册表**:`tool_exec` 调 `Registry.Invoke`,因此目标工具的 guard/pre-execute/
   execute/post-execute/超时策略都会再跑一遍;审批策略需要二次确认时会二次确认,不会绕过。
2. **不绕过 caps**:目标工具检查调用方能力时看到的是同一个会话与调用点。
3. **递归防护**:
   - `tool_exec` 永远不能调用 `tool_exec` 自身(默认 deny,即使配置漏写也强制加回);
   - 间接递归(目标 JS 工具再调 `tool_exec`)会触发执行层的「同一运行时嵌套调用」保护,
     以错误收场,不会死锁;
   - TS 版不再使用 `maxDepth` 的 context 计数(脚本拿不到调用链 ctx),`deny` 是唯一开关;
     需要更严格的隔离时用 `deny` 把相关工具列进来。
4. **超时**:`timeoutMs` 可给本次嵌套调用附加预算(最大 10 分钟);未传时不额外加一层
   短预算,由目标工具自己的 `ToolDef.Timeout` 决定(例如 `subagent` 用档案的
   `timeoutSeconds`,`read_file` 等仍按自己的默认超时)。`tool_exec` 的
   `ToolDef.Timeout` 放到参数允许的 10 分钟上限,作为外层总护栏;显式 `timeoutMs`
   由脚本作为内层 `context` 截止时间传入。内层调用上下文已经截止/取消时,
   `tools.Registry` 不再进入 `tools/post-execute` 改写——否则后置策略会在无预算的
   上下文里失败,把真正的子代理超时摘要覆盖成“post-execute 超时”的误导性错误。
   `TestSubagentTimeoutNotMaskedByPostExecute` 与
   `tools.TestTimeoutKeepsResultWhenPostExecuteHasNoBudget` 守住该边界。
5. **JS 工具可被调用**:`tool_exec` 是 Go 工具,目标 JS 工具运行在自己的 worker 上;
   从 Go 调用不会触发同一 runtime 的嵌套死锁(与 JS 插件里再调自己不同)。
6. **并发**:`tool-helper` 声明 `stateless: true` / `runtime.pool = 8`,`subagent-helper`
   同样池化;多个 `tool_exec` 与多个 `subagent` 分别按轮询进入独立 Runtime,不会
   因为第一个子代理长时间运行而让后面的调用卡在单 worker 队列里直到外层超时。
   每个槽位有自己的调用归因栈,内层进度仍按各自外层调用 id 落回对应卡片;
   超过 8 路的突发调用会排队等待空闲槽位。

## 5. 配置

preset 里对 `tool-helper` 的 patch:

| 字段 | 默认 | 说明 |
|---|---|---|
| `deny` | `[]`(另有强制 `tool_exec`) | 禁止被 `tool_exec` 调用的工具名列表 |
| `defaultLimit` | 20(1–100) | `tool_find` 的默认返回条数 |
| `autoInject` | `false` | 每次 `llm/request` 注入一条「工具索引」system 消息 |
| `exposeAll` | `true` | `true`=所有工具都已直接暴露,不需要索引 |
| `expose` | `[]` | 已直接暴露的工具名;须与 `agent-loop` 的 `toolsExpose` 同一份(见 [tool-exposure.md](tool-exposure.md)) |
| `maxIndexTools` | 80(1–100) | 索引最多列多少个工具,超出提示用 `tool_find` 查全部 |
| `maxDescRune` | 60(0–200) | 每条说明截断到多少字符 |
| `maxIndexBytes` | 4096 | 索引总字节预算 |

`deny: []` 不可能放开对 `tool_exec` 自身的禁止——代码在读取配置后无条件加回。
`maxDepth` 在 TS 版不再使用(见 §4.3)。

索引注入的优先级是 **90**(技能清单 100、记忆 120、后台结果 150 之后):技能是「怎么做」,
工具索引是「能用什么」。开 `autoInject` 需要宿主提供 `ctx.waterfall`,缺失时装配期直接报错。

注入后还会经 `control/update`（`kind: context/injected`）上报,桌面显示成
**「上下文注入 · 工具索引」** 过程行(默认收起,展开是完整工具清单);来源标签用
`injectSource` 改(默认 `工具索引`)。上报失败只影响展示,不影响本轮。

## 6. 运行

```powershell
go run ./cmd/ada up    --preset examples/tool-helper/toolhelper.preset.json
go run ./cmd/ada agent --preset examples/tool-helper/toolhelper.preset.json -message "找到写文件的工具并调用"
```

示例回放:先 `tool_find` 查 `write` 相关工具,再 `tool_exec` 调用 `write_file` 写入
`out.txt`;真实端点把 `disable` 改掉并 patch `llm-openai` 即可。

## 7. 测试

```powershell
go test ./platform/bridge -run TestJSToolHelper -v
go test ./platform/host/cli -run 'TestUpToolHelper|TestAgentToolHelper'
```

| 场景 | 用例 |
|---|---|
| 过滤/limit/verbose schema | `bridge.TestJSToolHelper` |
| 转发、状态与 details 透传、未知工具、自身递归拒绝、deny、timeoutMs、内层调用元数据 | `bridge.TestJSToolHelper` |
| 经 `tool_exec` 调用的子代理:运行期进度归属外层调用 id、实时快照与最终 details | `bridge.TestSubagentProgressThroughToolExec`、`bridge.TestHostToolsInvokeKeepsOuterCallID` |
| 多路 `tool_exec → subagent` 同时进入独立槽位、各自在结束前上报 running 快照 | `bridge.TestSubagentProgressThroughConcurrentToolExec` |
| `tool_exec` 外层预算允许显式 `timeoutMs` 放大到 10 分钟 | `bridge.TestToolExecTimeoutBudget` |
| 装配(TS 插件 + 清单) | `cli.TestUpToolHelper` |
| 端到端:TS 工具调用另一个 TS 工具并落盘 | `cli.TestAgentToolHelper` |

## 8. 已知边界

1. **不是隐藏能力**:`tool_exec` 只能调用注册表里已经存在的工具;它不会绕过
   `Restrict`、没有发现新能力。
2. **审批可能触发两次**:外层 `tool_exec` 与目标工具各自经过审批链;这是有意的
   fail-closed 行为,不做特殊豁免。
3. **结果体积**:目标结果原样返回,没有额外的截断;目标工具自己的截断/脱敏策略负责体积。
4. **无跨会话状态**:不缓存、不记忆本轮用过哪些工具;需要记忆时用 `memory-helper`。
5. **正则/模糊匹配**:`tool_find` 只做子串匹配,不做同义词或向量检索。
6. **发布默认开启**:`agent-release`/`workspace-release` 的 allowlist 包含 `tool-helper`;
   若要收紧,可在 preset 的 `disable` 里去掉它,或配置 `deny` 列表。
7. **内层调用与脚本同运行时**:`tool_exec` 是 TS 工具,它调用另一个 TS 工具时走的是
   对方的运行时;调用自己会被 deny 挡住,间接回到自己由执行层的可重入保护兜底。
