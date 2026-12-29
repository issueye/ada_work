# `policy/completion-audit`：回合完成核对小结与契约引用审校

> 契约性质：本文件是 `policy/completion-audit` 的行为契约。改行为先改本文，再改代码与测试。
> 本插件由原先内建在 `core/agent-loop` 的 `completion.go`（`completionGaps`/`completionSummary`）
> 抽离而来；通用循环不再自带小结文案，改由 `agent/turn-finalize` waterfall 挂接。

## 1. 定位与边界

- **是什么**：在回合正常收尾时生成一段「【完成核对】改动 / 验证 / plan / 未完成与不符」
  文本，经 `seam/agent` 的 `EventTurnFinalize` waterfall 追加到 `Result.Text`。
- **不是什么**：
  - 不打回续跑、不取消回合、不修改工具执行结果、不停轮（沿用原口径：只明示差距，由
    模型与用户决定下一步）。
  - **不是宿主 `ExecReport` 的替代品**：桌面/移动端的产物化汇报、契约逐项核对、按模块
    验证结局、崩溃对账与 diff 仍由 `ada_chat` 宿主负责。本插件产出的是**模型回合返回值
    正文尾部的小结**，供子代理结果正文（`subagent` `Summary`）与 RPC `TurnResult.Text`
    消费者参考；它不写 session 业务状态、不参与宿主真相判定。
  - 观察 `tools/result` 只用于记账；不阻断任何工具。

## 2. 挂接点与触发时机

- 挂载 `seam/agent.EventTurnFinalize`（`"agent/turn-finalize"`）waterfall，载荷
  `*seamagent.Result`，通过 `session.FromContext(ctx)` 获取会话与 `Meta`。
- `agent-loop` 在 `finish`（正常完成路径，含模型空正文被循环写入 `【未完成】…` 兜底
  的情形）调用；`abort`（取消、上游错误、步数到限）不调用。
- 插件只返回修改后的 `res.Text = res.Text + summary`，保留 `*res` 其余字段不动（且
  `agent-loop` 侧也只会采纳 `Text`）。
- 回合记账清理：监听 `agent/turn-end` 删除该 `(sessionID, turnID)` 的内存状态（在
  `finish` waterfall 之后触发，不会提前清掉收尾所需数据）；另设 1024 活跃轮容量兜底，
  无定时器。

## 3. 与旧内置小结相比修正的三处口径偏差

旧内置 `turnTracker` 存在三处与桌面宿主严格口径冲突的简化：

1. **验证判定过松**：旧实现只要在写入后跑过任意 `run_shell`（哪怕 `ls`/`echo`）就置
   `verified=true`，小结写「验证:写后已跑命令验证」，而宿主 `ExecReport` 同一轮却报
   「有写入但无验证记录」。现在改为**严格已确认验证**（见 §4.2），宁漏记不误报。
2. **plan 跨轮翻旧账**：旧实现对该轮 `latestPlan` 的全部步判未完成，即使本轮根本没动
   plan、只是闲聊，也会在 Subagent/Result 文本上追加历史未完成步。现在**只有本轮成功
   调用过 `plan_set`/`plan_update` 时才核对 plan 步**（`plan` 事件本身不带 `TurnID`，
   以本轮工具记录为锚），纯问答/未动 plan 轮次不翻历史计划。
3. **写入工具名单太窄**：旧实现只认 `write_file`/`edit_file` 硬编码名，漏掉 `apply_patch`
   等写工具与带 `write` tag 的插件写工具。现在与宿主 `exec_report.go` 同一口径：
   `Tags` 非空时看是否含 `tools.TagWrite`；`Tags` 为空时认内置写工具名单
   `write_file`/`edit_file`/`create_file`/`apply_patch`/`delete_file`/`move_file`。

此外，**新增任务契约 `briefRefs` 悬空/已取代检查**（当 `session.Meta().Brief != nil` 时），
在模型最终交卷前就把引用错误写进小结提醒，减少宿主汇报再兜底成风险项的来回。

## 4. 判定细则

### 4.1 工具计数与写入识别

- 监听 `tools.EventResult`（载荷 `map[string]any{"call": tools.CallInfo, "result": tools.Result}`）：
  - `toolCalls` 每收到一次结果加 1（按 `call.ID` 非空去重）；`StatusDenied` 计入调用数但
    不视为成功写入/验证（沿用旧 tracker 对 denied 不计成败的思路）。
  - `planTouched`：工具名 `plan_set` 或 `plan_update` 且 `tr.Status == tools.StatusOK`。
  - 写入成功：工具满足 §3 写入口径且 `tr.Status == tools.StatusOK` → `writes++`、记录
    目标路径（`path`/`file`/`filePath`/`to`/`target` 首个非空字段）并**重置 `verified=false`**
    （后写的文件覆盖先跑的验证，与宿主「写入后未跑对应模块验证」方向一致；插件不按
    模块细分时采用更保守的整体重置）。

### 4.2 严格已确认验证（`verified`）

仅在 `writes > 0`（本轮已有写入）后的一次 `run_shell`（或 `shell`）调用满足以下全部
条件时置 `verified=true`：

1. `tr.Status == tools.StatusOK`（工具错误/超时/拒绝不算通过）；
2. 命令文本 `command`（兼容 `cmd` 字段）按 `&&` 分段后，**每一段**剥掉前导环境赋值后
   都以已知验证命令前缀开头（忽略大小写与多余空白）：
   - `go test`、`go vet`、`go build`
   - `npm test`、`npm run test`、`npm run typecheck`、`npm run lint`
   - `pytest`、`python -m pytest`、`python3 -m pytest`
   - `cargo test`、`make test`、`dotnet test`
3. 不含掩盖退出码或复合拼装的符号：`||`、单管道 `|`、`;`、`>`（重定向掩盖/改写输出文件
   场景不作严格通过）；也不以 `echo`/`printf` 开头。
- 插件声明 `validation` tag 的工具**不置 `verified`**（与宿主「自报 validation 未经
  宿主核对不作验证完成证据」口径一致）。
- 文案随之改为：
  - 通过：`验证:写后已跑已知验证命令(宿主仍按模块复核)。`
  - 未通过：`验证:写后未确认已知验证通过。` 并记差距 `本轮有写入但未确认已知验证通过(未跑已知构建/测试命令或验证未通过)`。

### 4.3 差距清单（`gaps`）

- 空正文：若输入文本以 `【未完成】本轮无正文产出` 开头（循环空正文兜底），记
  「本轮无正文产出(只有思考或流被截断),任务未完成」。
- 纯问答豁免：`writes == 0 && !planTouched && toolCalls < exploreOnlyToolThreshold(8)` 时，
  **不生成小结**（返回空 summary），与原口径一致。
- 探索型零交付：`writes == 0 && !planTouched && toolCalls >= 8` →
  「已调用 N 次工具只探索、零写入且未建 plan,未落盘任何交付物」。
- `planTouched` 为真时读 `latestPlan`（取 `Source` 为空或 `plan.EventSource` 的最后一条
  `plan.EventUpdated` 事件，用 `plan.Decode`）：
  - 步 `Status != completed` → 「plan 第 i 步「…」未完成」（`blocked` 写「阻塞未完成」）；
  - 步 `Status == completed && Acceptance != "" && Evidence == ""` → 「已标完成但缺证据(验收:…)」；
  - 契约关联检查（`Brief != nil`）：步 `BriefRefs` 中任一引用不在当前契约活动条目 id 集合
    （`Deliverables + Acceptance` 且 `SupersededBy == ""`，比较忽略大小写）内 →
    「plan 第 i 步 briefRefs 引用悬空或已取代条目 <id>」。被取代的旧条目 id 同样在此报出，
    提示模型把 `briefRefs` 改挂到新条目。
- 差距最多展示前 8 条，超出附「…等 N 项」；无差距时写「剩余:无。」。

### 4.4 小结格式

沿用可识别的 `【完成核对】` 段头，以 `\n\n` 追加在原正文之后：

```text
【完成核对】改动:<排序后的文件列表>。验证:<§4.2 验证句>。plan:<done>/<total> 步完成。未完成/不符:<gaps 用「；」连接>。
```

（无改动写「本轮无文件改动。」或写入数>0但路径未知写「改动:已写入(路径未记录)。」；
未动 plan 且无 plan 快照时不写 `plan:` 段；纯问答豁免返回空串。）

## 5. 配置与 preset

- 无可选配置字段（零配置启用）。依赖 `tools` 总线事件与 `session` ctx，无必需服务
  inject（不与 `tools` 生命周期绑死）。
- 随发布 `rpc-release`（`presets.ps1` 的 `$rpcAllow`）与 `examples/rpc/rpc.preset.json`
  默认启用——覆盖主会话、旁聊、任务会话与子代理会话的正常完成轮次，与旧内置小结
  作用域一致（`completionGaps` 对非 robot 会话同样保留原有 plan/探索差距判定）。
- 未启用该插件的 `agent-loop`：正常轮次 `res.Text` 只含模型输出（空正文仍带
  `【未完成】` 兜底），不追加 `【完成核对】` 段。自定义旧 preset 若需保留小结文本，
  需在 `enable` 加入 `completion-audit`；已安装运行包需重新打包 `ada` 二进制生效。
