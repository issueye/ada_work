# UI 优化实施记录（第一至四批）

> **2026-12-18 更新**：桌面客户端已完成 Onevra 外观改造，默认主色改为赤陶、表面改为 Onevra 暖白/暖炭，并直接接入 Onevra 的 Button / Badge / Dialog / Switch / Tabs / Sidebar / Stepper / Toasts 等组件。本文档中的「墨黑默认主色」、冷白截图与当时的设计决策仅作历史记录；当前基线见 [Onevra UI 改造记录](../../ui-onevra/README.md)。

日期：2026-12-16（2026-12-17 追加第四批）
对应评估：[README.md](README.md)

本批实施覆盖评估里「可访问性 P0 + 令牌治理 P1 的可落地部分」：先把**看得见的对比度/色板/中文断行**修掉，再把**宿主与插件共用一张令牌表**、**插件语义色**落地。没有改产品信息架构，也没有重画品牌。

第二批继续完成**字号迁移**与**间距令牌化**，视觉上只做了可读性增强，没有改布局结构。

## 1. 改了什么

### 1.1 单一令牌入口 + 可访问主题（P0）

新增 `ada_chat/internal/design/design.go`：

- 包初始化时从 Lobe UI 令牌复制一套明/暗 `lobe-mygo` Config，创建一次；
- UI 的 `applyTheme`、插件的 `FlatTokens` 都从这里取，不再各写一份映射；
- 新增 `design_test.go`，用 WCAG 公式断言 15 组关键 token 对 ≥4.5:1，防止以后把值改回去。

具体覆盖（只列与本次相关的值）：

| 角色 | 浅色（Lobe 原值 → 现值） | 暗色（原值 → 现值） | 结果 |
| --- | --- | --- | --- |
| TextTertiary | `#8A8A8A` → `#6E6E6E` | 不变 `#8F8F8F` | 浅色 3.25 → **4.80:1**（页面）/5.10（白底） |
| TextPlaceholder | `#B0B0B0` → `#6F6F6F` | `#6B6B6B` → `#8F8F8F` | 浅色 2.17 → **4.7:1**；暗色 3.27 → **5.4–6.0:1** |
| Error | `#F35837` → `#B93B12` | `#E95350` → `#FF8A73` | 浅色 3.35 → **5.35:1**；错误标签底 3.03 → **5.13:1** |
| Success | `#00A03F` → `#067647` | 不变 `#80C933` | 浅色 3.44 → **5.4:1**（页面） |
| Warning | `#FEB400` → `#B54708` | 不变 `#FFBE45` | 浅色 1.79 → **5.1:1**（页面）；警示标签底 4.92:1 |
| Info | `#0076E3` → `#175CD3` | 不变 `#4CB3FF` | 浅色 4.47 → **5.6:1**；信息标签底 5.41:1 |
| GrayActive | 不变 `#666666` | `#666666` → `#B4B4B4` | 暗色 TagGray 2.97 → **8.0:1** |
| BlueActive | `#0D78CE` → `#0B69C7` | 不变 | 蓝标签文字 4.28 → 5.09:1 |
| GoldActive | `#D59300` → `#8F5B00` | 不变 | 「已置顶」金标签 2.47 → 5.4:1 |

语义色同时被「标签文字 / 状态点 / 边框」使用，所以直接改语义基色，而不是逐个改 16 处 `tk.Error` 小字；标签底、填充色仍用原来的 `*Bg` / `*Fill` 令牌，保持柔和。

### 1.2 机器人身份色分主题（P0）

`ada_chat/internal/ui/bots.go` 不再把 8 个高饱和色直接当图标色：

- 旧色作为持久化数据保留（不迁移历史机器人数据）；
- 渲染时 `botAccentColor(tk, color)` 按主题映射到变体；
- 浅色变体压深，暗色变体提亮，头像 14% 同色底不变。

| 身份 | 旧值（持久化） | 浅色渲染 | 暗色渲染 |
| --- | --- | --- | --- |
| 机器人 | `#7858F9` | `#6941C6` | `#A48AFB` |
| 灵感 | `#EB2F96` | `#C11574` | `#F670C7` |
| 思考 | `#1677FF` | `#175CD3` | `#53B1FD` |
| 代码 | `#13C2C2` | `#0E7090` | `#67E3F9` |
| 设计 | `#FAAD14` | `#B54708` | `#FEC84B` |
| 知识 | `#52C41A` | `#067647` | `#85E89D` |
| 上手 | `#F88C13` | `#B93815` | `#FDB022` |
| 工具 | `#383838` | `#475467` | `#98A2B3` |

实测「图标 vs 14% 头像底」：浅色最低 4.19:1（旧值 1.65），暗色最低 6.59:1（旧值 1.71）。

### 1.3 空态：不再抄 `display.Empty` 的中文宽度（P0）

新增 `ada_chat/internal/ui/empty.go`，替换 6 处 `display.Empty`：

- 说明文字 `MaxWidth(360)`，不再用 `13*0.55*34≈243px` 的拉丁估算；
- 说明色改为 `TextSecondary`（浅色 5.41:1）；
- 标题 16/600（原来 14/500），动作按钮紧贴说明；
- 空态「消息会交给这个工作目录里的机器人进程。」现在单行，不再把「进程」拆两半。

### 1.4 输入区、选中态（P1 可落地部分）

- 输入卡圆角 `20` → `design.RadiusCard`（12）；
- 浅色输入卡底改为页面色 `BgLayout`（`#F8F8F8`）+ `Border`，在白色对话卡上形成「内凹面」，不再白上白；暗色继续 `BgElevated`；
- 输入区上下内边距 `12/14` → `12/12`，横向 16；
- 侧栏会话行、机器人行选中时加 **2px 主色竖条**；竖条始终占位（未选中透明），切换不跳字。纯 6%/10% 填充仍小于 3:1，竖条提供真正可感知的状态提示。

### 1.5 插件令牌契约（P1）

`ada_t/lobe.FlatTokens` 从 10 键扩到 **39 键**：

- 补 `accentBg` / `accentText`（解决 `AskForm.tsx` 用 `theme.accentBg` 却在公共映射里拿不到）；
- 补语义色：`error/errorText/errorBg`、`success/successText/successBg`、`warning/warningText/warningBg`、`info/infoText/infoBg`；
- 补 `spaceXS…space2XL`、`fontCaption…fontHeading`、`radiusSM/MD/LG`；
- `ada_chat/internal/plugins/host.go` 的私有 `tokensOf` 改为 `design.FlatTokens(tk.Dark)`，宿主与 `ada_t` 公共 API 共用同一张扁平表；
- `ada_t/docs/plugins.md` 第 6 节重写为完整键表 + 用法示例。

### 1.6 插件 `.tsx` 去掉自创语义色

| 文件 | 改动 |
| --- | --- |
| `ask-helper/AskForm.tsx` | 错误文字 → `theme.errorText || '#B93B12'` |
| `schedule-helper/ScheduleCard.tsx` | 4 处错误/非法/失败 → `theme.errorText` |
| `task-helper/TaskCard.tsx` | 错误 → `theme.errorText`；P4 优先级 → `theme.warningText` |
| `mcp-client/McpCard.tsx` | 错误/停用 → `theme.errorText`；测试状态色走主题 |
| `todo-panel/TodoCard.tsx` | 高优先级 → `theme.warningText`；进行中 → `theme.info`（回退 accent） |
| `bus-panel/BusPanel.tsx` | 「宿主」→ `theme.info`、「allowSelf」→ `theme.warningText`；9px → 12px |
| `workflow-helper/WorkflowCard.tsx` | 状态常量改可访问 fallback，运行时优先 `theme.successText/errorText/tertiary` |

所有绑定都保留浅色 fallback，未下发新键的自建宿主不会渲染成透明/空色。

### 1.7 字号：去掉 10/11px

- 宿主 UI 的 **166 处** 10px/11px 全部改为 `design.FontCaption = 12`（保留 13 标签、14 正文、15/16 标题）；
- 插件 `.tsx` 的 **100 处** 9px/10px/11px 全部改为 `font-size="12"`（含 BusPanel、TodoCard、AskForm、ScheduleCard、TaskCard、McpCard、WorkflowCard、Review、TeamWatch、Usage 等）；
- 现在宿主显式字号只剩 12/13/14/15/16/17/18/19/22/24，`10/11` 计数为 0；
- 小字仍用 `TextSecondary` 或更深的语义色，不靠字号小来区分层级。

### 1.8 间距：从字面量到大半令牌

- 新增 `Space10=10`、`Space20=20`，并给 `Gap/Padding/PaddingX/PaddingY/Margin` 的数值参数批量换成 `spaceXS…space4XL`；
- 1→2、3→4、7→8、9→8、14→16、18→16 这类 outlier 一并归到 2px 基线；
- 统计：非零参数中 **490 个**已使用间距令牌（约 98%）；仅剩 **9 个布局光学值**（`5`×3、`22`×1、`26`×1、`28`×2、`48`×2），分别属于行内微调、团队缩进、引导卡片与预览页留白，暂按布局常量处理；
- 未改尺寸类数字（Width/Height/MinHeight 等），避免把「尺寸」误当「间距」。

## 2. 验证

```powershell
cd ada_chat; go build ./...
cd ada_chat; go test ./... -count=1
cd ada_t;    go test ./...
```

- `ada_chat`：全部包通过（含 UI 套件 100+ 帧、插件装载、设置/团队/任务页、design 对比度测试）；
- `ada_t`：全部包通过（含 `lobe` 新增键、`rt`、`compile`、`stylec`、插件宿主）；
- `design_test` 断言 15 组对比度 + 间距/字号基线；`bots_theme_test` 断言 8 个身份色两套主题下的最低对比。

### 视觉对照

| 优化前 | 优化后 |
| --- | --- |
| ![前-浅色](images/01-light-workspace.png) | ![后-浅色](images/after-light-workspace.png) |
| ![前-暗色](images/02-dark-chat.png) | ![后-暗色](images/after-dark-workspace.png) |

可见变化：空态说明单行 + 加深；侧栏选中竖条；输入区在浅色下形成独立内凹面；10/11px 小字统一为 12px；错误/状态标签在浅色下由亮橙/亮绿变为可读的深色；暗色「本地」「本机运行」不再发灰。

### 指标对照（优化前 → 优化后）

| 指标 | 优化前 | 优化后 |
| --- | --- | --- |
| 浅色三级文字（页面） | 3.25:1，≥108 处小字 | 4.80:1；同类调用全部达标 |
| 浅色错误文字/标签 | 3.35 / 3.03:1 | 5.35 / 5.13:1 |
| 浅色警示/成功/信息标签文字 | 1.79 / 3.44 / 4.47 | 4.92 / 5.14 / 5.41 |
| 浅色占位符 | 2.17:1 | 4.7:1（页面底） |
| 暗色灰色标签文字 | 2.97:1 | 8.0:1 |
| 机器人头像最低对比 | 浅 1.65 / 暗 1.71 | 浅 4.19 / 暗 6.59 |
| 空态中文说明 | 243px 内折行、拆词 | 360px、单行/自然折行 |
| 宿主 10/11px 字号 | 166 处（11px 占显式字号 50.8%） | 0 处；12px 成为元信息主字号 |
| 插件 9/10/11px 字号 | 100 处 | 0 处；统一 12px |
| 间距字面量 | 236 个 Gap、104 个 Padding 调用 | 98% 非零参数走 `space*`，仅 9 个布局光学值保留 |
| 插件令牌键 | 10（缺 `accentBg`） | 39（含语义/间距/字号/圆角） |
| 插件 `.tsx` 自创语义色 | `#c92a2a` 10 处、`#b8860b` 3 处、`#2f6fed` 3 处 | 0 处（示例与 fallback 除外） |

## 3. 还没做（下一批）

1. **浅色弹窗边界**：`feedback.Modal` 的白雾遮罩 + 无边框仍在库里，宿主侧只能等库升级或自绘；建议下一批给 Modal 加 1px `Split` 边框或把遮罩改为黑色 25%。
2. **剩余 9 个光学间距**：5/22/26/28/48 是行内微调、团队缩进、引导卡片与预览页留白，需要按组件命名成 `layout.*` 常量，而不是继续散落。
3. **命名色板**：Blue/Gold 已修；Purple/Red/Magenta 等未在宿主大面积使用，留待插件设计规范统一。
4. **品牌色决策**：仍是「无彩色主按钮 + 未使用的米色 `#F7F2E8`」；是否引入 `#2563EB` 强调色需要产品拍板，本批不动主按钮。
5. **插件静态 lint**：`.tsx` 目前禁止语义色硬编码是约定；下一批在构建期加规则（禁 `#hex`、禁 `font-size < 12`）。
6. **像素基线**：现有 100+ 帧仍只用于人工核对，下一批选 20 个关键界面存 golden。

---

## 4. 第三批：主色调主题 · 统一图标 · 感叹号提示 · 类 macOS 设置

对应反馈三点：① 添加主题、可选主色调；② 用户图标与插件图标和主体一致；③ 减少副标题/注释，改成感叹号图标 + tooltip。落地时按追加要求把**设置项改成「标题在左、控件在右」的类 macOS 布局**。

### 4.1 主色调（7 个预设，明暗各一套四态）

- `Prefs` 新增 `Accent`（JSON `accent`，空/未知回落 `ink`）；设置 → 外观与输入 → **主色调**，色板点选、保存后下一帧全窗口生效。
- `internal/design` 从单例主题扩展为 `ThemeFor(key)` / `ConfigFor(key)` / `FlatTokensFor(key,dark)` / `AccentOf(tokens)`；包初始化一次建好 7 套 `lobe-mygo` Config（lobe 会记住每个主题指针，不能按帧新建）。
- 每个预设覆盖 `Primary/PrimaryHover/PrimaryActive/PrimaryForeground`，并派生 `PrimaryText*`、`Link*`、`PrimaryBg/PrimaryBgHover`（主色与容器底 8%/16% 混合，不再是中性灰）。
- 主色驱动：主按钮与保存按钮、开关、选中侧栏竖条、选中模型/标签、未读「新」、用户/插件图标、插件 `theme.accent/accentBg/accentText`。

| 预设 | 浅色 Primary / Hover / Active / 前景 | 暗色 Primary / Hover / Active / 前景 |
| --- | --- | --- |
| 墨黑（默认） | `#222222` / `#333333` / `#111111` / `#F8F8F8` | `#EEEEEE` / `#FFFFFF` / `#CCCCCC` / `#000000` |
| 靛蓝 | `#2563EB` / `#1D4ED8` / `#1E40AF` / `#FFFFFF` | `#60A5FA` / `#93C5FD` / `#3B82F6` / `#0B1220` |
| 紫罗兰 | `#7C3AED` / `#6D28D9` / `#5B21B6` / `#FFFFFF` | `#A78BFA` / `#C4B5FD` / `#9271F7` / `#0B1220` |
| 青碧 | `#0F766E` / `#115E59` / `#134E4A` / `#FFFFFF` | `#5EEAD4` / `#99F6E4` / `#2DD4BF` / `#042F2E` |
| 松绿 | `#15803D` / `#166534` / `#14532D` / `#FFFFFF` | `#86EFAC` / `#BBF7D0` / `#4ADE80` / `#052E16` |
| 琥珀 | `#B45309` / `#92400E` / `#78350F` / `#FFFFFF` | `#FCD34D` / `#FDE68A` / `#FBBF24` / `#451A03` |
| 玫红 | `#BE185D` / `#9D174D` / `#831843` / `#FFFFFF` | `#FDA4AF` / `#FECDD3` / `#FB7185` / `#4C0519` |

> 所有预设：按钮前景在主色/悬停/按下三态都 ≥4.5:1；主色线形图标放在 14% 主色淡底上 ≥3:1（`design_test.TestAccentPresetsStayReadable` 遍历断言）。
> 插件侧：`SyncTheme` 的去重键从 `light/dark` 改为 `light:accent`，同一明暗下换主色也会重新下发；`tokensOf` 改走 `design.FlatTokensOf(tk)`，从已应用令牌反查主色调。

![靛蓝·浅色 设置页](images/theme-blue-light-settings.png)
![紫罗兰·暗色 设置页](images/theme-violet-dark-settings.png)

### 4.2 用户图标与插件图标

- 不再使用 `display.Avatar` 的名字哈希渐变/彩色球（原用户头像、插件抽屉均为随机彩色渐变）。
- 新增 `internal/ui/tone_icons.go`：`tonedIcon` = 圆角方块（半径 `size/4`）+ 主色 14% 淡底 + 主色线形图标，与机器人头像同一手法；`userAvatar` 固定 `UserRound`；`pluginGlyph` 按 `plugin.json` id 映射语义图标（任务/总线/回顾/监听/进度/定时/提问/MCP/用量/流程等），未登记的第三方插件回落拼图。
- 默认墨黑主题下用户/插件图标为中性黑白灰；选择靛蓝等主色后整组图标随 `accent` 着色（暗色为浅主色线稿 + 深色淡底）。
- 删除会话确认框也改用 `tonedIcon(MessageSquare)`；机器人身份色仍保留各自身份色（评估中已为主题化变体），不属于本次用户/插件图标范围。

![默认墨黑·插件抽屉](images/neutral-plugin-tray.png)
![靛蓝·暗色 插件抽屉](images/theme-blue-dark-plugin-tray.png)

### 4.3 副标题/注释 → 感叹号图标 + tooltip

> 2026-12-17 追加：这条只保留在 Agent 弹窗等其它表单。常规设置改为常驻副标题，
> 见 §5。

- 新增 `internal/ui/hints.go`：
  - `hintTip(c, tk, text)`：18×18 的 `CircleAlert`（圆圈感叹号）图标，悬停/键盘聚焦由 `overlay.Tooltip` 显示完整说明；`Tooltip` 同时把说明写入无障碍 `Description`，读屏可读。
  - `hintField(...)`：设置字段标题行 = 名称 + 感叹号；不再向 `form.Field.Desc` 传常驻文本，但仍由 `form.Field` 负责字段注册、校验错误（`SetError`）。
- 已迁移为 tooltip 的说明：
  - 常规设置全部页签：显示名称、数据目录、机器人根目录、无进展中断、定期自检/检查周期/只报告/合并后润色、leader 监听开关与四个阈值、外观/主色调/Enter 发送、环境页两段总说明与保存校验说明、技能自检补充说明、其他页引导说明；
  - Agent 弹窗：RPC Agent 组说明、Agent 路径、preset；
  - 机器人/项目组/供应商弹窗的 `botField` 说明（名称/模型/思考等级/工作目录/权限/项目组/介绍/图标等），思考等级与权限的动态生效说明合并进标题旁同一枚提示；
  - 项目组弹窗：模板操作说明、隔离模式含义、项目目录/项目组路径/leader/成员提示；侧栏「项目组」说明不再占一行；
  - 供应商弹窗顶部两段说明、Replay 离线说明、思考级别操作说明；
  - 插件列表顶部生效时机说明、任务板顶部操作说明、删除对话/记忆/项目组/移出成员/插入上下文的补充解释、角色模板与项目组模板说明。
- **保留可见的**：错误/警告/校验结果、动态计数与当前生效配置（如「当前生效：每 10 秒扫描…」）、空状态引导、菜单里的极短快捷键提示；这些是操作信息而不是可隐藏的注释。
- 工具验证：`hints_test.go` 断言旧副标题不再出现在可见文本、每个提示按钮挂载了完整 `Description`，并悬停主色调的感叹号确认浮层真的出现（见下图）。

![感叹号 tooltip 实际悬停](images/hint-tooltip.png)

### 4.4 类 macOS 设置行（标题左 / 控件右）

- `hintField` 与 `botField` 重写为两列：左侧标题（14/500，必填 `*` 与感叹号提示紧邻），中间弹性留白，右侧控件列 `Width(400)`、`MaxWidthPercent(62)`、可收缩；标题与控件垂直居中。
- 开关类（定期自检/只报告/合并后润色/启用监听/Enter 发送/共享插件）控件靠右贴齐；输入框/下拉/路径选择/色板在右列内对齐。
- 项目组弹窗的自定义行（隔离模式、项目目录、项目组路径、leader、成员、共享插件）改用 `settingRow`；成员改为小号按钮横向换行；共享插件从整行文字按钮改为标准开关。
- 机器人模型选择原本是展开的整列单选项，改为与权限/思考等级一致的下拉（`field.Select`）；测试同步为先点开当前值「跟随供应商（model-a）」再选 `model-b`。
- 设置弹窗保留左侧导航、右侧行式明细；弹窗宽度（560 Agent / 620 项目组 / 880 供应商 / 920 设置）内右列自动收窄。环境页是表格式编辑器、模型编辑器是内嵌密集子表单，均保留原有宽度与排布。常规设置后来已改为主区页面，见 §9。

![类 macOS·项目组弹窗](images/mac-settings-team-dialog.png)
![类 macOS·机器人弹窗](images/mac-settings-bot-dialog.png)
![类 macOS·供应商弹窗](images/mac-settings-provider-dialog.png)
![类 macOS·技能自检设置](images/mac-settings-skill-audit.png)
![类 macOS·leader 监听设置](images/mac-settings-leader-watch.png)

### 4.5 第三批验证

- 新增/更新测试：
  - `internal/design/design_test.go`：`TestAccentPresetsStayReadable`（7 预设 × 明暗 × 三态 + 图标淡底 + `AccentOf`/`FlatTokensOf` 反查）；
  - `internal/ui/theme_test.go`：`TestAccentSelectionAppliesAndPersists`（真实 UI 打开设置 → 点靛蓝 → 保存 → `Prefs.Accent=="blue"` 且明暗不变；再渲染暗色+紫罗兰）；
  - `internal/ui/hints_test.go`：`TestSettingsHintsAreTooltips`（旧常驻说明消失、感叹号按钮带 `Description`、悬停浮层出现）；
  - `bot_model_test.go` / `provider_manager_test.go`：随下拉与标签收敛更新操作步骤与断言文案。
- `cd ada_chat; go test ./... -count=1` 全部通过（UI 套件 100+ 帧）。
- `cd ada_t; go test ./... -count=1` 全部通过。

### 4.6 仍未做

- 浅色弹窗白雾遮罩/无边框（反馈 3 与此无关，仍待库升级或自绘）。
- `.tsx` 构建期 lint（禁硬编码色/小于 12px 字号）与 20 个关键界面的像素基线尚未接入 CI。
- 通知/开关的焦点环仍用 Lobe `Info` 蓝（语义信息色），自定义主色下焦点环不随 accent 变色；如需完全跟随可另建 Focus token。

## 5. 第四批（2026-12-17）：常规设置 · 搜索型两栏布局

按参考截图把**常规设置**改成搜索型设置窗口；Agent、供应商、项目组弹窗保持原布局。

- 左栏：顶部 `ui.SearchField`「搜索设置」，下方 `ui.Sidebar` 两级分组（常用 / 高级），保留图标；
  底部版本号改为状态点 + 版本。搜索按页面标题、副标题与字段关键词过滤；当前页被筛掉时
  自动跳到第一个结果，无结果时显示空态，Esc 清空关键词恢复全部大项。
- 两栏之间加 1px 整高主边框色**明显分格线**；右栏字段行底部仍用 1px 细分隔线。
- 右栏：顶部 22px 页面标题 + 12px 副标题（`FontPageTitle` 令牌）。新的 `settingsField`
  把原先藏在感叹号 tooltip 里的说明改成常驻可见的字段副标题：左边标题 + 说明，右边控件，
  底部 1px 分隔线；`settingsActionRow` 供按钮类行复用同一套列宽与分隔线。Agent 弹窗的
  `hintField` 仍保留 tooltip 形态。
- 外观与输入：深浅色由下拉改为 `ui.Segmented`（跟随系统 / 浅色 / 深色）；主色调仍为 7 个
  预设色点，右侧增加当前明暗的只读 `#hex` 色值（新增 `design.AccentHex`）；Enter 发送仍是开关。
- 环境、技能自检、其他页的操作按钮改用同款 action row；字段注册、校验错误与保存流程不变。
- 验证：`ada_chat` 的 `go test ./... -count=1`、`go vet ./...` 通过；新增
  `TestSettingsLayout`、`TestSettingsSearch`、`TestSettingsThemeSegmentedSaves`，并更新
  `hints_test.go` 对常驻说明的断言。

![搜索型设置·外观与输入](images/settings-search-appearance.png)
![搜索型设置·leader 监听](images/settings-search-team-watch.png)
![搜索型设置·搜索主题色](images/settings-search-result.png)

## 6. 追加（2026-12-17）：项目组汇总主区白底

- 团队汇总直接占主区、没有对话卡那层 `Background(BgContainer)`，此前整块露出页面的
  `BgLayout` 浅灰。现给 `teamOverviewPageView` 的根 Column 设 `Background(tk.BgContainer)`，
  让概览 / 共享记忆 / 任务 / 需求 / 问题各页统一白底；暗色走主题暗容器底。
- 新增 `TestTeamOverviewUsesWhitePanel`：在 980×760 的团队汇总帧右下空白处采样像素，
  断言是白色而不是 `BgLayout` 的 #F8F8F8。

![项目组汇总·白底](images/team-overview-white.png)

## 7. 追加（2026-12-17）：主区独立页统一外框与固定页头

- 新增 `pageFrame` 作为主区独立页面唯一外框：主对话、记忆、插件列表、项目组汇总和
  `page.main` 插件整页共用 `BgContainer` 白底、1px 边框（浅色 `Border` / 暗色
  `BorderSecondary`）、`BorderRadiusLG` 圆角、`Clip` 与右/下 8px 外边距；左外边距随
  `sidebarOpen` 在 0 / 8 之间切换。§6 的团队白底并入这个统一外框。
- 新增 `pageHeader` / `pageHeaderSpec`：上述独立页面（含主对话）的页头统一固定为
  `chatHeaderHeight`（54），并沿用主对话标题栏的 8/16 内边距；左侧为 15px/600 标题
  （可带图标、12px Meta 与说明图标），右侧为动作按钮。团队汇总、记忆原来的 Heading 3
  标题也改为同一规格，页面切换时头部高度不再跳动。
- 记忆页：标题与统计放进 `pageHeader`，分隔线下的筛选行独立；返回按钮统一为
  「← 返回对话」。
- 插件列表页头由 44px 改为 54px；`page.main` 插件整页的 36px 返回栏也换成 54px
  `pageHeader`（owner 作左侧标题，「← 返回对话」在右）。
- 验证：`go vet ./...`、`go test ./... -count=1` 通过；`plugin_list_test.go` 与
  `plugin_slots_test.go` 增加 `ADA_CHAT_SHOT_DIR` 截图输出，便于逐页比对。

![主对话页头与卡片](images/page-frame-chat.png)
![记忆页统一外框](images/page-frame-memory.png)
![插件列表页统一外框与页头](images/page-frame-plugin-list.png)
![page.main 插件整页统一外框与页头](images/page-frame-plugin-slot.png)

## 8. 追加（2026-12-17）：机器人状态点移到头像右下角

- 侧栏 `botRow` 原先在行尾（折叠箭头旁）画 6px 状态点，和头像对不上；现在把
  22×22 头像包进同尺寸容器，用绝对定位在右下角叠 8px 状态点（外扩 1px），并用
  行底（`BgLayout` / 选中 `FillTertiary` / 悬停 `FillSecondary`）描 1.5px 边，
  与头像同色时也分得清；行尾不再画状态点。
- 新增 `TestBotStateDotOnAvatarCorner`：在侧栏机器人行的像素里找状态色，断言
  它只在左半头像附近、位于行下半部，而不是原来的行右端。

![机器人状态点贴在头像右下角](images/bot-state-dot.png)

## 9. 追加（2026-12-17）：常规设置改为主区独立页

- 常规设置不再是 `feedback.Modal` 弹窗：删除 `settingsDialog`，状态 `settingsUp`
  改名为 `settingsPageOpen`。`Root` 在侧栏之后和团队汇总、记忆、插件列表同层
  路由到 `settingsPageView`（引导进行中则直接替换引导内容）。
- `settingsPageView` 复用统一 `pageFrame` 与固定 54px `pageHeader`：左侧标题「设置」，
  右侧「取消」「保存」动作；下面仍复用原「搜索设置 + 分组导航 + 字段明细」的内容，
  主体去掉原 `Height(540)`，用 `Grow(1)` 填满页面剩余高度。
- 页面有侧栏，所以拿到的宽度比原 920 弹窗窄：`settingsNavWidth` 196 → 176，
  主色色点 28 → 22（勾选图标同步缩小），`深浅色` 分段控件不再强制等宽，避免在
  980 宽窗口下出现裁切；颜色、说明与交互语义不变。
- 左右栏之间的分格线左侧也补 16px 留白（左栏 `Padding(0, space2XL, 0, 0)`），
  与右侧已有留白对称，导航项背景不再贴到线上。
- 页面互相切换：`openSettings` 先关闭记忆/插件列表/团队汇总/插件整页；从设置页点
  会话、机器人行、新建会话、团队汇总或 page.main 入口时同步关闭 `settingsPageOpen`。
  页内搜索无词时 Esc 退出设置页（有词时仍由搜索框先清词）。
- 新增 `TestGeneralSettingsIsPage`：断言侧栏仍可见、页头有取消/保存、取消不写偏好、
  点侧栏会话可退出设置页；`go vet ./...`、`go test ./... -count=1` 通过。

![常规设置页·外观与输入](images/settings-search-appearance.png)
![常规设置页·leader 监听](images/settings-search-team-watch.png)
![常规设置页·搜索主题色](images/settings-search-result.png)

## 10. 追加（2026-12-17）：能力抽屉抬高 + 工具/技能/插件标签页

- 能力抽屉顶部从 `TitleBarHeight + chatHeaderHeight` 抬到 `TitleBarHeight`，与右侧主区
  页面顶对齐；展开时盖住对话标题栏的右半部分，用抽屉页头自己的「收起能力栏」按钮（原
  「关闭能力抽屉」）或 Esc 关闭。页头去掉重复的「工具 · 技能 · 插件」副标题。
- 原三个可折叠类目改成 `nav.Tabs` 方形下划线标签页（`工具` / `技能` / `插件`），
  同一时间只渲染选中的一类；数量与说明图标改放在标签页内容顶部。`capsLists` /
  `capsSection` / `capsSectionOpen` 的折叠状态一并删除，改由 `capsTab int` 记住选中的标签。
- 明细页、返回能力列表、刷新/技能自检/新建技能、`panel.right` 插件卡保持不变。
  `caps_test.go`、`skill_audit_ui_test.go` 的能力用例同步改为点标签页切换。

![能力抽屉·工具标签](images/caps-tabs-tools.png)
![能力抽屉·技能标签](images/caps-tabs-skills.png)

## 11. 追加（2026-12-17）：左侧栏每次打开全部收起 + 全部收起按钮

- `ui.New` 建好 `botCollapsed` / `teamCollapsed` 后调用 `collapseAllSidebar()`：当时
  所有项目组只留组行（组员隐藏）、所有机器人只留机器人行（会话隐藏），`botExpanded`
  与 `archiveOpen` 也复位。折叠状态只在当前界面实例内，重新打开界面仍从全收起开始。
- 侧栏「机器人」页头在搜索图标左侧新增「全部收起」按钮
  （`lucide.ListCollapse`，无障碍名称为「全部收起」）。点击后把已经展开的组员、会话、
  「展开其余 N 个会话」与归档分组全部收回；顶层组行和机器人行仍在。
- 原有二级展开（展开组员 → 展开会话 → 默认只露最近 3 条，再「展开其余 N 个会话」）
  保持不变。旧测试里依赖默认展开的用例改为先点展开；新增
  `TestSidebarAllCollapsedOnOpenAndButton` 守住默认态、按钮一键盘收和重新打开复位。

![左侧栏打开时全部收起](images/sidebar-all-collapsed-on-open.png)
![左侧栏全部展开后（可点「全部收起」收回）](images/sidebar-expanded-before-collapse-all.png)

## 12. 追加（2026-12-17）：缓存命中率区分「本轮累计」与「最近一次调用」

- 用量行文案从「缓存命中」改成「本轮累计缓存命中」，公式不变：
  `ΣcacheRead / ΣinputTokens`。这样 68%（整轮六次调用的累计）不会再被误读成当前
  这次调用的命中率。弹出明细的同一行也改成「本轮累计缓存命中」。
- 明细新增「最近一次调用命中」：`LastCacheRead / LastInputTokens`。数据由
  `agent-loop` 每次模型调用后记下 `resp.Usage` 的两个值，经 `seamagent.UsageEvent` /
  `Result` → `control.TurnUsage` → `app.Usage` → `plugins.UsageInfo` 传到
  `session-stats` 的 UsageCard；旧 agent 不报 `lastInputTokens` 时不显示这行，
  避免把未知显示成 0%。
- `usageKeyOf` 纳入两个新字段，实时刷新仍能触发；`prompt-cache.md` 补了两口径说明。
  测试覆盖两步调用的末次/累计区别（`TestUsageLatestCallIsSeparateFromTurnTotal`）、
  `UpdateUsage` 映射、实时写快照、UI 文案与旧数据隐藏。

![用量明细：本轮累计与最近一次调用命中](images/composer-usage-latest.png)

---

## 13. 追加（2026-12-17）：右侧浮动插件停靠 · 插件分类 · 定时任务/MCP 改整页

对应反馈四点：① 右侧浮动插件贴近右边、收起只留一个靠右图标；② 插件按分类展示；③ 定时任务插件改为整页 page；④ MCP 客户端改为整页 page。

### 13.1 右侧浮动插件停靠右缘、收起只剩一枚图标

- 宿主 `chatTopRightOverlay` 保留顶部 16 DIP 呼吸，右侧停靠留白从 16 DIP 收到 **4 DIP**（`chatOverlayRightMargin`）；展开卡片内容右缘在 1180 宽窗口约 1154，紧贴对话区右缘。
- `review-panel/ReviewCard.tsx`、`team-watch-panel/TeamWatchCard.tsx`、`todo-panel/TodoCard.tsx` 统一改成「展开卡片 / 收起图标」二态：
  - 收起：只画一枚 **36×36、圆角 10** 的主色淡底描边图标，外层 `align="end"` 贴右排列；不再常驻标题、状态、进度等文字。
  - 展开：仍是 288 宽的完整卡片（回顾/监听状态详情、任务步骤列表），点标题行再收起；按会话记住开合状态不变。
  - 图标颜色带状态：回顾可用/监听开启用主色，等待/关闭用三级灰；任务进行中蓝色、全部完成绿色。任务卡默认仍展开（进行中的计划一眼可见），收起后同样只剩图标。
- 修复 `ada_t/backend/mygoui` 的 AUI 图标映射缺少 `eye` 导致监听浮窗眼睛图标不显示的问题，并补 `TestIconByName` 覆盖。

![回顾浮窗收起：仅右缘一枚图标](images/batch4-dock-collapsed-review.png)
![三张浮动插件全部收起：任务/回顾/监听三枚图标贴右排列](images/batch4-dock-three-icons.png)
![回顾展开：卡片停靠右缘](images/batch4-dock-review-expanded.png)
![监听展开：任务与回顾保持收起图标](images/batch4-dock-watch-expanded.png)

### 13.2 插件按分类展示

- 新增 `ada_chat/internal/ui/plugin_categories.go`：分类是宿主展示层归类，不改插件契约；未登记插件自动归「其他」。

| 分类 | 内置插件 |
| --- | --- |
| 对话与任务 | 任务面板、任务进度、提问与通知、回顾浮窗、回顾行、leader 监听浮窗 |
| 集成与自动化 | MCP 客户端（mcp-client）、定时任务、流程编排 |
| 运行与诊断 | session-stats（用量）、消息总线、总线助手 |
| 其他 | 未登记/第三方插件回落 |

- 插件抽屉：按分类分组显示标题 + 数量 + 分类内的图标栅格；插件列表页用同一张表分组并显示每组数量。
- `pluginForm` 现在会把声明 `page.main` 的 MCP 客户端、定时任务标为「整页」。

![插件抽屉按分类展示](images/batch4-plugin-tray-categories.png)
![插件列表页按分类展示](images/batch4-plugin-list-categories.png)

### 13.3 定时任务改为 page.main 整页

- `ada_go/plugins/tool/schedule-helper/plugin.json`：槽位从 `dialog.layer` 改为 `page.main`，标题「定时任务」。
- `ScheduleCard.tsx` 由自绘 `Modal` 改为全幅整页：路径/刷新工具行、空态、任务卡片列表（立即运行/停用/启用/删除）、新建任务表单；去掉插件自绘标题栏、遮罩、关闭 × 与取消按钮，改由宿主统一页头 + 「← 返回对话」。
- `Host.OpenSchedule()` 改走 `OpenPage("schedule-helper")`；`OpenPage` 成功时向插件发一次 `open` 提示，整页组件复用挂载时仍会重新读取磁盘清单。

![定时任务整页](images/batch4-schedule-page.png)

### 13.4 MCP 客户端改为 page.main 整页

- `ada_go/plugins/tool/mcp-client/plugin.json`：槽位从 `dialog.layer` 改为 `page.main`，标题「MCP 服务器」。
- `McpCard.tsx` 由自绘 `Modal` 改为整页：顶部路径/刷新/保存工具行，服务器卡片（测试/停用/启用/删除）、新增服务器两行输入与「添加」；「保存」成功后不再关闭页面而是留在本页继续编辑并 toast 提示，同时去掉常驻说明副标题。
- `Host.OpenMCP()` 改走 `OpenPage("mcp-client")`；`openByEvent` 只剩仍为弹窗的流程编排、消息总线。

### 13.5 多整页插件并存的关键修正

- 此前没有内置插件使用 `page.main`，`Host.Draw` 会画出该槽位所有贡献者；MCP 与定时任务同时声明后，打开一个会把另一个也叠出来。
- `Host.Draw` 对 `SlotPageMain` 按 `pageOwner` 过滤，只绘制当前占用者；`pluginPage` 页头读取插件展示名/`page.main` 标题并配同一套语义图标（定时任务用日历时钟、MCP 用插头）。
- 跨页回归：打开 MCP 页面时不得出现「新建任务」，打开定时任务页面时不得出现「新增服务器」。

![MCP 客户端整页](images/batch4-mcp-page.png)

### 13.6 验证

- `ada_chat`：`go test ./... -count=1` 全部通过（含 UI 全量套件、插件宿主测试）。
- `ada_t`：`go test ./... -count=1` 全部通过（含新 `eye` 图标映射）。
- 修改/新增的回归：
  - `status_float_test.go`：收起时无标题/状态文字、停靠图标可点开、展开后仍实时刷新、三枚停靠图标点开顺序为 任务→回顾→监听。
  - `todo_test.go` / `todo_overlay_margin_test.go`：折叠后只留图标、再点图标展开、右侧停靠位置断言。
  - `plugin_tray_test.go`：分类标题顺序与插件归属、MCP 从抽屉打开整页并收起抽屉。
  - `mcp_test.go` / `mcp_ui_test.go` / `schedule_test.go`：整页接管主区、宿主返回栏、保存留在页面、返回后 pageOwner 清空。
  - `internal/plugins/*_test.go`：MCP/定时任务贡献 `page.main`、可占用并释放整页。

## 14. 追加（2026-12-18）：Agent 并入常规设置 · 供应商改为主区 page

- 左下角用户菜单删掉单独的「Agent」入口（`openAgentSettings` / `agentDialog` /
  `agentUp` 一并移除）；「常规设置」左栏在「个人资料」之后新增「Agent」页，
  展示 `Agent 路径` 与 `Agent preset` 两个字段。这两项共用 `u.settings` 草稿，
  页头「保存」统一校验：general 与 Agent 的路径/预设一起通过才落盘，失败会跳到
  对应页并挂字段错误。
- 供应商管理不再是 880px 的 `feedback.Modal`（删除 `providerDialog` / `providerUp`）：
  改成与常规设置同一套 `pageFrame` + 固定 `pageHeader` 的主区 page（`providerPageOpen`
  路由，页头「取消 / 保存」，`取消` 关页不写草稿，保存仍走 `saveProviders` 的全套校验）。
  左侧会话列表与项目组等其他主区整页切换都会关掉该页。
- 模型编辑器的内联取消按钮改名为「取消编辑」，避免与 page 页头的「取消」重名。
  其余供应商列表 + 两页签（供应商信息 / 模型列表）的布局保持不变。
- 供应商 page 的左右两栏之间补上常规设置同款分割线：`Width(1)` + `tk.Border` 主边框色，
  左右各留 16px（`space2XL`）；外层用 `Grow(1)/Basis(0)` 撑满页面高度，右栏明细改入
  独立 `Scroll`，分割线从头到底，不再半途而废。
- 测试同步：`TestUserPopoverHasSettingsEntries` 验证用户菜单不再有 Agent、常规设置里
  有 Agent 页；`TestProviderPageIndependent` 验证供应商是保留侧栏的主区 page；
  provider manager/save 与全量 UI 测试通过。测试夹具补了有效 preset，以适配合并后
  的统一保存校验。

![常规设置 · Agent 页](images/settings-agent-merged.png)
![供应商管理主区 page](images/provider-page.png)

## 15. 追加（2026-12-18）：供应商页对齐常规设置的搜索型两栏

- 供应商页的左栏从 236px 列表改成和常规设置一样的 176px 导航宽：顶部是
  `ui.SearchField`「搜索供应商」+ 添加按钮，下面用 `ui.Sidebar` / `SidebarSection`/
  `SidebarItem` 画带类型图标的供应商导航；当前生效的供应商在行尾显示主色星标，底部
  沿用绿色圆点 +「N 个供应商」计数。搜索按名称、类型、模型 ID/思考级别过滤；当前项
  被筛掉时自动跳到第一个可见结果并回到「供应商信息」页签。没有结果时左栏与右栏都有
  空态；Esc 先清关键词，关键词为空才退出供应商页。
- 页头跟「设置」对齐：只保留 15px 标题「供应商」与右侧「取消 / 保存」，不再在页头
  塞图标、数量或问号提示。右栏顶部改用常规设置的 `settingsHeading`：22px/700 的当前
  供应商名称 + 12px 常驻说明（类型、模型数与「保存后新启动的机器人进程才使用」）。
  下面仍是「供应商信息 / 模型列表」两页签。
- 「供应商信息」从原来的 `botField` tooltip 行改为 `settingsFieldRow`：左列标题 +
  常驻描述，右列 300px（最宽 54%）控件，行底 1px `BorderSecondary` 分隔线。
  「默认供应商 / 移除供应商」也走同款设置行，不再用孤立的提示图标和顶部删除按钮。
  类型文案改为「OpenAI 兼容 / Replay（离线脚本）/ 跟随 preset」。
- 「模型列表」顶部的说明与添加按钮、模型行也收进同一套字段行；模型编辑器随后改为
  独立弹窗（见 §16），原来的四列小格一并取消，模型 ID / 上下文长度 / 最大输出 /
  摘要阈值 / 思考级别的说明直接可见。
- 新增 `TestProviderSearch`（搜索、自动切换并回到信息页签、无结果空态、Esc 两级行为）；
  `TestProviderManagerLayout` 增加搜索框与常驻说明断言，原有模型/删除/保存流全部通过。
  全量 `go test ./... -count=1` 通过。

![供应商页 · 搜索型两栏](images/provider-page.png)
![供应商页 · 模型列表字段行](images/provider-models.png)
![供应商页 · 搜索](images/provider-search.png)

## 16. 追加（2026-12-18）：添加 / 编辑模型改为弹窗

- 模型编辑器从模型列表下方的内联卡片改为 560px 宽的 `feedback.Modal` 弹窗：标题按场景为
  「添加模型」/「编辑模型」；编辑时带出该模型现有的 ID、上下文长度、最大输出、摘要阈值、
  思考级别，添加时为空白表单。底部动作沿用「取消编辑 / 保存模型」，右上角有关闭按钮。
- 弹窗内容仍用 `settingsFieldRowSized`（与常规设置同款的两栏结构、控件列宽和行底
  分隔线，纵向留白略收紧）；顶部写明保存后写入当前供应商草稿，仍需点页头「保存」
  才会写入配置。校验失败（如模型 ID 为空）时弹窗保持打开，错误直接显示在字段下方。
- 弹窗打开时 Esc 先由 `feedback.Modal` 消费，只关弹窗且不退出供应商页——`providerPageView`
  的 Esc 判定增加 `!u.modelEditor` 短路，避免一按 Esc 把页头和弹窗一起关掉；取消、
  关闭按钮、点击遮罩同样只关闭弹窗。弹窗成功保存后仍只改 `providerList` 草稿，页头
  「保存」才走原来的落盘与校验流程。
- 新增 `TestModelEditorModal`：编辑弹窗带出 `deepseek-chat`、添加弹窗模型 ID 为空、
  Esc 仅关闭弹窗且保留模型列表页；`TestProviderManagerLayout` 扩展空模型 ID 的弹窗内
  校验与取消关闭。全量 `go vet ./...`、`go test ./... -count=1` 通过。

![添加模型 · 弹窗](images/provider-model-editor.png)
![编辑模型 · 弹窗](images/provider-model-edit-modal.png)

## 17. 追加（2026-12-18）：机器人 / 项目组的新建、编辑弹窗统一为设置风格

- 四个表单弹窗（新建/编辑机器人、新建组员共用机器人弹窗，新建/编辑项目组）共用
  `formDialogWidth = 880`；`feedback.Modal` 的标题、关闭与底部动作已经一致，本次把
  内容也统一成同一套字段行。机器人内原本为 900、项目组为 620 的弹窗宽度都收口到 880。
- 机器人弹窗的 `botField`、项目组弹窗的 `settingRow` 调用全部换成
  `settingsFieldRowSized(..., spaceXL, ...)`：左列 14px/500 标题 + 12px 常驻说明，
  右列 300px（最宽 54%）控件，行底 1px `BorderSecondary`。原先收纳在标题旁问号里的
  说明（名称、模型、思考等级、工作目录、权限、项目组、介绍、图标，以及隔离模式、
  项目目录、项目组路径、leader、成员、共享插件等）现在直接可见；弹窗内不再有「查看说明」。
- 机器人弹窗左栏从自绘按钮改为设置页同款 `ui.Sidebar`：176px 宽、图标、方向键/首字母
  选择与相同的选中样式；三页（基本/提示词/环境变量）共用 560px 主体高度，切页时不
  跳高度。环境变量页改为「环境变量 + 常驻说明」的整宽编辑区（与设置里的环境页一致）；
  图标选择器缩为 32px 按钮、6px 间距，8 个图标在新控件列内排成一行。
- 顶部预览新增常驻提示（编辑时说明改名/图标立即生效、进程相关改动会重启、系统提示词
  下次启动生效）。角色模板标题改为「角色模板」，并和「从模板开始」「模板组员」预览
  一起改成与字段一致的标题 + 说明排版；模板区底部加 1px 分隔线。删除已无调用点的
  `settingRow` 辅助函数。
- 新增 `TestBotDialogsShareFieldRowStyle` / `TestTeamDialogsShareFieldRowStyle` 校验
  新建/编辑弹窗同为 880 宽、常驻说明可见；同步更新角色模板的 `Find` 断言，全量
  `go vet ./...`、`go test ./... -count=1` 通过。

![新建机器人 · 统一字段行](images/bot-dialog-unified.png)
![编辑机器人 · 统一字段行](images/bot-edit-dialog-unified.png)
![新建项目组 · 统一字段行](images/team-dialog-unified.png)
![编辑项目组 · 统一字段行](images/team-edit-dialog-unified.png)

## 18. 追加（2026-12-18）：左右布局左栏去灰底 + 边距统一

- MyGo 的 `ui.Sidebar` 自带 `Surface`（`FillTertiary`）灰底和 10px 外衬。新增
  `plainSidebar` 统一覆盖：`Background(所在底色)` + `Padding(0)`。常规设置、供应商页
  用 `tk.BgContainer`，机器人新建/编辑弹窗用 `tk.BgElevated`；三处左侧导航不再画
  灰色背景盒，直接透出页面/弹窗底色。
- 去掉外衬后，`SidebarItem` 自带的 8px 横向内距成为左边缘：选中条外沿与搜索框左对齐
  （设置页搜索框同宽）；分组标题、设置/供应商页空态和底部版本/计数行统一改用 8px
  横向留白。左列宽度（176px）、16px 右留白、1px 垂直分割线与右侧内容边距保持不变。
- 新增 `TestLeftPanesUsePageBackground`：在常规设置、供应商页、机器人弹窗的左栏空白
  处取样，要求像素为白色且与相邻右侧底色一致，防止灰底回归。
  全量 `go vet ./...`、`go test ./... -count=1` 通过。

![常规设置 · 去灰左栏](images/settings-agent-merged.png)
![供应商 · 去灰左栏](images/provider-page.png)
![新建机器人 · 去灰左栏](images/bot-dialog-unified.png)

## 19. 追加（2026-12-18）：提示词页标题移到输入框上方

- 机器人弹窗「提示词」页的「系统提示词」从 `settingsFieldRowSized` 两栏字段行改成
  堆叠布局：14px/500 标题 + 12px 常驻说明放在整宽文本域正上方；去掉原来的行底 1px
  分割线，只保留文本域自己的边框。文本域从右侧 300px 列恢复到右栏整宽。
- `TestBotDialogTabs` 增加几何断言：标题顶部在文本域顶部之上，文本域宽度 > 500。

![添加机器人 · 提示词页标题在输入框上方](images/bot-dialog-prompt.png)

## 20. 追加（2026-12-18）：引导页对齐常规设置的字段行与留白

- 首次引导的欢迎卡片从 `MaxWidth(580)` / 不对称内边距改为 `MaxWidth(720)` / 四边
  32px；顶部欢迎语与进度不变。新增 `onboardStepHeader`：每一步的标题用 18px/600，
  下面常驻该步说明（数据与目录、Agent、模型供应商、确认）。
- 四步里的 `botField` 全部换成 `settingsFieldRowSized(..., spaceXL, ...)`：字段标题
  与常驻说明在左，控件在右，行底 1px `BorderSecondary` 分隔线；不再画 `onboardLabel`
  小标题，也不再用标题旁问号。第一步的显示名称 / 数据目录 / 机器人根目录，第二步的
  Agent 路径 / Agent preset，第三步的供应商 / Endpoint / 模型 / API Key 都补齐可见
  说明；确认页摘要也改成同款字段行（标签 + 单行截断的值）。
- `TestOnboardingShownOnFirstRun` / `TestOnboardingStepsNavigate` / `TestOnboardingFinishSaves`
  增加常驻说明与「没有查看说明 tooltip」断言；四步截图已同步。
  全量 `go vet ./...`、`go test ./... -count=1` 通过。

![引导页 · 数据与目录](images/onboarding-step1.png)
![引导页 · Agent](images/onboarding-step2.png)
![引导页 · 模型供应商](images/onboarding-step3.png)
![引导页 · 确认](images/onboarding-confirm.png)

## 21. 追加（2026-12-18）：leader 监听配额改为按任务独立

- 旧逻辑 `teamWatchSent` 以 leader bot 为 key：多个下属各自触发提醒时共用同一份
  `MaxPerHour`（默认 6、设置页上限 1000）的小时额度，一个任务用满后其它任务的提醒
  也会被挡到窗口滚出。现在改为 `teamWatchSentByTask`，按 `TaskID` 记录最近一小时
  的投递；`scanTeamWatch` 只判断该任务自己的额度，多个任务互不挤占。同一任务的
  冷却、滚动一小时窗口、默认值和 `ADA_TEAM_WATCH_MAX_PER_HOUR` 环境变量保持不变。
- 设置页字段改名为「每任务每小时提醒上限(条)」，说明写明各任务独立计算；当前生效
  摘要同步。`team-watch-panel` 的详情改为「每任务每小时最多 N 次 · 累计已提醒 N 次」，
  明确 `reminders` 是所有任务 `WatchCount` 的累计值，不是小时配额用量。
- 重写 `app.TestTeamWatchTaskQuota`：第一个任务耗尽自己的额度后，新加入的第二个停滞
  任务仍能收到自己的首次提醒；同步更新设置页、浮窗文案断言与文档。

![leader 监听浮窗 · 每任务配额文案](images/team-watch-panel-open.png)
![leader 监听设置 · 每任务每小时提醒上限](images/settings-team-watch.png)

## 22. 追加（2026-12-21）：移除 workflow-helper，插件明细展示工具/技能/README

- 彻底移除 `workflow-helper`：删除 `ada_go/plugins/tool/workflow-helper`（含 `WorkflowCard.tsx`）、
  bridge 测试和领域文档；发布脚本去掉 `workflow_list` / `workflow_show` / `workflow_run`
  的强制暴露与 `$rpcAllow` 放行；桌面去掉 `internal/plugins/workflow.go` 的
  `host.workflow.*` 服务、测试、`builtinIDs`、分类、图标与 `openByEvent` 引用。
  `task-helper` 已在拉取的主线提交中移除，无源码与注册残留。
- `CapPlugin` 契约（agent seam `control` → RPC hello → 桌面 `app.CapPlugin`）新增字段：
  `tools`（按工具 registry 的 `source == 插件 id` 归属）、`skills`（清单自带技能的名称与
  描述）、`readme`（插件目录 `README.md` 正文，可选，上限 128 KiB）。
  `hostcaps.Collect` 负责归属与读取，`bot.appCapabilities` 负责桌面映射。
- 能力抽屉的插件详情在原有元数据后增加「工具（N）」「技能（N）」（逐条带说明）与
  「README.md」正文；没有该文件或技能时对应项省略。旧 agent 未报新字段仍走原降级说明。

![插件明细 · 工具、技能与 README.md](images/caps-plugin-detail-tools-skills-readme.png)

## 23. 追加（2026-12-21）：README.md / SKILL.md 支持视图查看与源码查看

- 能力抽屉的插件 README.md 与技能 SKILL.md 正文，默认通过 `markdownView` 渲染成
  Markdown 视图；文档标题右侧用 Onevra 分段 Tabs「视图查看 / 源码查看」切换。源码模式
  原样展示 Markdown 文本（`#`、`##` 等标记保留），切回视图后继续渲染。
- 查看方式按明细 key 存入 `UI.capsDocSource`，同一篇文档返回列表再进入保持上次选择。
  标题、截断提示与 128 KiB 正文上限不变；空正文继续提示「(没有正文)」。
- 测试在 `TestCapsDrawerSkillDetail` 与 `TestCapsDrawerPluginDetailShowsToolsSkillsReadme`
  内覆盖默认视图、切源码、切回视图，并输出视图/源码两组截图。

![README.md 视图查看](images/caps-plugin-detail-tools-skills-readme.png)
![README.md 源码查看](images/caps-plugin-detail-readme-source.png)
![SKILL.md 视图查看](images/caps-skill-detail.png)
![SKILL.md 源码查看](images/caps-skill-detail-source.png)

## 24. 追加（2026-12-21）：PTY 控制台插件与右侧抽屉

- 新增 `ada_go/plugins/ui/pty-console/`（`kind:"ui"`，槽位 `drawer.right`），从左侧插件
  托盘点「PTY 控制台」打开右侧抽屉。抽屉页头改用插件友好名称与终端图标。
- 宿主 `host.terminal.open/write/resize/close` 驱动真实 PTY（Windows ConPTY），默认 cwd
  取当前会话绑定机器人的 `EffectiveWorkspace`（`Resolved`）；切换会话自动跟随工作区。
- 抽屉显示「起始目录」、运行状态、重启/中断 Ctrl+C/清空显示/关闭、文本控制台输出与
  单行命令输入；关闭抽屉/停用插件/退出宿主会结束 shell。输出清理 ANSI 控制序列。
- `terminal_test.go` 用真实 PTY 验证写入回显与切换 cwd；`pty_console_test.go` 走完托盘
  打开、右侧抽屉、默认目录、关闭重开和 `type marker.txt` 读回。

![PTY 控制台 · 默认在当前会话工作区启动](images/pty-console.png)
![PTY 控制台 · 输入命令并读回输出](images/pty-console-output.png)

## 25. 变更（2026-12-21）：PTY 多会话与独立窗口槽位 `window.main`

- `ada_t/plugin.SlotWindowMain = "window.main"` 成为标准独立窗口槽位；`ada_chat` 注册该
  槽位，`ui.NewPluginWindow` 提供只画该插件窗口组件的独立视图，`trayApp.openPluginWindow`
  管理每插件一个原生 `mygo` 窗口（系统标题栏、位置尺寸记忆），主窗口 dispatch 会
  invalidate 已开的窗口。PTY 插件从 `drawer.right` 迁到 `window.main`，不再占主窗口。
- `terminalManager` 改成按整数 id 的多会话表：每次 open 新建，list/snapshot/read/
  write/resize/close/clear 都按 id；新会话仍默认取当前活动会话的 `EffectiveWorkspace`。
  独立窗口左侧是全部会话卡片，可在「终端 #1 / #2」切换、新建会话、关闭当前会话；
  关窗保留会话（重开可回放），停用插件/退出宿主才回收全部 PTY。
- 界面截图：独立窗口单会话 `pty-console.png`，两个并行会话并切到 #1、可看到独立输出的
  `pty-console-sessions.png`，输入 `type marker.txt` 读回 `pty-console-output.png`。

![PTY 独立窗口 · 默认工作区单会话](images/pty-console.png)
![PTY 独立窗口 · 多会话标签](images/pty-console-sessions.png)
![PTY 独立窗口 · 输入命令读回](images/pty-console-output.png)

## 26. 优化（2026-12-21）：子会话头部精简 · PTY 独立窗口首会话

- 子会话抽屉头部只保留「子会话 · <agent>」标题、`用时 …` 与关闭按钮；移除只读徽标、
  模型、步数、工具数、子会话 id 与状态尾注（只读属性仍由底部固定提示和没有输入框
  表达）。`SubagentViewerReadOnly` 按文本顺序断言头部恰好为标题→用时→关闭；截图更新。
- 修复 PTY 独立窗口打开时首帧停在「0 个会话」：`openPluginWindow` 原先把 `open` 事件
  与重绘机会放在窗口登记进 `pluginWins` 之前，事件触发的状态更新虽然完成却不会重画
  新窗口。现在先建窗、登记并显示，再 `Host.Open(owner)` + `Invalidate()`；浏览器式
  窗口首帧与插件装载期 setup 两条路径都能在有效快照后创建首 PTY 会话。
- 截图更新 `subagent-viewer.png`、`subagent-live.png`；PTY 窗口截图仍对应 dev.38 的布局。

![子会话头部只留标题、用时与关闭](images/subagent-viewer.png)

## 27. 变更（2026-12-21）：PTY 独立进程 / host.pty.* / 进程管理

- PTY 会话后端拆到独立 `ada_pty.exe`，与桌面走项目 `control-rpc/wire` 的 stdin/stdout
  RPC；桌面 `terminalClient` 按需启动，`Host.UseTerminalProcess` 启用。对外命名
  `host.pty.*`（进程 ID `pty`），旧 `host.terminal.*` 为兼容别名。
- PTY 窗口界面优化：顶部终端图标与「独立进程 ada_pty · 多会话终端」副标题；会话侧栏
  有标题和 accent 选中卡；起始目录/状态/按钮收进控制卡片，发送用主按钮。
- 新增「进程管理」整页（`process-manager`）：列出宿主、Agent 工作区进程、ada_pty 服务
  及 PTY shell，带 PID/状态/工作区；可二次确认结束受管进程，不扫系统其它进程。

![进程管理整页](images/process-manager.png)
![PTY 独立窗口 · 设计更新](images/pty-console-sessions.png)
