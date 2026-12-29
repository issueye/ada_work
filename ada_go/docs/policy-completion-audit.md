# `policy/completion-audit`：回合记账、完成核对与续跑快照

> 契约性质：本文件是 `policy/completion-audit` 的行为契约。改行为先改本文，再改代码与测试。
> 本插件由原先内建在 `core/agent-loop` 的 `completion.go`（`completionGaps`/`completionSummary`）
> 抽离而来；通用循环不再自带小结文案，改由 `agent/turn-finalize` waterfall 挂接。

## 1. 定位与边界

- **是什么**：回合记账唯一处（下沉批B 与原 `agent-loop/turn_tracker.go` 合一，
  双份记账消除，tracker 文件整删）：同类失败连击在 `tools/post-execute` 附
  「【换策略】」提示随结果落盘；正常收尾生成「【完成核对】改动 / 验证 / plan /
  未完成与不符」经 `EventTurnFinalize` 追加；空正文/abort/到限生成
  「【续跑快照】」经 finalize/abort waterfall 追加。工具类别认语义 Tags
  （`write`/`plan`/`shell`/`subagent`），不认硬编码工具名。
- **不是什么**：
  - 不打回续跑、不取消回合、不修改工具执行结果、不停轮（沿用原口径：只明示差距，由
    模型与用户决定下一步）。
  - **不是宿主 `ExecReport` 的替代品**：桌面/移动端的产物化汇报、契约逐项核对、按模块
    验证结局、崩溃对账与 diff 仍由 `ada_chat` 宿主负责。本插件产出的是**模型回合返回值
    正文尾部的小结**，供子代理结果正文（`subagent` `Summary`）与 RPC `TurnResult.Text`
    消费者参考；它不写 session 业务状态、不参与宿主真相判定。
  - 观察只用于记账与附提示；不阻断任何工具、不停轮。denied 不计失败不清
    连击，subagent 到限/超时附收敛提示不计连击，成功清连击。

## 2. 挂接点与触发时机

- 挂载 `seam/agent.EventTurnFinalize`（`"agent/turn-finalize"`）waterfall，载荷
  `*seamagent.Result`，通过 `session.FromContext(ctx)` 获取会话与 `Meta`。
- `agent-loop` 在 `finish`（正常完成路径，含模型空正文与 Terminate 工具收尾空
  正文被循环写入 `【未完成】…` 兜底的情形）调用 finalize；空正文兜底轮先
  追加续跑快照再完成核对（原循环内顺序）。`abort` 路径调用
  `EventTurnAbort`：到限（`Reason=limit`）总是追加快照（非空正文也带，
  快照位置从 error 文案移到正文），普通 abort 只在空正文时追加，不污染
  用户停止/失败的非空展示；已含快照不重复。快照验证口径用本插件严格
  覆盖判定（原 tracker 任意 shell 成功即已验证退役）。
- 失败连击提示挂 `tools/post-execute`（优先级 300，高于 tool-result-cap
  250：先截断后附提示，提示不被截断）；post 未运行（取消/post 报错）时
  `tools/result` 兜底计数、提示丢弃。并行批量观察顺序由 Registry 顺序
  门控保证与调用顺序等价（`Seq/BatchSize`，见 seam-api §3.3）。
- 插件先调 `next` 让下游监听者处理，再把小结**原地追加**到输入对象的
  `Text`（`agent-loop` 侧也只会采纳 `Text`）：任一监听者失败/超时时
  waterfall 返回 error，循环仍从输入对象采纳纯追加的小结，不连带吞掉。
- 回合记账清理：监听 `agent/turn-end` 删除该 `(sessionID, turnID)` 的内存状态（在
  `finish` waterfall 之后触发，不会提前清掉收尾所需数据）；另设 1024 活跃轮容量兜底，
  无定时器。

## 3. 与旧内置小结相比修正的三处口径偏差

旧内置 `turnTracker` 存在三处与桌面宿主严格口径冲突的简化：

1. **验证判定过松**：旧实现只要在写入后跑过任意 `run_shell`（哪怕 `ls`/`echo`）就置
   `verified=true`，小结写「验证:写后已跑命令验证」，而宿主 `ExecReport` 同一轮却报
   「有写入但无验证记录」。现在改为**严格已确认验证**（见 §4.2），宁漏记不误报。
2. **plan 跨轮翻旧账**：旧实现对该轮 `latestPlan` 的全部步判未完成，即使本轮根本没动
   plan、只是闲聊，也会在 Subagent/Result 文本上追加历史未完成步。现在纯问答轮
   不生成小结、不翻历史计划；本轮动过 plan **或有写入**时核对 plan 步（批3 恢复
   抽离前口径：只写不动 plan 时只打印进度不报差距会出现「plan:1/3 步完成。
   剩余:无。」自相矛盾）。
3. **写入工具名单太窄**：旧实现只认 `write_file`/`edit_file` 硬编码名，漏掉 `apply_patch`
   等写工具与带 `write` tag 的插件写工具。下沉批B 起只认 `write` tag，
   硬编码名兜底整删（内置写入工具均已声明，`Invoke` 以注册表快照覆盖
   调用方 Tags 防伪造）；plan/shell/subagent 同理只认身份 tag。

此外，**新增任务契约 `briefRefs` 悬空/已取代检查**（当 `session.Meta().Brief != nil` 时），
在模型最终交卷前就把引用错误写进小结提醒，减少宿主汇报再兜底成风险项的来回。

## 4. 判定细则

### 4.1 工具计数与写入识别

- 监听 `tools.EventResult`（载荷 `map[string]any{"call": tools.CallInfo, "result": tools.Result}`）：
  - `toolCalls` 每收到一次结果加 1（去重键 `call.ID+call.StepID`：`tool_exec`
    内外层同键只记一次，后续步复用同一 `call.ID` 的真实调用照常记）；
    `StatusDenied` 计入调用数但不视为成功写入/验证。
  - `planTouched`：带 `plan` tag 且 `tr.Status == tools.StatusOK`。
  - 写入成功：工具满足 §3 写入口径且 `tr.Status == tools.StatusOK` → `writes++`、记录
    目标路径（`path`/`file`/`filePath`/`to`/`target` 首个非空字段），文件进入
    「待验证覆盖」集合（后写的文件重新待验证，先跑的验证不覆盖它）；路径未记录的
    写入单独计数，无法证明被哪次验证覆盖、永不清（明示无法确认）。
  - shell 写文件同样计改动（批3）：带 `shell` tag 成功且命令含形态明确的
    写入（重定向到文件、`tee`、`cp`/`mv`/`ln`/`install` 末参、`rm`/`mkdir`/
    `touch` 参数、`sed`/`perl -i`、`gofmt -w`、`dd of=`、`git checkout`/
    `restore`/`apply`/`reset`/`clean` 等）时按目标路径记写入（路径未记录的
    明示无法确认）；识别不出不猜。

### 4.2 严格已确认验证（按覆盖范围判定）

`verified` 不是全局布尔：每次写后成功的带 `shell` tag 验证按其
**覆盖范围**逐个清掉待验证文件，全部清掉才算已验证；写 A 跑 B 的验证不覆盖 A，
小结点名未覆盖改动、不报「剩余:无」。验证通过后再跑同范围验证失败，已覆盖
改动回滚待验证（批3，不留假 `verified`）。分类器已抽到共享包
`platform/validation`（ADR 0034 共享分类器方向；宿主 `validation_classify`
的工作区锚点语义尚未迁入），口径对齐宿主、只保留原有白名单程序不扩围：

1. `tr.Status == tools.StatusOK`（工具错误/超时/拒绝不算通过）；
2. 命令文本 `command`（兼容 `cmd` 字段）按引号外 `&&` 分段后，**每一段**剥掉前导
   环境赋值后都是 `cd` 导航或已知验证命令（整词边界，`go testing` 不冒充）：
   - `go test`、`go vet`、`go build`（含 `go -C <dir>`）
   - `npm test`、`npm run test`、`npm run typecheck`、`npm run lint`（含 `--prefix`）
   - `pytest`、`python -m pytest`、`python3 -m pytest`
   - `cargo test`（含 `--manifest-path`）、`make test`（含 `-C`）、`dotnet test`
3. 不含掩盖退出码的复合拼装：`||`、单管道 `|`、`;`、单个 `&`（后台）、换行、
   重定向、命令替换一律不算（`go test ./... & echo ok`、换行后 `echo` 都能让
   失败被成功掩盖）；引号内的运算符是字面量不误伤。
4. 非执行参数整段不算验证：`--help`/`--version`/`--collect-only`/`-list`/
   `-run '^$'`/`-skip '.*'`/`-exec echo`/`--no-run`/`make -n`/`--list-tests`
   等只打印/只收集/假执行（与宿主同口径，`-v` 在 go/pytest/cargo 是 verbose
   不误伤、在 npm/make 是 version 拒绝）。
5. 覆盖范围按路径判定：shell 工具 `dir`/`cwd` 参数与段内 `cd`/`-C`/`--prefix`
   逐层叠加为执行目录；`go test ./...` 覆盖执行目录下全部、`./sub/...` 覆盖
   子树、无包参数只覆盖执行目录直属文件、pytest 路径参数/`dotnet` 项目参数
   只覆盖所指范围。**边界**：插件没有工作区锚点，相对与绝对路径互不覆盖；
   import 路径、`cargo -p` 包名等作用域识别不出的整条不算——一律漏记方向。
- 插件声明 `validation` tag 的工具**不算验证**（与宿主「自报 validation 未经
  宿主核对不作验证完成证据」口径一致）。
- 文案随之改为：
  - 全覆盖：`验证:写后已跑已知验证命令(宿主仍按模块复核)。`
  - 部分覆盖：`验证:部分改动已跑已知验证命令,仍有改动未被覆盖(宿主仍按模块复核)。`
    并记差距 `以下改动未被写后验证覆盖:<文件列表>`。
  - 未覆盖：`验证:写后未确认已知验证通过。` 并记差距（路径未记录时明示
    `有 N 处写入路径未记录,无法确认验证覆盖`）。

### 4.3 差距清单（`gaps`）

- 空正文：若输入文本以 `【未完成】本轮无正文产出` 开头（循环空正文兜底），记
  「本轮无正文产出(只有思考或流被截断),任务未完成」。
- 纯问答豁免：`writes == 0 && !planTouched && toolCalls < exploreOnlyToolThreshold(8)` 时，
  **不生成小结**（返回空 summary），与原口径一致。
- 探索型零交付：`writes == 0 && !planTouched && toolCalls >= 8` →
  「已调用 N 次工具只探索、零写入且未建 plan,未落盘任何交付物」。
- 本轮动过 plan 或有写入时读 `latestPlan`（只取 `Source == plan.EventSource`
  的最后一条 `plan.EventUpdated` 事件，空 Source/伪造来源不认，用 `plan.Decode`）：
  - 步 `Status != completed` → 「plan 第 i 步「…」未完成」（`blocked` 写「阻塞未完成」）；
  - 步 `Status == completed && Acceptance != "" && Evidence == ""` → 「已标完成但缺证据(验收:…)」；
  - 契约关联检查（`Brief != nil`）：步 `BriefRefs` 中任一引用不在当前契约活动条目 id 集合
    内 →「plan 第 i 步 briefRefs 引用悬空或已取代条目 <id>」。活动集以轮次开始
    快照为底、折入本轮 `plugin:brief/amended` 事件（只认 `bridge/brief` 来源）：
    本轮 `brief_amend` 新增条目可引用不误报、已被本轮取代的旧条目引用照常报。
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
- 随发布 preset 的 `$agentBase`（`presets.ps1`）全线默认启用——`agent-release`/
  `agent-release-http`/`agent-real-release`/`workspace-release`/`rpc-release`
  与 `examples/agent`、`examples/workspace`、`examples/rpc` 示例 preset 均含。
  抽离前小结是 `agent-loop` 内置、所有 preset 都有；批2 按等价原则恢复全线
  （无必需服务 inject；agent 线既有收尾的空正文 `【未完成】` 兜底仍在循环内，
  小结只经 turn-finalize 纯追加，不冲突），覆盖主会话、旁聊、任务会话与
  子代理会话的正常完成轮次，与旧内置小结作用域一致（非 robot 会话同样保留
  原有 plan/探索差距判定，纯问答豁免）。
- 未启用该插件的 `agent-loop`（自定义旧 preset）：正常轮次 `res.Text` 只含模型
  输出（空正文仍带 `【未完成】` 兜底），不追加 `【完成核对】` 段，也失去
  换策略提示与续跑快照；桌面宿主
  会明示降级（插件列表补行/横幅/footer，preamble 注明不会自动附加小结）。
  自定义旧 preset 若需保留小结文本，需在 `enable` 加入 `completion-audit`；
  已安装运行包需重新打包 `ada` 二进制生效。

- **降级登记（下沉批0）**：本插件在清单 `degradation` 段自声明（`group:"robot-mode"`、`loss:"回合完成核对小结【完成核对】、同类失败换策略提示与续跑快照"`、`order:30`），宿主登记表数据驱动合并声明；旧组合无声明时种子兜底，缺失/停用/旧 preset 明示与批2 等价。preset 分档不变：`agentBase` 全线启用。
