# 宠物伙伴插件（pet-buddy）

检查器运行页签状态卡段的轻量入口（批3 起不在计划段）：点小宠 → 选机器人 → 输入内容 → 查看简短对话。检查器关时主窗口卡不出现，桌面宠物独立窗口始终显示、不受影响。

## 位置与形态

- 插件目录：`ada_go/plugins/ui/pet-buddy/`（`kind:"ui"`，随桌面内置插件装载；`builtinIDs` 已登记）。
- 槽位：`chat.overlay.top_right`，order 40（状态卡段内排在回顾卡之后）。
- 收起态：猫图标 + 「小宠」+ 最近一句对话的气泡；展开后是一张宽 288 的面板：
  头部（图标、气泡、收起按钮）→ 机器人列表（每行「和 X 聊天」+ 运行状态）→ 最近 6 条消息
  （「我」/机器人名 + 角色标签，超长裁剪到 180 字）→ 输入框 + 发送按钮 → 错误行。

## 桌面模式（始终显示，可拖动）

- 应用启动后桌面入口即显示独立透明、无边框、置顶、不占任务栏的原生窗口，不需要主窗口最小化；位于主显示器工作区右下角（距右/下边缘 24 DIP）。主窗口显示/还原/从托盘回来不再隐藏宠物；`window.pet` 槽位停用（或插件停用）时才隐藏，重新启用即恢复显示。
- 窗口整体是可拖动区域（`drag-window` TSX 属性映射到 MyGo `Element.DragWindow()`）；收起态可拖头像空白，气泡区域仍可点击展开，展开态可拖头部及空白区域。拖动位置写入偏好 `PetWindowX/Y/Moved`，下次启动恢复；尺寸切换保持用户指定的左上角并约束在工作区内。
- 槽位：`window.pet`（组件 `PetDesktop`，插件版本 `0.2.0`），由 `ui.NewDesktopPetWindow` 的透明根单独绘制（`ada_chat/internal/ui/pet_window.go`）。
- 收起态：96px 猫头像圆底 + 对话气泡（显示最近一句助手回复，40 字截断）；点击头像、「点我聊天」或气泡均可展开，提示「可拖动我移动位置」。
- 展开态：参考精简版 ada_chat 的双栏布局（展开窗口 `660×480`）：左侧是机器人选择栏，右侧是主对话区（机器人标题/运行状态、最近 20 条消息、输入框 + 发送、错误行）；头部保留「主窗」「收起」，并把形象选择放在「主窗」旁的下拉按钮里（不占左侧栏）。
- 窗口尺寸：收起 `352×156`，展开 `660×480`；面板展开/收起通过 `host.window.setPetPanel` 在两者间切换，底边位置保持不变。
- 宿主事件：显示窗口时 `EmitTo(pet-buddy, "open")` 触刷新与轮询；隐藏窗口时发 `window.close` 停表。主窗按钮调用 `host.window.showMain`。

## 宠物形象选择

- 可选 6 种形象：`cat` 小猫（默认）、`dog` 小狗、`rabbit` 小兔、`bird` 小鸟、`fish` 小鱼、`turtle` 小龟。
- 形象素材来自开源项目 [microsoft/fluentui-emoji](https://github.com/microsoft/fluentui-emoji)（Fluent Emoji，MIT 许可）的 3D 表情：6 张 256×256 PNG 内嵌在 `ui/pet-art.ts`，通过 `<Image>` 渲染；许可证全文见 `ada_go/plugins/ui/pet-buddy/LICENSES/fluentui-emoji-MIT.txt`，出处登记在 `ada_go/docs/third-party-licenses.md` §2。组件里的 `icon` 字段仍保留与形象同名的 Lucide 名称作为语义标识；宿主图标白名单（`ada_chat/internal/plugins/tsx_icons.go`）也保留了 `cat` / `dog` / `rabbit` / `bird` / `fish` / `turtle` 供其它插件使用。
- 主窗口面板在头部下方提供「选择形象」一行；桌面宠物面板将同一组选项放进「主窗」旁的下拉（Popover，锚点显示当前形象与 `chevron-down`）：每项为图标 + 名称，当前项用 `accentBg` 底 + `accent` 边框 + `fg` 文字标识（不再用白字 `accentText` 压淡底）；选择后立即换形象、写入偏好并收起下拉。
- 持久化：`App.Prefs.PetStyle`（`config.json` 的 `petStyle`）。`App.CurrentPetStyle` 对空值/非法值回落 `cat`；`App.SetPetStyle` 校验白名单并落盘，保存失败回滚。
- 同步：两个宠物组件（`PetBuddy` 主窗口 + `PetDesktop` 桌面窗口）各自在挂载、展开/显示时经 `host.pet.get` 读取，并监听宿主广播的 `pet.style` 事件；`host.pet.set` 成功后由宿主异步向 `pet-buddy` 广播 `{style}`，两边同时换图标与名称。
- 收起态：主窗口气泡图标、桌面大头像图标随形象变化；桌面气泡标题同时显示形象名（如「小猫」）。

## 交互与边界

- 选机器人：调用 `host.bots.list`；默认选第一个，选中项用 `theme.accentBg` 底 + `accent` 边框 + `fg` 文字高亮；会话写入后
  小宠气泡显示「想和「X」聊点什么？」，没有机器人时提示先在侧栏添加。
- 发送：`host.chat.send`，只发文本、发到该机器人最近一条普通会话（没有则新建），
  不切换当前打开的会话；机器人正在生成时消息进入待发送队列，气泡提示已排队。
- 读取：面板打开期间每 700ms 调 `host.chat.read` 并传 `allSessions:true`：**该机器人所有会话**的最近消息按时间合并（主窗 6 条 / 桌面 20 条），不因只盯一个会话漏掉其它会话的回复。每条消息带 `sessionId` / `sessionTitle`，当合并了多个会话时消息头会显示来源会话标题。消息区 Scroll 用 `scroll-key="pet-chat-messages" follow-end`，首次与新消息时自动滚到最新，用户手动上滚后不强行拉底。关闭面板或组件卸载即停止轮询。
  气泡只显示最后一条助手消息的前 26 字，等待回复时保留「等它回你…」提示。
- 推送：任一会话一轮结束（成功 `done` / 失败 `failed` / 停止 `stopped`）时，宿主经 `App.SetChatResultHook` 收到结果，并以 `chat.result` 插件事件推给 `pet-buddy`（`{botId, botName, sessionId, sessionTitle, turnId, status, text, elapsedMs}`）。两只宠物都监听此事件：当前选中的机器人匹配时立刻换气泡；面板开着才 `refreshChat()`，**关着/轮询停止时也能收到气泡更新**。`App.ReadChatAll` 只做聚合兜底，推送不再依赖它轮询到某一条会话。
- 可访问性 / 可读性：主窗口小宠气泡、6 个形象卡与机器人行，以及桌面气泡、形象下拉锚点与选项、机器人行都带 `role="button"` + `focusable` + 读屏 `label`（含当前形象的「当前形象」、当前机器人的「已选中」状态）；Tab 可聚焦，Enter/Space 走同一个 `a-on:click`。桌面头像仍是拖动热区（不改造成按钮免得抢走拖动）。选中状态用 `a-bind:selected` → `AccessSelected` 暴露，不改变自绘配色；两处消息区都用 `scroll-key + follow-end`；机器人列表 max-height 从 80 调到 132，避免两行机器人只露半行。正文 Markdown 13px、角色标签与辅助文字 11px（原来 10px）。
- 不在本插件内：图片、工具过程、切换会话/机器人、跨机器人转发、非文本内容展示；
  这些仍由宿主对话页与原有插件承担。

## 宿主服务（`ada_chat/internal/plugins/chat.go` → `App.SendChatMessage/ReadChat/ReadChatAll`）

| 能力 | 入参 | 出参 |
|---|---|---|
| `host.chat.send` | `{botId, text}` | `{botId, botName, sessionId, queued}` |
| `host.chat.read` | `{botId, sessionId?, limit?, allSessions?}` | `{botId, botName, sessionId, running, sessionCount?, messages:[{id, role, text, streaming, sessionId?, sessionTitle?}]}` |
| `host.window.showMain` | 无 | `bool`（请求桌面入口还原主窗口） |
| `host.window.setPetPanel` | `{open}` | `bool`（切换桌面宠物窗口收起/展开尺寸） |
| `host.pet.get` | 无 | 当前形象 id（默认 `cat`） |
| `host.pet.set` | `{style}` | 切换后的形象 id；未知形象报错且不改动偏好 |

- 发送前校验机器人存在、文本非空且不超过 `MaxBotMessageRunes`（64 KiB）；发送沿用
  `sendText`（写用户消息、必要时代为启动机器人、记录历史 preamble、追加助手占位）。
- 默认 `ReadChat(botID,sessionID,limit)` 语义不变：`sessionID=0` 取最近更新的普通会话（跳过归档/任务）；
  指定会话不属于该机器人时报「对话不存在」；单条正文裁剪到 4000 字（保留新行）。
- `allSessions:true` / `App.ReadChatAll(botID, limit)` 把该机器人**所有会话**（含归档、任务会话）
  的消息按 `At` 合并，同一时刻按全局消息 ID 兜底，取最近 limit 条；`sessionCount` 是汇总会话数，
  消息带上 `sessionId/sessionTitle`。`limit` 默认 6、上限 20。
- 两个服务都经 `Host.onUI` 投递到 UI 线程，插件只拿到只读快照。

## 验证

```sh
cd ada_chat
go test ./internal/app -run 'TestSendChatMessage|TestReadChat' -count=1
go test ./internal/app -run 'TestReadChatAllMergesEverySession|TestChatResultHookPushesResultsFromAllSessions' -count=1
go test ./internal/plugins -run TestHostChatServices -count=1
go test ./internal/plugins -run TestHostChatReadAllSessions -count=1
go test ./internal/ui -run 'TestPetBuddy(ClickChooseBotAndChat|AllSessionsAndPushWhenClosed)' -count=1
go test ./internal/ui -run 'TestDesktopPet(WindowView|AllSessionsAndPushWhenClosed)' -count=1
go test ./internal/plugins -run 'TestHostChatServices|TestHostWindowServices|TestHostPetServices' -count=1
go test ./internal/app -run TestPetStyleDefaultsAndPersistence -count=1
cd ada_chat; go test ./internal/plugins/ -count=1
```

## 2026-12-22 UI 评审落地

2026-12-22 评审（computer_use、PTY、宠物三块的实测与评分，报告已删除，历史见 git）后，
宠物部分的整改：

- **对比度**：主窗口选中机器人的 `accentText` on `accentBg`（浅色 1.16:1）改为 `fg` on `accentBg`；
  选中项加 `accent` 边框（与 `accentBg` 底 4.41:1、边框对 `bg` 4.94:1），不再靠淡底独撑状态。
  主窗/桌面窗的形象选项与机器人行统一采用这套配色。
- **可访问性**：`ada_tsx` 元素支持 `role` / `label` / `description` / `focusable` / `selected` / `expanded`
  映射（`mygoui.applyA11y`）；主窗收起态、形象选项、机器人行和桌面收起态（原先 0 个可聚焦元素）
  都补了可聚焦按钮语义；桌面形象 Popover 的锚点也暴露展开态。
- **布局与文案**：主窗机器人列表不再裁到两行只露一半；桌面角色标签、辅助文字 10→11px、消息
  Markdown 12→13px；主窗消息区加 `scroll-key + follow-end`；默认问候从猫叫改为槽位化的「你好呀」「我在桌面上陪你呀」，换狗后不会仍说「喵」。

## 所有会话结果推送到宠物（2026-12-22）

- 原因：宠物原先把 `host.chat.read` 的 `sessionId` 固定在第一次读到的会话上，`sessionId=0` 时
  也只看「最近更新的一个普通会话」；同一机器人的其它会话回复不会进入宠物。
- 读取改走 `allSessions:true` → `App.ReadChatAll`（`ChatMessageInfo` 增加 `sessionId` /
  `sessionTitle`，结果增加 `sessionCount`）。主窗 6 条、桌面 20 条是「所有会话的最近消息」窗口，
  多会话时消息头显示来源标题；`ReadChat` 旧语义与 `LatestNormalSession` 测试保持不变。
- 推送：`publishTurnEnd` 在 `BotTurnDone/BotTurnFailed/stopTurn` 后调用
  `App.notifyChatResult` → `onChatResult` hook（`plugins.New` 注册）→
  `EmitTo("pet-buddy","chat.result",ChatResultInfo)`。`ChatResultInfo` 含
  `botId/botName/sessionId/sessionTitle/turnId/status/text/elapsedMs`，`text` 保留 Markdown
  换行并按 4000 字上限裁剪。主窗和桌面窗监听事件：匹配当前选中机器人时更新 `speech`；面板
  打开则 `refreshChat()`（默认已聚合所有会话），关闭/停止轮询也仍能靠推送更新气泡。
- 覆盖测试：`TestReadChatAllMergesEverySession`（多会话/归档/任务/其它机器人隔离/来源字段）、
  `TestChatResultHookPushesResultsFromAllSessions`（done+failed+幂等）、`TestHostChatReadAllSessions`、
  主窗/桌面窗的 `...AllSessionsAndPushWhenClosed` UI 用例（关着且无轮询时只靠 chat.result 更新气泡）。
