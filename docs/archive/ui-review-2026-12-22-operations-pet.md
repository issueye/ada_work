# computer_use、PTY 与宠物 UI 评审（2026-12-22）

> 范围：`ada_chat` 桌面宿主中三个面向操作者的插件界面——`computer-use` 的 `window.main` 操作台、
> `pty-console` 的 `window.main` 控制台，以及 `pet-buddy` 的主窗口浮层与 `window.pet` 桌面宠物。
>
> 方法：当前工作树无头实机截图（`mui.Tester` + `ADA_CHAT_SHOT_DIR`，`computer_use` 走真实私有
> Desktop / `computer_use.exe`）＋ UI Automation 语义/几何导出 ＋ lobe 扁平令牌 WCAG 对比度计算 ＋
> TSX/宿主源码审读。本轮的整改与证据也收在本文件；复评截图在文末。
>
> 结论：**优化前综合约 6.2 / 10。三块 UI 的骨架与主题一致性都已不错，主要欠账集中在「可点击
> 不等于可操作」（键盘/读屏）、状态语义、危险动作与首屏可得性；不是继续换颜色的问题。**
> 本轮完成一批 P1/P2 整改后，同一套口径复评约 **7.6 / 10**。

## 0. 摘要

### 0.1 优化前后评分

评分为本次评审者按同一口径打的相对分，不是行业基准分；优化后分数包含本轮已落地整改。

| 界面 | 优化前 | 优化后 | 优化前的主要扣分 |
| --- | ---: | ---: | --- |
| computer_use 操作界面 | 6.6 | 7.6 | 清空记录无确认、长记录不能搜/筛、模式徽标 11px 对比 4.41:1 临界 |
| PTY 控制台 | 5.9 | 7.7 | 首开空屏要求手打绝对路径、空态误报「正在连接」、关闭/重启无确认、输出不跟尾、会话卡不可聚焦 |
| 主窗「小宠」浮层 | 6.1 | 7.4 | 选中机器人文字对比 **1.16:1**、形象/机器人卡不可聚焦、机器人列表裁到半行 |
| 桌面小宠（收起/展开） | 6.3 | 7.8 | 收起态 **0 个可聚焦控件**、选中文字用 accent 4.41:1 临界、默认问候「喵～」换狗后仍说猫话 |
| **加权综合** | **6.2** | **7.6** | 主要矛盾：可访问性、危险动作、首开路径、状态真实性 |

### 0.2 五条关键结论

1. **最严重的不是配色，而是「点了才有」的容器没有语义。** `Column`/`Row` 只绑了
   `a-on:click` 时，UI Automation 里只是 `RoleText` 静态文本：不可聚焦、读屏不会说它是按钮。
   优化前桌面宠物收起态 **一个可聚焦元素都没有**；主窗小宠的形象卡、机器行、PTY 会话卡、
   SFTP 文件行同样如此。Tab 和读屏用户在这三块界面里无法完成「选一个机器人 / 切会话 / 换形象」
   的主任务。
2. **宠物选中行存在真实的对比度 bug。** `PetBuddy.tsx` 选中机器人/形象后把文字设成
   `theme.accentText`（浅色 `#ffffff`、暗色 `#291b14`），背景是 `accentBg`（`#f7ece6` /
   `#4a3b31`）——WCAG 对比 **1.16:1 / 1.56:1**。截图中「和小蓝聊天」像被禁用；同文件的选择形象卡
   也一样（另一处 `accent on accentBg` 4.41:1 是 11px 小字的临界）。这是本轮最高优先级修复。
3. **PTY 控制台的首开体验倒退了。** 独立建窗后会显示「还没有 PTY 会话」，而「新建会话」要求
   显式目录；`host.pty.open` 的透传路径也不再接受空 cwd，于是用户必须自己记得一个绝对路径。
   旧文档写的是「首个 PTY 会话自动在当前工作区创建」。另外清空显示后空态永远停在
   「正在连接 PTY…」，把「已清屏的活终端」说成「还在连接」。
4. **危险动作与状态预期不匹配。** PTY「关闭终端」「重启」点击即执行，正在跑的程序无确认就被
   结束；computer_use「清空记录」与「刷新 / 暂停预览」同权重、点击即清空，且文案曾误说会清掉
   脚本记录（实际只清操作历史）。清理操作记录还有一个细节：`history.clear` 之后 `Handle` 会把
   这次 `history.clear` 本身记进历史，所以「清空」不是真的 0 条——本轮只修正文案与确认流程。
5. **长输出/历史不会自己跟到最新。** PTY 输出 Scroll 与 computer_use 历史 Scroll 都没有
   `scroll-key` + `follow-end`；命令输出超过一屏后新行落在视口下方，用户要手动滚。宠物已经
   有这套机制，应作为三块界面的共同约定。

## 1. 范围、方法与证据

### 1.1 走查状态

- **computer_use 操作界面**：1060×720 独立窗口。真实 `computer_use.exe` 私有 Desktop 启动
  notepad.exe 并最大化：空态、实时预览（200ms/帧，1920×1080 帧）、后端状态卡、1 条
  `app.launch` 操作记录、脚本记录空态，浅色主题 + 赤陶主色。
- **PTY 控制台**：1060×720 独立窗口。1 个本地会话的初始态、运行 `type marker.txt` 的输出态、
  2 个并行会话的切换态；空会话与清屏后的提示从 TSX 条件推导核对。
- **宠物**：主窗口 1100×820（收起态气泡、展开后的形象 6 选、机器人列表、2 条对话与输入框）；
  桌面 `window.pet` 352×156 收起态、660×480 展开态、Markdown 渲染态。

### 1.2 测量与限制

- 截图为当前工作树重新生成的 `mui.Tester` 帧，不是旧文档图；图见文末「复评截图」。
- 可访问性来自 `Tester.AccessAll()`（MyGo 的无头 UI Automation 等价树）：Role、Name、
  Bounds、Focusable、Selected、Checked、Disabled。
- 对比度由 `ada_chat/internal/design.FlatTokens`（浅色/暗色的默认赤陶主题）十六进制值按
  WCAG 2.2 相对亮度公式计算；括号中给出浅色/暗色。未做真实 NVDA/读屏听测，未强制改 125%–200%
  缩放或强制暗色重跑（暗色数字为令牌推导）；这两点仍是后续人工验收项。
- 没有在用户真实桌面发送输入：`computer_use` 走私有 Desktop；PTY 在临时目录起本地 shell；
  宠物输入发送走 `petEngine` 夹具，不触碰真实会话。

### 1.3 对比度实测（与本轮问题相关）

| 对象（前 → 后） | 实测 | 判定 |
| --- | ---: | --- |
| 宠物选中行文字：`accentText` → `fg` on `accentBg` | 浅 **1.16 → 10.93**；暗 **1.56 → 8.92** | 前严重未达 AA；后通过 |
| 形象/机器人选中边框 `accent` vs `accentBg` | 4.41 / 4.75 | 非文本 ≥3:1，可通过 |
| computer_use 模式徽标：`accent` → `fg` on `accentBg` | **4.41 → 10.93**（11px/600） | 前临界未达 AA；后通过 |
| `accent` on `panel` / `bg`（成功状态、真实预览状态） | 5.07 / 4.94 | AA 通过 |
| `tertiary` on `elevated` / `bg` | 5.62 / 5.43 | AA 通过 |
| `border` on `panel` | 1.34 / 1.68 | 低于非文本 3:1；全局令牌欠账，沿用既有设计（见 §5 第 4 条） |
| 预览台深底 `#15171d` 上 `#d6dce8` / `#8f9bb0` | 13.02 / 6.38 | 通过（深底独立于明暗主题） |

### 1.4 可点击容器的语义（优化前 → 优化后）

| 位置 | 优化前 | 优化后 |
| --- | --- | --- |
| 桌面宠物收起态 | 6 个静态文本节点、**0 个 focusable** | 2 个 `button` 可聚焦：气泡 139×78、「点我聊天」60×29（头像保留原有拖动热区） |
| 桌面机器人行 | 不可聚焦的 `RoleText` 文本 | `button` focusable，170×47；`已选中` 走 Checked 状态 |
| 主窗形象 6 选 | 不可聚焦的 `RoleText` | 34×51 `button` focusable；`a-bind:selected` → Checked |
| 主窗机器人行 | 不可聚焦的 `RoleText` | 262×32、`button`、Checked；边框 accent 标识选中 |
| PTY 会话卡 | 不可聚焦的 `RoleText`（216×61 卡片） | 216×61 `button` focusable，读屏名带状态与 cwd，Checked 表示当前 |
| PTY SFTP 文件行 | `RoleText` | `button` focusable，标签「文件/文件夹 + 名称 + size」 |

> 可访问角色与 `Checked` 的实测导出见 `ada_t/backend/mygoui/a11y_test.go` 与
> `ada_chat/internal/ui/pet_desktop_test.go` 的 AccessByRole 断言；上表行高取优化后
> AccessAll 的 Bounds。

## 2. 做得好、应保留

- **三块界面的视觉语言统一而不机械**：32×32 的 accentBg 图标底、16px 标题 + 11px 副标题、
  10–12px 圆角卡片、细暖边、`theme.*` 令牌；与主窗口 Onevra 材质同源。深色预览台用独立深底，
  避免亮色截图溢出主界面。
- **computer_use 的信息骨架是对的**：左侧大画幅预览是主角，右栏状态卡 + 记录；模式徽标、
  实时预览状态、后端状态、预览元数据分三层；截图轮询不写入历史（`TestComputerUse...` 守卫），
  200ms/帧的 5fps 预览有真机实测。
- **PTY 的会话模型清楚**：左侧会话卡（状态、cwd）+ 右侧当前会话控制区；多会话互不掐断；
  状态色、Enter 提交与多会话切换有实际命令用例验证。
- **宠物有产品感**：Fluent Emoji 3D 形象、Markdown 正文、自动跟尾到最新、形象 Popover 与两窗
  同步；桌面窗双栏已做到精简版 ada_chat 的 80% 成熟度，且在收起态仍保持轻量 352×156。

## 3. 问题清单（按优化前状态）

### P1-1　宠物选中项文字对比 1.16:1，选中态几乎不可读（已修）

**证据**：截图中主窗「和小蓝聊天」变成浅粉近白；`PetBuddy.tsx` 的 `petCardText` / `botRowColor`
在选中时返回 `theme.accentText`；令牌 `#ffffff` on `#f7ece6` = 1.16:1，暗色 1.56:1。
`PetDesktop` 同处用 `theme.accent` = 4.41:1，12px/600 也低于 AA 4.5。另 6 个形象卡在浅色同样
是 11px 白字。

**整改**：选中文字统一改用 `theme.fg`（10.93/8.92:1），保留 `accentBg` 底 + `accent` 边框作为
选中线索；主窗机器人行补 1px accent 边框（原先只有淡底）并把行高补到 32。computer_use 的
模式徽标从 accent 文字改 `fg`，同步消掉 4.41:1 临界。**选择状态不再用颜色独撑。**

### P1-2　可点击卡片/行没有 role、不可聚焦（已修）

**证据**：优化前 `AccessAll` 中 `Column`/`Row` 只有 `a-on:click` 的结果是 `RoleText` 且
`focusable=false`；桌面宠物收起态无任何 focusable，键盘 Tab 穿不过去；主窗小宠的形象卡与机器人
行同理。读屏只能念到「小猫」「和小蓝聊天」散字，不知道能点。

**整改**：`ada_t` 的 TSX 新增通用无障碍映射 `role` / `label` / `description` / `focusable` /
`selected` / `expanded`（`mygoui.applyA11y`，`templatec` 白名单同步）。`role="button"` + `label` +
`focusable` 后 `Clicked()` 的 Enter/Space 复用同一个 `a-on:click`，无需另一条事件路径。三块界面
共 10 处模板位置改为语义按钮（形象卡、机器人行、会话卡、SFTP 行等还会按数据量展开，见 §1.4）；
`selected` 用 `AccessSelected` 只报读屏状态，**不覆盖**插件自绘的 accent 配色。

### P1-3　PTY 首开是死路：空列表 + 必填绝对路径（已修）

**证据**：`PtyConsole.tsx` 的 `ensureStarted` 只 `listSessions()`，不再建首会话；`newSession`
在空 cwd 时直接报「新建本地会话需要显式填写目录。」；`terminalOpen` 的注释仍写「不传 cwd 时
默认当前活动会话」，代码却 `errors.New("需要显式传入 cwd")`。实际 open 事件后仍是「0 个会话」，
用户要先去别处找绝对路径，还未必能触发初始化。

**整改**：宿主 `terminalInvoke` 对 `pty.open` 的空 `cwd` 注入 `terminalWorkspace()`（宿主
`host.pty.open` 是动态透传的，原来 `terminalOpen` 包装根本没被调用到；这是根因）；仍显式优先。
UI 的 `ensureStarted` 在列表为空时 `newSession('')` 自动建首会话；「本地目录」留空提示改为
「留空则用当前会话的工作区；或填绝对路径」。新增 `TestPTYConsoleAutoOpensWorkspaceSession`
（不调用 `TerminalOpenAt`，避免假绿）。

### P1-4　关闭终端 / 重启 / 清空记录没有确认（已修）

**证据**：`closeSession` / `restart` / `clearHistory` 直接写 host；PTY「关闭终端」与「重启」同
普通按钮同权重；computer_use「清空记录」紧邻「刷新 / 暂停预览」。用户点错无法撤销。

**整改**：PTY 关闭终端、重启各加 `AlertDialog`（取消/关闭终端，取消/重启）；computer_use 清空
记录加 `AlertDialog`（取消/清空记录）；确认才调 host，取消什么也不改。测试覆盖取消不变与确认
生效。清空记录文案纠正为只清「操作记录（最近 300 条）」，不再误称脚本记录。

### P1-5　长输出不跟尾 / 空态说谎（已修）

**证据**：PTY 输出 Scroll 没有 `scroll-key`；清空显示后 `currentOutput()===''` 命中
「正在连接 PTY…」；新开的空会话也一直显示连接中。computer_use 历史 Scroll 同样没跟尾。

**整改**：PTY 输出 `a-bind:scroll-key={outputScrollKey()}`（按当前会话分键）+ `follow-end`；
computer_use 历史 `scroll-key="computer-use-history" follow-end`；主窗小宠消息区补同一套。
PTY 新增 `outputHint()`：首次加载 →「正在读取会话…」；已清屏的运行中终端 →「终端已就绪，输入
命令开始使用。」；退出/异常/无输出各自给真实提示；删除全局「正在连接 PTY…」。

### P2-1　布局裁切与字号

- 主窗小宠机器人列表 `max-height=80` 在实测中把第二行切半（Scroll 56px 高只容 1.5 行）。已调
  132 并把行 padding 5→7，实测 2 行完整、行高 32。
- 多处 10px：桌面角色标签/状态（10→11）、尾部提示 10→11；正文 Markdown 12→13（主窗/桌面）。
  会话名 12→13、cwd 11→12；记录方法 12→13、input 11→12、时间 10→11。仍保留 11px 只给辅助
  标签（时间、状态、提示），不高于主任务信息。
- 主窗 288 宽、桌面 660×480 的双栏和头部都未改，避免破坏已成立的空间记忆。

### P2-2　语言与状态的细节

- 宠物默认问候「喵～…」在换成小狗后仍显示猫叫；改为槽位化的「你好呀，点我聊聊天吧」/
  「我在桌面上陪你呀」。宠物名与角色标签仍显示实际形象名。
- PTY「SSH 连接」打开表单后，按钮仍叫「SSH 连接」，不知道再点一次就关；改为「SSH 连接」↔
  「取消 SSH」。
- PTY 初次加载时 `state.loaded` 未用时直接显示「还没有 PTY 会话」，改为「正在读取会话…」。
- 「仅失败」无命中空态补「没有符合条件的操作记录。」，避免筛选后像坏掉。

### P2-3　仍然是调试控制台气质（本轮未全改，留作下一轮）

- computer_use 的预览元数据（`PrintWindow`、`输出 1920×1080 · 原区域… · 捕获窗口 1 · 目标每
  200ms 刷新`）、脚本 JSON 输入框、裸 `app.launch`/`input` JSON 仍在首层。建议把长技术元数据
  收到「详情」，把脚本运行收成可折叠「高级」区，把操作记录翻成「启动记事本 · 成功 · 420ms」这种
  人话主句，原文放展开。本轮只做了搜索/仅失败/确认/跟尾/字号，**未删除**这些已有能力，避免
  破坏现有脚本工作流。
- 主窗小宠 288×… 仍会覆盖聊天区（截图可见遮住部分对话列）；建议改带遮罩的锚定 Popover
  或让出主列。本轮只修字色/焦点/列表，不改变浮层定位，以免连带改布局。
- PTY 仍不是完整 VT 屏幕模拟器：无光标定位、颜色、滚动缓冲、窗口 resize 反推 cols/rows；
  README 已知边界在此不变。
- PTY SFTP 文件行的可点高度仍低于 32（约 24–28），且无「上一级 / 刷新 / 当前路径面包屑」；
  建议下一轮做表格式文件列表与返回上级。

### P3　打磨项

- computer_use 记录 `a-key={h.time + h.method}` 在同一秒同名方法重复时可能撞 key；可加 index。
- `PtyConsole` 的 `sftpFile` 文本 11px、SFTP 状态与错误共用一行；可据区域色区分。
- 宠物「可拖动我移动位置」提示在第一次拖动后仍然占一行；可在拖动过后收掉。
- 强制暗色、125%/150%/200% 缩放、真实 NVDA/Windows 读屏与输入法组词仍待人工复验。

## 4. 本轮整改索引

| 文件 | 改了什么 |
| --- | --- |
| `ada_t/backend/mygoui/mygoui.go` | `applyA11y`：Row/Column 的 role/label/description/focusable/selected/expanded 映射；`parseA11yRole` |
| `ada_t/internal/templatec/templatec.go` | Row/Column 白名单加 6 个无障碍属性 |
| `ada_t/backend/mygoui/a11y_test.go` | 新增：按钮角色、description、selected/expanded、Tab→Enter/Space 走同一 click 的回归 |
| `ada_go/plugins/ui/computer-use/ui/ComputerUse.tsx` | 记录搜索 + 仅失败 + 命中数/空态；`follow-end`；清空确认；`fg` 徽标；字号 |
| `ada_go/plugins/ui/pty-console/ui/PtyConsole.tsx` | 首开自动会话、留空目录；关闭/重启确认；输出跟尾；`outputHint`；会话/SFTP 卡片 role/focus；SSH 取消；字号 |
| `ada_chat/internal/plugins/terminal.go` | `withTerminalDefaultCwd`：修 `host.pty.open` 透传空 cwd 回落当前工作区（根因修复） |
| `ada_go/plugins/ui/pet-buddy/ui/PetBuddy.tsx` | 选中文字 → fg + 边框；3 处模板（小宠气泡、形象卡、机器人行）role/label/focusable/selected；列表 132；消息跟尾；字号；问候语 |
| `ada_go/plugins/ui/pet-buddy/ui/PetDesktop.tsx` | 同色对比；收起态气泡与「点我聊天」2 个可聚焦按钮（头像拖动热区原样保留）；Popover 锚点 expanded；角色/提示 10→11px；Markdown 12→13px；问候语 |
| `ada_chat/internal/ui/{pty_console,pet_buddy,pet_desktop,computer_use_window_windows}_test.go` | 自动首会话、确认框取消/确认、筛选空态、AccessByRole 断言等回归 |
| `ada_go/plugins/ui/*/plugin.json` | 版本 bump：computer-use 0.2.1 / pty-console 0.1.1 / pet-buddy 0.3.1；`adat plugin build -write` 重算 ui.digest |
| 文档 | `ada_t/docs/tsx.md`、`cheatsheet.md`、`ada_chat/docs/pet-buddy.md`、`ada_go/plugins/ui/pty-console/README.md`、`plugins/computer_use/README.md` 同步 |

### 4.1 验证命令与结果（本工作树）

```powershell
cd ada_t
go test ./... -count=1                              # 全绿（含新增 mygoui a11y 回归）
cd ../ada_chat
go test ./internal/ui -count=1                       # 全绿（约 95s，含真实 computer_use 真机测试）
go test ./internal/plugins -count=1                  # 含 host.pty 透传 / 终端测试
```

- `TestClickableContainerAccessibility`：Tab 聚焦后 Enter、Space 各触发一次同一个 click；
  `selected=true` 通过 Checked 暴露、false 不污染。
- `TestPTYConsoleAutoOpensWorkspaceSession`：不调用 `TerminalOpenAt` 即自动出现 1 个 cwd = 工作区
  的会话，显示「终端已就绪…」。
- `TestPTYConsoleMultipleSessions`：关闭终端先弹确认，取消后 2 个会话仍在；确认后才结束当前
  标签，另一个保留。
- `TestComputerUseConsoleWindowLivePreview`：真实 `computer_use.exe` + notepad 最大化、11 帧/2.2s
  约 5.0fps、2560 maxEdge 无损 PNG；搜索不存在关键词出空态、清空记录取消后历史仍在。
- `TestDesktopPetWindowView`：收起态 `AccessByRole(RoleButton, "点我聊天")` 存在；
  展开态当前机器人 `已选中` 状态随切换到小蓝而变化；`TestPetBuddy...` 断言「小猫，当前形象」。
- 真实截图刷新：`ADA_CHAT_SHOT_DIR` 指向临时目录后重跑 `TestComputerUseConsoleWindowLivePreview`、
  `TestPTYConsole*`、`TestPetBuddy*`、`TestDesktopPet*`（见文末图）。

## 5. 仍建议的下一轮（未在本轮改）

1. computer_use 的「人话摘要优先 / 原始 JSON 第二层」重构；把预览技术元数据与脚本输入收进
   详情或高级区，记录里按 app.launch → 启动记事本之类的模板生成主句并保留展开原文。
2. 主窗小宠改为带确认遮罩的锚定面板（或让出对话列），补 Esc 关闭与焦点回归；读屏可宣布
   「打开/收起小宠面板」。
3. PTY SFTP 文件列表表头、上一级/刷新、行高到 32、路径面包屑；PTY 窗口 resize 时把 cols/rows
   回写会话；长输出是否加「跳到最新」按钮。
4. `border` 全局令牌 1.34:1 的非文本边界问题仍需在 `ada_chat/internal/design` 统一校准（影响到
   `theme.border` 的输入框与卡片边），不在本轮三个插件内私自换色。
5. 真实验收：强制暗色、125%/150%/200% 缩放、NVDA/读屏听测、输入法组词、Windows 高对比度；
   本轮仅有令牌对比度与无头 AccessAll，不等于真机走查完毕。

## 6. 复评截图

| 优化前 | 优化后 |
| --- | --- |
| ![computer_use 操作界面（前）](../ui-review-2026-12-22/images/before-computer-use.png) | ![computer_use 操作界面（后）](../ui-review-2026-12-22/images/after-computer-use.png) |
| ![PTY 控制台（前）](../ui-review-2026-12-22/images/before-pty-console.png) | ![PTY 控制台（后）](../ui-review-2026-12-22/images/after-pty-console.png) |
| ![主窗小宠（前）](../ui-review-2026-12-22/images/before-pet-buddy.png) | ![主窗小宠（后）](../ui-review-2026-12-22/images/after-pet-buddy.png) |
| ![桌面宠物展开（前）](../ui-review-2026-12-22/images/before-pet-desktop-expanded.png) | ![桌面宠物展开（后）](../ui-review-2026-12-22/images/after-pet-desktop-expanded.png) |

另见：[桌面宠物收起态（前）](../ui-review-2026-12-22/images/before-pet-desktop-collapsed.png) /
[（后）](../ui-review-2026-12-22/images/after-pet-desktop-collapsed.png)、[PTY 多会话（后）](../ui-review-2026-12-22/images/after-pty-console-sessions.png)、
[PTY 输出（后）](../ui-review-2026-12-22/images/after-pty-console-output.png)、[宠物 Markdown（后）](../ui-review-2026-12-22/images/after-pet-desktop-markdown.png)、
[主窗小宠收起态（后）](../ui-review-2026-12-22/images/after-pet-buddy-collapsed.png)。

> 一句话：三块界面的风格已经统一；这一轮把**能看、能点、能确认、能续尾**这四件事补上后，
> 它们更像可交付的操作台，而不是演示原型。剩下的主要是信息设计（把人话放到第一层）与
> 真机可访问性验收。
