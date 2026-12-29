# 工具暴露策略：重要工具直接加载，其余按索引按需取用

> 目标：模型每轮只看到**常用**工具的完整 schema，其余工具以「名字 + 一行说明」的索引形式
> 出现，需要时用 `tool_find` / `tool_exec` 访问。上下文省下来给对话与文件内容。

## 问题

每个工具的 JSON Schema 都要随每次模型请求发送。发布 preset 实测 48 个工具、schema 合计
**13.8 KB**（还没算每条的模样板与 `additionalProperties` 包装），一轮对话里光"工具说明书"
就占掉可观预算；工具越多，占比越大，且大多数工具一轮根本用不到。

## 决策

两层：暴露面是**数据**（preset 配置），隐藏集是**运行时派生**，不是代码分支：

1. **直接暴露**（写进 `llm.Request.Tools`）
   `policy/tool-exposure` 的 `toolsCompact: true` + `toolsExpose: [...]`（下沉批 D
   自 `agent-loop` 配置迁入，契约见 [policy-tool-exposure.md](policy-tool-exposure.md)）：
   只有名单里的工具生成 schema；名单之外的完全不出现。插件缺失=全暴露降级明示。
2. **索引注入**（写进 system 消息，每次请求一条）
   `tool-helper` 的 `autoInject: true`：隐藏集 = 注册表 − 本次请求 `tools` 里已带
   schema 的名字，运行时派生，不再单独配一份 `expose` 名单（旧配置已整删）。
   把**没直接暴露**的工具喂给模型：

   ```text
   【工具索引】
   以下 28 个工具没有直接加载(为省上下文,只有常用的直接暴露):
   需要时先 tool_find(query=<关键词>, verbose=true) 看参数,再 tool_exec(name=<工具名>, args={...}) 调用。
   - background_run: 把命令/脚本放到后台执行,立即返回 job id;完成后结果自动进入会话上下文
   - http_request: 发一次 HTTP(S) 请求,返回状态码、响应头概要与响应体…
   ```

   预算：`maxIndexTools`（默认 80，超了提示用 `tool_find` 查全部）、`maxDescRune`（默认 60）、
   `maxIndexBytes`（默认 4096）。

## 单一事实源

暴露名单只有一个手写出处：**`scripts/tool-expose.json`**。三个消费者都不再手写副本：

- 发布打包：`scripts/presets.ps1` 运行时读它，写进各 release preset 的
  `tool-exposure.toolsExpose`（旧 preset 的 `agent-loop` 旧键展开时自动迁移）；
- 示例 preset：`examples/agent/agent.preset.json` 与 `examples/rpc/rpc.preset.json`
  的 `toolsExpose` 由 `go run ./scripts/tools/tool-expose-gen` 生成；
- `tool-helper`：隐藏集从请求派生（见上），没有自己的名单。

为什么不用插件清单声明：`plugin.json` 是 ada_plugin 的并集契约（未知字段报错），
加 `expose` 字段要改独立 module，且装配层要认识 `toolsExpose` 这个业务配置名，
违反内核/基础设施不认识业务；注册时打 tag 则要改 ada_jsrt 的 `ctx.tool` 签名。
数据文件 + 生成是改动面最小且不碰红线的形态。

改暴露面只改 `scripts/tool-expose.json` 并重跑生成器。一致性门禁
（`scripts/tools/tool-expose-gen/main_test.go`）守三条：示例 preset 与事实源
逐项一致且为生成形态、package.ps1 不内嵌手写清单、每个暴露名都能在插件源码
找到注册点（工具改名/插件删除而清单没跟上即失败——task-helper 删除后
`task_*` 幽灵名曾在三份手写清单里多活很久，就是这类漂移）。

`tool_find` / `tool_exec` 是**唯一入口**：`tool-exposure` 在注册表里发现这两个名字
就自动补进暴露集合（上游删掉也补回，逃生口不变量）；`tool-helper` 在入口不在请求 `tools` 里时不注入索引
（子代理 scope 收窄时入口不可达，注入只会指引模型去调不存在的入口）。

## 默认名单（发布 preset）

| 组 | 工具 | 为什么必暴露 |
|---|---|---|
| 文件与命令 | `read_file`、`write_file`、`edit_file`、`list_dir`、`search_files`、`search_code`、`run_shell` | 每个任务都会用到；藏起来等于每轮都多一次 find（`search_code` 只在 rpc-release 启用 index-helper 后存在，其余 preset 里安静忽略） |
| 交互 | `ask_user`、`confirm`、`notify_user` | 需要打断用户时必须能立刻调 |
| 工具入口 | `tool_find`、`tool_exec` | 访问隐藏工具的唯一入口 |
| 计划 | `plan_set`、`plan_update`、`plan_show`、`brief_amend` | 多步骤任务的骨架，几乎每轮都会写；`brief_amend` 是契约 append-only 修订（只能新增/supersede，不能删改验收） |
| 插件创作 | `plugin_scaffold` | 生成插件骨架的入口，四形态+等级落点，藏起来模型就手写猜路径 |
| 技能 | `skill_list`、`skill_show` | 清单自动注入，正文要按需读 |
| 图片 | `image_info`、`image_read`、`image_edit` | 内部任务直接用，不必先 tool_find |
| PTY 控制台 | `pty_open`、`pty_list`、`pty_write`、`pty_read`、`pty_resize`、`pty_close` | 只在 rpc-release 启用 pty-console 后存在，其余 preset 安静忽略 |
| 屏幕 | `computer_displays`、`computer_screenshot`、`computer_mouse_click`、`computer_mouse_move`、`computer_keyboard_type`、`computer_keyboard_key`、`computer_uia_list`、`computer_window_list`、`computer_window_click`、`computer_script_run` | 只在 rpc-release 启用 computer-use 后存在，其余 preset 安静忽略 |

其余（`http_*`、`git_*`、`memory_*`、`plugin_list/show/guide/preset`、`schedule_*`、`background_*`、`subagent`、
`skill_scaffold`、MCP 动态工具、computer/bot/team 等）走索引 + find/exec。

## 机器人主轮工具面收窄（C）

模式面由独立策略插件 `policy/robot-tool-face` 实现（契约见
[policy-robot-tool-face.md](policy-robot-tool-face.md)，原先硬编码在
`core/agent-loop` 内的逻辑已抽离）：启用该插件且宿主声明了机器人模式时，
机器人模式主轮（主会话与旁聊，
按会话模式投影判定）默认工具面只含派发类（`subagent` 等）、
计划/契约类（`plan_*`、`brief_amend`）、问答汇报类
（`ask_user`/`confirm`/`notify_user`）与只读速查类（声明
`readOnly:true` 的工具，如 `read_file`/`list_dir`/`search_files`/
`search_code`/`tool_find`）。写/shell 类（`write_file`/`edit_file`/
`run_shell`）、借道入口 `tool_exec`、声明 `write`/`validation`/
`confirm`/`approval` tag 的工具、以及无只读声明的插件工具
（未知副作用）不进默认面。派发/计划类插件工具声明语义 tag
`dispatch`/`plan`/`ask`/`report` 进默认面（声明担责，与
`readOnly` 同口径）。`background_wait` 虽声明只读，但等待占
主轮会话，明示只进展开面。

展开机制：默认面首位多一个 `declare_short_task` 工具（注册在工具表、
schema 由插件统一置入），模型声明短任务并给出理由，调用即展开**本轮**工具面（下一步
起 tool-exposure 裁剪口径全集，含 `tool_exec`；tool-exposure 缺失时为全量面）；宿主不审批、不拒绝、
不停轮，理由为空也展开。展开状态只活在本轮，下一轮恢复
默认面。AGENT 模式、子代理、编排托管任务会话不收窄，面
不变（也不多声明工具）。声明调用走正常工具事件，桌面状态条
明示「本轮已展开直做」与理由。

缓存：`tools` 是请求前缀的一部分。默认面集合与顺序跨轮稳定
（注册表按名排序、声明工具恒首位），前缀可复用；展开那一步
`tools` 变长，该步起前缀缓存失效一次，是声明直做的显式代价；
下一轮恢复默认面与展开前一致。工具索引注入在机器人默认面
（`declare_short_task` 在面、`tool_exec` 不在面）不注入，
含冻结版——面外工具是故意收窄，索引指引借道会绕过声明展开；
展开后恢复注入。

## 机器人主轮快速派发与转后台软闸

主轮的快速派发纪律（先回复、长任务 `subagent async=true`、派发前最多 2 个只读工具、
不等计划先释放会话、短任务先 `declare_short_task` 展开）与「3 步 / 20 秒」转后台
软提醒由独立策略插件 `policy/robot-dispatch` 在 agent 层统一执行，契约见
[policy-robot-dispatch.md](policy-robot-dispatch.md)。宿主不再把纪律拼进发送文本，
也不再挂桌面定时器——桌面、移动端网关与直连 RPC 路径同一口径。软闸只向请求尾部
注入提醒并经 `control/update`（`context/injected`，来源 `转后台`）上报界面，不停轮、
不拒绝工具，也不改变本节工具面收窄与展开规则。

## 界面上能看到什么

注入与上报是同一件事的两面：模型看到了索引，界面就必须能看到对应的一行。

- `tool-helper` 在注入后经 `control/update`（`kind: context/injected`）上报，桌面把它落成
  **「上下文注入 · 工具索引」** 过程行——与记忆召回（「上下文注入 · 记忆召回」）、
  `memory-helper`（记忆召回）走同一条通道、同一个渲染。
- 行默认**收起**（只占一行，与工具/思考行同缩进）；点开显示**完整的工具清单**
  （`【工具索引】` + 每个隐藏工具的名字与一行说明），入参可看 `tool_find`。
- 没有隐藏工具（未裁剪、全部已暴露）或 find/exec 入口不可达时不注入也不上报，界面不会出现空的过程行。
- 来源标签可用 `injectSource` 改（默认 `工具索引`），显示为「上下文注入 · <标签>」。

## 为什么不拦执行

裁剪只发生在 **schema 层**：模型猜中了隐藏工具的名字照样能直接调，`tool_exec` 内层也走同一个
注册表，`scope` / `guard` / `approval` / 超时 / `caps` 全部照常生效。换言之这是**上下文优化**，
不是安全边界——安全边界仍然是装饰器与 guard，不能靠"模型看不见"来实现。

## 已知边界

- 索引只给名字与一行说明，不给参数 schema：模型要么 `tool_find(verbose=true)`，要么按常识传参
  再依据错误信息修正。后者会多一次失败往返，这是省上下文的代价。
- `toolsExpose` 里写了不存在的工具会被安静忽略（拼错、插件被禁用），不会回退成"全暴露"。
- 子代理的工具范围（`tools.Scope`）先于裁剪生效：裁剪只会"少给"，不会把范围外的工具加回来（逃生口同理）。
- `tool-exposure` 未装载/停用时全暴露：上下文成本回升但工具不锁死，宿主降级登记明示。
- 索引按请求注入、不写入 session，所以每轮都是最新的；同一请求里已有 `【工具索引】` 标记时
  不重复插入。

## 验证

| 测试 | 覆盖 |
|---|---|
| `plugins/policy/tool-exposure/tool_exposure_internal_test.go` + `tool_exposure_test.go` | 名单保留 / 名单外裁剪 / find+exec 自动补与上游删除补回 / 拼错忽略 / 不越权加工具 / 三态与 robot-tool-face 组合 |
| `platform/bridge/tool_index_test.go` | 索引内容（列隐藏、不列已暴露、带 find/exec 用法）、条数与描述预算、全暴露/入口不可达/未开注入/重复标记四种跳过 |
| `scripts/tools/tool-expose-gen/main_test.go` | 单源一致性门禁：示例 preset 与事实源一致、package.ps1 不内嵌手写清单、暴露名都有注册点 |
| `scripts/package.ps1` + 打包后 `ada check` | 生成的 preset 的 `toolsExpose` 来自 `scripts/tool-expose.json` |
