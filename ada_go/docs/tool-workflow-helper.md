# 流程编排:workflow-helper

> TS 工具插件,`plugins/tool/workflow-helper`。把「多步工作」写成**数据**,一次跑完,
> 按步骤把结果交回模型。
>
> 相关:[tool-exposure.md](tool-exposure.md)(工具怎么暴露)、[tool-subagent-helper.md](tool-subagent-helper.md)
> (`agent` 步骤委派给谁)、[subagent.md](subagent.md)(子代理边界)。

## 1. 为什么是插件、为什么是数据

| 问题 | 答案 |
|---|---|
| 为什么不是 `platform/flow`? | flow 的步骤词汇是「调内核服务」(`service`/`method`),模型要的是「调工具 / 派子代理 / 问模型」。让 flow 认识 agent 词汇违反 P1/P2。这里只借 flow 的**语义约定**(值表、`when` 表达式、重试、超时、检查点),不复制实现。 |
| 为什么定义放文件? | 流程是配置不是代码:模型用 `write_file` 就能加一条新流程,不需要重启进程,也不需要改 preset。 |
| 为什么在 TS 里跑? | `ada:tools` / `ada:subagent` / `ada:llm` / `ada:fs` 已经把三种能力都给了脚本;Go 侧不需要新增插件,也不必给工具插件开代码预算例外。 |

## 2. 定义格式

工作区 `workflows/<name>.json`(目录可用插件配置 `dir` 改,默认 `/workspace/workflows`):

```json
{
  "workflow": "release-check",
  "description": "发布前检查",
  "steps": [
    {"id": "build", "tool": "run_shell", "args": {"command": "go build ./..."}, "timeoutMs": 300000},
    {"id": "vet", "tool": "run_shell", "args": {"command": "go vet ./..."}},
    {"id": "report", "agent": {"prompt": "$.build.text"}, "when": "$.build.ok == true"},
    {"id": "notes", "llm": {"prompt": "$.vet.text", "system": "只列风险,不要复述"}}
  ]
}
```

| 字段 | 说明 |
|---|---|
| `workflow` | 流程名(缺省用文件名) |
| `description` | 一句话说明,`workflow_list` 会显示 |
| `steps` | 非空数组,上限 50 步;**id 唯一** |

每一步:`id` + 三选一的动作 + 可选控制字段。

| 动作 | 写法 | 落到哪 |
|---|---|---|
| `tool` | `"tool": "<工具名>", "args": {...}` | `ada:tools.invoke`(同一个 tools 注册表,scope / guard / 审批 / 超时 / caps 照常生效) |
| `agent` | `"agent": {"prompt": "..."}` 或 `"agent": {"agent": "explore", "prompt": "..."}` | `ada:subagent.run`(父会话与工具范围由宿主补全) |
| `llm` | `"llm": {"prompt": "...", "system": "...", "model": "..."}` | `ada:llm.complete`(走同一条 `llm/request` 改写链) |

控制字段:`when`(受限表达式)、`retry`(`{max, backoffMs}`,max ≤ 5)、`timeoutMs`、`allowFailure`(失败也继续)。
**未知字段直接报错**——定义是数据契约,拼错不能被静默忽略。

## 3. 值表与 `when`

- 每个步骤的结果写进值表:`values[stepId] = {ok, status, text, details}`;
- 参数里**整段**是 `"$.step.field"` 的字符串会被替换成上一步的结果(与 flow 的 `use.args` 一致;
  嵌在句子中间的 `${...}` 不做替换,需要拼接时先用一步 `llm` 或 `llm` 的 `prompt` 组装);
- `when` 只允许:路径、字面量(字符串/数字/true/false/null)、`==` `!=` `>` `>=` `<` `<=`、
  `&&` `||` `!`、括号。**没有函数调用、没有赋值、没有 I/O**;
- `when` 的结果必须是布尔(裸路径会按真值判定,数字等非布尔裸值报错)。

## 4. 检查点与续跑

- 每完成一步写一次 `<工作区>/.ada/workflow/runs/<runId>.json`(`values` + `completed` + `skipped`);
- `workflow_run` 返回 `runId`;`workflow_run {name, runId, resume: true}` 会跳过已完成步骤,
  只重跑失败或没轮到的步骤——适合「第 30 步失败、修完接着跑」;
- 写盘失败(只读工作区)只记日志、不打断流程,并在结果里说明「runId 无法用于续跑」。

## 5. 工具

| 工具 | 参数 | 返回 |
|---|---|---|
| `workflow_list` | 无 | 工作区里有哪些流程、各几步、说明;没有定义时给出怎么写 |
| `workflow_show` | `name` | 步骤清单(动作、`when`、重试、超时)+ 值表写法提示 |
| `workflow_run` | `name`、`input?`、`runId?`、`resume?` | 每一步的状态与文本、`runId`、`completed`/`skipped` |

`input` 是初始值表(键名不能和步骤 id 重名,否则会覆盖步骤结果,插件直接拒绝)。

## 6. 已知边界(明确不做)

| 边界 | 原因 / 替代 |
|---|---|
| **没有并行分支** | jsrt 单线程,宿主工具调用是同步的,`Promise.all` 也不能真并发。要并行:用多条 `subagent`(各自跑在宿主执行链上)或 `background-helper` 起后台命令。 |
| 没有 `event` 步骤 | 流程只做「调能力」,不做广播;需要通知用 `notify_user` 工具步骤。 |
| 检查点只在本机 | 跨机器恢复不在范围内(那是 runId 与服务端存储的事)。 |
| 步骤不跨进程 | `workflow_run` 在工具调用内同步跑完,长流程靠 `timeoutMs`(默认 600s,上限 1800s)兜住;超长任务用 background/subagent 拆出去。 |

## 7. 装配与配置

```json
{
    "workflow-helper": {
        "dir": "/workspace/workflows",
        "runsDir": "/workspace/.ada/workflow/runs",
        "agent": "explore",
        "model": "",
        "defaultTimeoutMs": 600000
    }
}
```

- 清单 `inject.required`: `tools` / `fs` / `subagent` / `llm`。**四个都必需**——
  静态 import 的 `ada:*` 模块缺一个就会装配失败,缺依赖时应当停在 `pending`(P6)而不是半个工具;
- 发布 preset 已经把 `workflow_list` / `workflow_show` / `workflow_run` 直接暴露
  (`scripts/package.ps1` 的 `$exposeTools`,同时写进 `agent-loop.toolsExpose` 与 `tool-helper.expose`),
  并把插件加进 `$agentAllow`;要关掉它就写进 preset 的 `disable`。

## 8. 界面(桌面插件)

插件带一段 `ui`(`kind: ts`,见 [ui-plugin-integration.md](ui-plugin-integration.md)):

| 项 | 值 |
|---|---|
| 组件 | `ui/WorkflowCard.aui` |
| 槽位 | `dialog.layer`(`order 30`,标题「流程编排」) |
| 宿主能力 | `host.workflow.get`(读)、`host.workflow.save`(写定义)、`host.workflow.delete`(删定义) |

面板是**画布编辑器**:

- 左侧是工作区里的流程清单(**可以有多条**),点一条切到它;
- 右侧是画布:按步骤顺序画成一条竖排节点链(节点之间由模板画连接条),
  每个节点显示 `id`、动作类型(`tool:xxx` / `agent` / `llm`)与内容预览,
  并按**最近一次运行**给节点上色(完成 / 跳过 / 失败);
- 编辑:`新建`一条流程 →「+ 工具 / 子代理 / 模型」加节点 → 点节点改 `id`/内容/args(JSON)
  → 上移 / 下移 / 删步骤 → `保存`(写回 `<工作区>/workflows/<名字>.json`);`删除`是两步确认。

为什么画布是竖排而不是自由连线的 DAG:引擎是**顺序执行**的,没有并行分支
(见 §6)。画成一串节点就是它的真实语义;等引擎支持分支时再换布局,否则图会撒谎。

**面板不跑流程**:执行仍由模型调 `workflow_run`(那里才有工具 scope、审批与超时)。
面板写入只落定义文件——它与 agent 侧的 `workflow-helper` 共用同一份 JSON,冲突只影响下一次运行。

宿主(`ada_chat/internal/plugins/workflow.go`)读两处数据:工作区 `workflows/*.json`
(名称、说明、步骤原始 JSON)与 `.ada/workflow/runs/*.json`(最近一次:
`completedIds`/`skippedIds`/`failed`/`updatedAt`)。运行记录里的 `workflow` 名字由插件落盘时写入,
面板据此把「运行」对到「定义」上;单条定义写坏只让那一行报错,不拖垮整块面板。
保存时宿主只校验最低契约(名字合法、`id` 唯一、`tool/agent/llm` 三选一),更细的字段校验
留在 agent 侧运行前做——两套校验各守一段,不互相复制。

## 9. 验证

| 用例 | 守的是什么 |
|---|---|
| `TestJSWorkflowListShowRun` | 列/看/跑;`when` 为假真的跳过;值表替换把前一步结果递进去;内层工具拿到会话身份(`session=`/`turn=` 非空) |
| `TestJSWorkflowRetryAndFailure` | `retry.max=1` 时失败一次后成功、`boom` 被调 2 次;失败步之后的步骤不执行 |
| `TestJSWorkflowResume` | 第一次失败留下检查点,`resume:true` 跳过已完成步骤,只重跑失败那一步 |
| `TestJSWorkflowAgentStep` | `agent` 步骤经 `ada:subagent` 委派成功(说明父会话身份传到了子代理) |
| `TestWorkflowHostServices`(ada_chat) | 面板数据:列定义、步骤动作类型、最近一次运行只取最新、坏定义只影响自己 |
| `TestWorkflowHostWithoutSession`(ada_chat) | 没有会话时给可读原因,而不是空列表 |
| `TestWorkflowHostSave`(ada_chat) | 保存/覆盖只写一份定义文件、非法输入不落盘、删除后快照归零 |
| `TestPluginTrayOpensWorkflowPanel`(ada_chat) | 抽屉图标点开的是画布面板(有新建/三种步骤/保存) |

门禁:`go test ./platform/bridge/ -run TestJSWorkflow`、`ada check ./plugins/tool/workflow-helper`、
`pwsh scripts/guard.ps1`。
