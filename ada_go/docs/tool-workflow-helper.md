# 机器人任务编排:workflow-helper

> TS 工具插件,`plugins/tool/workflow-helper`。把「谁做什么、先做哪个」写成**数据**,
> 由 leader 一次跑完,每一步派给项目组里的某个成员,结果按顺序拿回来。
>
> 相关:[tool-team-helper.md](tool-team-helper.md)(派活与任务的状态机)、
> [tool-bot-helper.md](tool-bot-helper.md)(机器人之间怎么发消息)、
> [team.md](../../ada_chat/docs/team.md)(项目组与任务会话)。

## 1. 它编排什么

编排的是**机器人之间的分工**,不是「模型按什么顺序调工具」:

```json
{
  "workflow": "ship",
  "description": "两个人接力做登录",
  "steps": [
    {"id": "api", "bot": "小B", "task": "补登录接口:只做 /login 与 token 校验"},
    {"id": "ui",  "bot": "小C", "task": "接页面:用上一步的结果 → $.api.result", "when": "$.api.ok"},
    {"id": "note", "bot": "小A", "task": "写变更说明", "allowFailure": true}
  ]
}
```

每一步 = **派给谁 + 派什么活**。执行由宿主完成:`ada:host.invoke("team.assign", …)`,
因此工具 scope、审批、任务会话、结果回传、并发上限全部沿用项目组那一套——插件只决定
「按什么顺序派、派给谁、失败怎么办」。

**为什么默认同步**(`wait:true`):编排的意义是「前一步的结果决定后一步」。异步派发会让
后面的步骤拿不到上一步输出,编排退化成一堆互不相关的任务。需要并行/纯派发时写
`"wait": false`(这一步只算「已派发」,结果不回来)。

## 2. 定义格式

工作区 `workflows/<name>.json`(目录可用插件配置 `dir` 改,默认 `/workspace/workflows`):

| 字段 | 说明 |
|---|---|
| `workflow` | 编排名(缺省用文件名) |
| `description` | 一句话说明,面板与 `workflow_list` 会显示 |
| `steps` | 非空数组,上限 50 步;**id 唯一** |

每一步:

| 字段 | 必填 | 说明 |
|---|---|---|
| `id` | ✓ | 步骤 id;结果写进值表 `values[id]` |
| `bot` | ✓ | 派给哪个成员:**成员 id 或唯一名字**,必须在同一个项目组里 |
| `task` | ✓ | 任务说明(目标 / 范围 / 验收);支持 `$.上一步.结果` 替换 |
| `title` |  | 任务标题,缺省用步骤 id |
| `wait` |  | 默认 `true`(同步等结果);`false` 为异步派发 |
| `timeoutSeconds` |  | 同步等待上限,默认取 `defaultTimeoutMs/1000`,最大 1500 秒 |
| `when` |  | 受限表达式,为假则跳过这一步并记进 `skipped` |
| `retry` |  | `{max ≤ 5, backoffMs ≤ 30000}`;失败重试 |
| `allowFailure` |  | 失败也继续;结果照常写进值表 |

**未知字段直接报错**——定义是数据契约,拼错不能被静默忽略。

执行时 `workflow-helper` 会把 `bot` 解析成数字 `botId` 再调用 `team.assign`：可以直接写数字
`botId`，旧编排里的唯一成员名会通过 `team.info` 解析；重名或找不到时明确报错，要求改用数字 ID。
（`team_assign` 工具本身不接受名字，只接受数字 `botId`。）

## 3. 值表与 `when`

- 每步结果写进值表:`values[step.id] = {ok, status, text, result, taskId}`;
  `text` 与 `result` 是同一段文本(写定义时两种都认);
- 参数(目前是 `bot` / `task` / `title`)里的 `$.步骤.字段`:
  - 整段就是路径(`"task": "$.api.result"`)→ 保留原类型;
  - 嵌在文本里(`"task": "接 $.api.result 做页面"`)→ 按文本替换,对象取 JSON;
- `when` 只允许:路径、字面量(字符串/数字/true/false/null)、`==` `!=` `>` `>=` `<` `<=`、
  `&&` `||` `!`、括号。字符串要加引号(`$.api.status == "done"`),裸标识符会报错;
- `when` 的结果必须是布尔。

## 4. 检查点与续跑

- 每完成一步写一次 `<工作区>/.ada/workflow/runs/<runId>.json`(`values` + `completed` +
  `skipped` + `failed` + `workflow`);
- `workflow_run` 返回 `runId`;`workflow_run {name, runId, resume: true}` 跳过已完成步骤,
  只重派失败或没轮到的步骤——适合「第 5 步失败、修完接着派」;
- 写盘失败(只读工作区)只放弃检查点,并在结果里说明「runId 无法用于续跑」。

## 5. 工具

| 工具 | 参数 | 返回 |
|---|---|---|
| `workflow_list` | 无 | 有哪些编排、各几步、说明;没有定义时给出怎么写 |
| `workflow_show` | `name` | 每一步派给谁、做什么、条件与重试 |
| `workflow_run` | `name`、`input?`、`runId?`、`resume?` | 每步状态与结果文本、`runId`、`completed`/`skipped` |

`input` 是初始值表(键名不能和步骤 id 重名,否则会覆盖步骤结果,插件直接拒绝)。

## 6. 已知边界

| 边界 | 原因 / 替代 |
|---|---|
| **没有并行分支** | 一次派活可以异步(`wait:false`),但编排本身顺序执行;要并行就写多条 `wait:false` 的步骤,或直接在 leader 会话里发多个 `team_assign`。 |
| 只能在项目组里用 | 派活走 `team.assign`,成员来自当前项目组;不在组里会报「没有项目组」。先 `team_create` 或让用户拉人。 |
| 不知道成员的实时状态 | 编排只按顺序派;成员忙碌/停止由宿主排队或拒绝,错误会落在那一步的 `status` 里。 |
| 步骤参数目前不展开工具参数 | 编排不直接调工具,只派活;要调工具是成员自己的事。 |

## 7. 界面(桌面插件)

插件带一段 `ui`(`kind: ts`,见 [ui-plugin-integration.md](ui-plugin-integration.md)):

| 项 | 值 |
|---|---|
| 组件 | `ui/WorkflowCard.tsx` |
| 槽位 | `dialog.layer`(`order 30`,标题「任务编排」) |
| 宿主能力 | `host.workflow.get` / `host.workflow.save` / `host.workflow.delete` |

面板是**任务编排编辑器**:

- 左侧是工作区里的编排清单(**可以有多条**),点一条切到它;
- 右侧画布把步骤画成一条竖排节点链(节点间由模板画连接条),每个节点显示
  `id`、**派给谁**、任务说明,并按**最近一次运行**上色(完成绿 / 失败红 / 跳过灰);
- 编辑:`新建` → 「+ 派活步骤」 → 点节点改 id / 成员 / 任务说明 → 上移 / 下移 / 删步骤 → `保存`;
  `删除`是两步确认。

**面板不跑编排**:执行仍由模型调 `workflow_run`(那里才有任务会话、审批与超时)。
面板写入只落定义文件,与 agent 侧共用同一份 JSON。

宿主的读取口径(`ada_chat/internal/plugins/workflow.go`):

- 工作区用 `BotInfo.Resolved`(`App.EffectiveWorkspace`),因为很多机器人的「项目目录」留空,
  实际 cwd 是机器人家目录;
- 定义读 `workflows/*.json`,运行记录读 `.ada/workflow/runs/*.json`(取每条编排最近一次);
- 保存只校验最低契约(名字合法、`id` 唯一、`bot` 与 `task` 非空),更细的字段(参数、
  `when`、`retry`)交给 agent 侧运行前校验——两套校验各守一段,不互相复制。

## 8. 验证

| 用例 | 守的是什么 |
|---|---|
| `TestJSOrchestrationAssignsInOrder` | 按顺序派活;`when` 为假跳过;`$.api.result` 进下一步任务说明 |
| `TestJSOrchestrationRetryAndResume` | 失败一步重试成功;派活次数与成员对得上 |
| `TestJSOrchestrationResumeSkipsCompleted` | 第一次失败留下检查点;`resume:true` 只重派失败那一步 |
| `TestWorkflowHostServices`(ada_chat) | 面板数据:列定义、`bot:<成员>`、最近一次运行只取最新、坏定义只影响自己 |
| `TestWorkflowHostSave`(ada_chat) | 保存/覆盖只写一份定义文件;缺 `bot` / 缺 `task` / 重复 id 一律不落盘 |
| `TestWorkflowPanelShowsCanvasNodes`(ada_chat) | 画布把步骤画成节点链,成员与状态正确 |

门禁:`go test ./platform/bridge/ -run TestJSOrchestration`、`ada check ./plugins/tool/workflow-helper`、
`pwsh scripts/guard.ps1`。
