# Onevra UI 改造记录

日期：2026-12-18

设计依据：[Onevra 组件文档](https://oneo-me.github.io/onevra/zh/docs/components)、[Onevra 主题指南](https://oneo-me.github.io/onevra/zh/docs/theming)。依赖固定为 `github.com/oneo-me/onevra/source v0.2026.19`。

这次改造把桌面客户端从「冷灰 + 墨黑主按钮」的 Lobe 基线切换为 **Onevra 的暖白 / 暖炭表面 + 赤陶强调色**，并把宿主里重复实现的按钮、图标按钮、徽章、模态框等原子控件替换为真实的 Onevra 组件。产品信息架构、键盘行为、设置保存与业务状态均保留。

## 1. 设计令牌

唯一入口仍是 [ada_chat/internal/design/design.go](../../ada_chat/internal/design/design.go)。它直接读取 `onevra/source/theme` 的 `LightPalette()` / `DarkPalette()`，再展开成宿主与 lobe-mygo 共用的令牌表；同一帧里的原生 MyGo 控件、Onevra 组件与插件因此看到同一套配色。

| 角色 | 浅色 | 暗色 | 说明 |
| --- | --- | --- | --- |
| Background / 页面底 | `#fcfbf9` | `#211f1c` | 暖白 / 暖炭 |
| Surface / 容器底 | `#fefefd` | `#2b2925` | 面板、卡片、弹窗面 |
| SurfaceHover / 原生悬停 | `#eceae4` | `#36332e` | Onevra 原生控件自己的悬停/按下反馈；宿主自绘区域不再取这组中性灰 |
| SurfacePressed | `#d9d7d2` | `#403c36` | 按下态 |
| 主色淡底 PrimaryBg | `#f7ece6` | `#4a3b31` | 选中态（主侧栏、设置/供应商/机器人导航、日志、模板）、用户气泡、行内代码、新建按钮、锁定任务提示；随所选主色调变化（表中为默认赤陶） |
| 主色薄雾 PrimaryFillQuaternary | 主色 7.5% Alpha，叠在 Surface 上约 `#f9f0ec` | 主色 7.5% Alpha，叠在 Surface 上约 `#3a312a` | 宿主自绘的轻强调内容面板与悬停：工具/思考/上下文展开卡、Markdown 表头、技能预览与自检报告、模板图标、引导步骤条、任务/需求卡、列表行 hover |
| Border | `#deded5` | `#504b43` | 控件、页面、分割线 |
| Text | `#33332f` | `#eeeae2` | 主文字 |
| TextMuted | `#72726a` | `#bdb6aa` | 次级文字、占位符 |
| Accent | `#bd481b` | `#ed986e` | 默认赤陶主色 |
| Accent Hover / Pressed | `#a63f18` / `#8e3614` | `#efa47f` / `#d18661` | 主按钮三态 |
| Accent ink | `#ffffff` | `#291b14` | 主色上的文字/图标 |
| Danger | `#b4444c` | `#e58f95` | 危险、错误 |
| Warning | `#b45309` | `#e6b567` | 提醒、等待、高优先级 |
| Success | `#047857` | `#79bea1` | 成功、完成（浅色在 Onevra 原色相上压深以满足 AA 文字对比度） |

补充约定：

- **主色调**：新增 `terracotta`（赤陶）为默认值，旧偏好里的 `ink` 自动归一到赤陶；`blue / violet / teal / green / amber / rose` 仍可在「设置 → 外观与输入 → 主色调」选择，只替换强调色与主色淡底，中性面、语义色与圆角继续保持 Onevra 风格。
- **宿主自绘背景全部落在主色轴上**：持久选中/强调内容（用户气泡、行内代码、主侧栏与供应商/机器人弹窗导航选中行、模板选中卡、日志选中行、锁定任务提示）用 `PrimaryBg`；轻强调内容卡（工具/思考/上下文展开区、表头、技能预览/自检、团队任务与需求卡、引导步骤条）和宿主自绘 hover 用 `PrimaryFillQuaternary`；需要中性的信息卡回到 `BgContainer` + `BorderSecondary`（团队共享记忆、记忆页、插件卡）。`ada_chat/internal/ui` 生产代码不再直接引用 `FillSecondary` / `FillTertiary` / `FillQuaternary`；Onevra 原生输入控件、下拉、菜单以及整块 `components.Settings` 自己的导航叠层/选中态、输入框与下拉仍由组件主题管理，不强行改色。
- **Info 跟随强调色**：不额外引入蓝色品牌色，进行中、提示、插件 `info` 令牌均取主色，避免暖色界面里出现孤立蓝色（例如待办插件的「进行中」）。
- **几何与字阶**：标准控件圆角 8 DIP、卡片 12 DIP、模态 16 DIP；控件间距以 4 DIP 为节奏；正文 14、辅助文字 12/13。
- **可访问性**：继续保留 `design_test.go` 的 WCAG 对比度断言：浅色三级文字、占位符、错误/警示/成功文字与主按钮各状态 ≥4.5:1，机器人头像身份色保持可读。

## 2. 直接使用的 Onevra 组件

适配层位于 [ada_chat/internal/ui/kit](../../ada_chat/internal/ui/kit)：`kit.go`（按钮/图标按钮/徽章/对话框）、`forms.go`（输入/文本域/下拉）、`feedback.go`（提示/加载）、`menus.go`（菜单）、`text.go`（文本）。它只负责把宿主原有调用描述映射到 Onevra 外观，不隐藏另一套色值；直接使用 Onevra 的地方（Tabs、Sidebar、开关、Toast、AUI 运行时等）不强制绕经适配层。

| 宿主位置 | Onevra 组件 | 效果 |
| --- | --- | --- |
| 全局主操作、次操作、取消/保存；复制回复/重新生成/对话操作 | `components.Button` + `ButtonPrimary / ButtonOutline / ButtonSecondary / ButtonGhost / ButtonLink`；`MenuButton` | 赤陶实心主按钮、暖色描边次按钮；消息操作是 Onevra IconButton，溢出菜单由 Onevra MenuButton 弹出 |
| 主侧栏新建操作（添加机器人 / 切换创建目标） | `components.FloatingButtonGroup` + `FloatingButtonGroupItem`（`FloatingButtonGroupMuted`、`ui.Horizontal`） | 原生横向工具条，经 `FillWidth().Justify(SpaceBetween)` 铺满侧栏内容区（与搜索框同宽 220 DIP）：左侧 `Plus` +「添加机器人」主操作按钮靠左，右侧仅图标的 `ArrowLeftRight` Toggle 靠右，中间弹性留白；共享高亮随指针/键盘焦点弹性移动，按下缩小加深，整组一个 Tab 停靠点，方向键/Home/End/Enter/Space 由组件处理；Toggle.On 时带原生主色淡底 |
| 整页与抽屉返回导航（设置、记忆、项目组汇总、插件列表、插件整页、能力明细） | `kit.BackButton`（宿主按 Onevra 暖色令牌组合的导航胶囊） | 28 DIP 高主色淡底胶囊、同色系描边、Lucide `ArrowLeft` 矢量图标与 600 字重高对比文案；悬停/按下加深，替代各页原先不一致的灰色裸文字箭头或普通描边按钮 |
| 标题栏、面板、列表行、模型操作等图标动作 | `components.IconButton` + `IconButtonPlain / IconButtonCompact` | 统一图标命中区，自带玻璃提示与可访问名称 |
| 对话标题、来源、状态、优先级、团队标记 | `components.Badge` | 中性、Accent、Success、Warning、Danger 五色调，带图标时自动对齐 |
| 重命名、删除确认、审批、模型/供应商/机器人编辑等全部宿主模态；插件 `<Modal>`/`<AlertDialog>` | `components.Dialog` + Onevra `Text / IconButton / Button` | 暖色玻璃面板、细暖边、16 DIP 圆角、柔和阴影、背景/Esc 关闭与出入动画；百分比 Modal 仍按窗口尺寸换算 |
| 全局 Toast | `components.Toasts`（右下） | 替换旧的 ToastHost；`feedback.ShowToast` 调用点继续复用同一 MyGo 通知队列 |
| 全局反馈、工具失败提示、行内加载 | `components.Toasts`、`components.Text`、`components.Spinner` | Toast/玻璃提示/加载辐条均 Onevra；工具失败用 Onevra Text 放进暖色危险淡底卡片，Onevra 没有独立 Alert 盒子 |
| 所有设置/机器人/供应商/团队/记忆/引导/技能输入与聊天输入、记忆检索、侧栏搜索 | `components.TextBox`（单行、Multiline、LeadingIcon） | 包含原 `field.Input`、`field.TextArea`、`field.SearchBar`；聊天的 Borderless 形态仅覆盖透明背景/边框，编辑、输入法、粘贴与校验绑定仍走原基元 |
| 供应商类型、模型、思考等级、权限、项目组、leader、隔离模式、记忆范围等全部下拉 | `components.Select` + `SelectParts.Item / Popup` | 暖色玻璃弹层、图标前缀、当前项勾选；保留字符串选项、占位符、禁用与中文标签 |
| 设置开关、团队共享插件开关 | `components.Switch` | 赤陶轨道 + 发光滑块；按住/拖动的玻璃透镜效果由 Onevra 原生提供 |
| 全部页签 | `components.Tabs` / `TabsWithLeading`（`TabsUnderline`、`TabsSegmented`） | 设置「深浅色」用滚动的分段胶囊；能力分类（工具/技能/插件）、供应商详情（供应商信息/模型列表）、团队汇总（概览/共享记忆/任务/需求/问题）统一为 Onevra 下划线页签，图标走 Leading 插槽并继承选中文字色 |
| 常规设置整页 | `components.Settings` + `SettingsState / SettingsCategory / SettingsGroup / SettingsItem / SettingsOptions` | 直接采用官方「分类—分组—条目」设置面板：左栏原生标题/搜索/常用与高级分组，右栏当前分类标题与可滚动条目；支持按标题/说明/关键词跨分类搜索、`Stacked` 宽控件与 `Narrow` 分类选择器。设置打开时独占标题栏以下整版、隐藏对话侧栏，不绘制取消/保存/右栏 X；标题栏（header）左侧由宿主提供跟随主色调的胶囊按钮「返回对话」（矢量返回箭头 + 文案），点击后统一校验并应用全部配置再返回 |
| 供应商、机器人弹窗左侧导航 | `components.Sidebar / SidebarSection / SidebarItem / SidebarItemWithContent` | 保留 Onevra 导航结构与主色图标；宿主覆写选中项为 `PrimaryBg` 主色淡底，与主侧栏一致；供应商保留副标题与星标 |
| 首次引导步骤 | `components.Stepper` | 完成步赤陶实心勾选、当前步强调环、连接线动画；原可读进度文案保留 |
| 对话复制、标题/表单说明、插件状态等文本；图标 | `components.Text`、`components.Icon` | 原 `display.Text` 的语义颜色、字号、行数映射到 Onevra Text；Onevra 没有流光动画，仅「生成中/正在重试」的 Shiny 特例保留旧实现 |
| 机器人/会话/技能/页面标记、提示、右键菜单、会话操作菜单 | `components.Tooltip`、`components.ContextMenu`、`components.MenuButton` | 旧 `overlay.Tooltip/ContextMenu/DropdownMenu` 不再直接绘制；统一暖色玻璃浮层、键盘导航与点击外部关闭 |

宿主侧所有可见控件都已改由 Onevra 组件绘制。保留的 Lobe 引用只剩三类：兼容适配层的参数类型（`action.ButtonProps`、`field.InputProps`、`overlay.MenuItem` 等，不再直接渲染）、表单校验/布局/动画辅助（`form.Form/Group/View/Field`、`layout.Block/Divider/DraggablePanel`、`motion.Drawer`），以及 Onevra 没有对应组件的 Markdown/Mermaid/代码高亮（Markdown 外层已是本地安全渲染器，颜色仍取 Onevra 令牌）。`feedback.ShowToast` 只是向 MyGo 通知队列入队，实际画面由 `components.Toasts` 绘制。

页签已全部统一为 Onevra Tabs：桌面宿主中不再有 Lobe `nav.Tabs` 或原生 `ui.Tabs` / `ui.Segmented`；`ada_t` 的 `.aui` 运行时也改为由 `components.Tabs` 绘制，模板里的 `<Tabs>` 对应 `TabsUnderline`，`<Segmented>` 对应 `TabsSegmented`，仍绑定原来的 `a-model` 并回传 `change` 事件。

### 2.1 AUI 插件运行时（`ada_t`）

插件页面此前大部分是 MyGo 原生控件套主题；本次一并切换到真实 Onevra 组件，宿主所有 `.aui` 插件页（MCP、定时任务、任务卡、提问表单、用量卡、消息总线等）随包生效：

| AUI 标签 | 迁移前 | 现状 |
| --- | --- | --- |
| `Text` / `Icon` | `ui.Text` / `ui.Icon` | `components.Text` / `components.Icon`，保留字号、字重、颜色与布局覆盖 |
| `Button` / `PrimaryButton` | `ui.Button` / `ui.PrimaryButton` | `components.Button(ButtonOutline / ButtonPrimary)`，保留 `click` 事件 |
| `TextInput` | `ui.TextInput` | `components.TextBox`（单行），保留 `a-model`、`submit`、焦点与布局 |
| `NumberInput` / `Stepper`（数值） | `ui.NumberInput` / `ui.Stepper` | `components.NumberInput`（支持拖动与步进，替代两种旧数值编辑控件） |
| `Switch` / `Checkbox` | `ui.Switch` / `ui.Checkbox` | `components.Switch` / `components.Checkbox` |
| `Progress` / `Slider` / `Rating` | 原生同名控件 | `components.Progress` / `components.Slider` / `components.Rating` |
| `Tabs` / `Segmented` | `ui.Tabs` / `ui.Segmented` | `components.Tabs(TabsUnderline / TabsSegmented)` |
| `Popover` | `overlay.Popover` | `components.Popover`；AUI 负责在锚点点击时翻转 open，Onevra 负责外部点击/Esc 关闭 |
| `Modal` / `AlertDialog` | `ui.Modal` / `ui.AlertDialog` | `components.Dialog`；`AlertDialog` 保留任意按钮下标、`action` 与 `dismiss` 事件；Modal 的百分比宽高按窗口换算，避免被 20 DIP 视口边距二次缩小 |
| `Segmented` 的 `change`、数值/评分的 `input/change` | MyGo 原生 `Changed()` | Onevra 控件 `Changed()`，`a-model` 与事件载荷格式保持 |

`ada_t/backend/lobe` 兼容后端的 `Text` / `Button` 映射也已改为 Onevra Text/Button；`WithoutLobeComponents` 回退的 `mygoui` 同样使用 Onevra。

仍未切换的 `ada_t` 项都是 Onevra 没有一一对应视觉实现的布局/集合基元：`Split`（MyGo 原生可拖拽分栏）、`Scroll`（原生滚动容器；Onevra ScrollView 只是它的薄封装）、`Table`（AUI 使用 MyGo `ui.TableColumn` 虚拟行与 `ListState`，Onevra Table 要求 `TableState` + 声明式 `TableRow`，需单独适配状态与选择事件）。这些不属于按钮/输入/选择器，保留当前实现不阻塞现有插件。

## 3. 页面与视觉变化

- **窗口与标题栏**：暖白/暖炭窗口底色；Windows 自绘按钮改为圆角工具条面，关闭悬停仍是红色但只染按钮本身；标题「本地」改为 Onevra 中性徽章。
- **主侧栏与会话区**：选中的机器人、团队与会话行使用跟随主色调的淡底圆角行；不选中的行、折叠箭头、用户区、插件入口及菜单行 hover 统一用 `PrimaryFillQuaternary`，不再在暖白侧栏里压出中性灰。项目组图标章用主色 14% 淡底 + 主色线形图标；机器人图标选择器未选项用薄雾淡底、选中项用 `PrimaryBg`、悬停用 `PrimaryBgHover`。头像身份色保留并继续适配明暗；去掉旧主色竖条与高饱和填充；用户、插件、设置导航图标统一主色。移除「导入机器人」「导入项目组」入口，也移除了侧栏顶部的「机器人」标题。顶部品牌行改为 `AppLogo()`（由 `icon.go` 的 `sync.Once` 解码嵌入的 256px 窗口图标 PNG 并跨帧复用）的 28×28 DIP 圆角 Logo + 15 DIP / 700 字重「A哒」；标题栏原有「A哒 · 本地」不变。「全部收起」不再是页头控件：它跟随最下面的可见分组标题，只有「项目组」时在该标题右侧，出现「未分组」时移到「未分组」标题右侧，始终只有一个 24 DIP `ListCollapse` 图标按钮，保留 tooltip 与无障碍名称「全部收起」以及折叠全部组员、机器人会话与归档分组的行为；搜索时列表为扁平结果，不绘制分组标题和全局收起。新建操作在品牌行下方、搜索框上方独占一行，使用 **Onevra `components.FloatingButtonGroup`** 的横向占满方案：`FloatingButtonGroupMuted` + `ui.Horizontal`，随后 `FillWidth().Justify(mui.SpaceBetween)`，托盘与搜索框同 X 同宽（默认 220 DIP），保留组件原生透明文字色叠层、细边、圆角、材质与动画。左侧主操作 `{ID:"create", Icon: lucide.Plus, ReserveLabels: {"添加机器人","新建项目组"}}` 默认显示「+ 添加机器人」（约 112 DIP 宽），贴托盘左端，点击打开机器人表单；右侧切换项 `{ID:"switch", Icon: lucide.ArrowLeftRight, IconOnly:true, Toggle:true, On: createTeamMode}` 是约 32 DIP 见方的图标按钮，贴托盘右端，中间保留弹性空白；默认 tooltip/无障碍名称为「切换为新建项目组」，点击只切换目标。切换后主操作原地变为「+ 新建项目组」且位置宽度稳定（稳定 ID + ReserveLabels 让组件做内容过渡），点击直接打开项目组表单；切换项变为「切换为添加机器人」并以 `Toggle.On` 的主色淡底标示项目组模式。两项共享组件原生的弹性高亮，随指针或键盘焦点移动、按下轻微缩小加深；整个托盘是一个 Tab 停靠点，方向键在两项间循环、Home/End 到两端、Enter/Space 激活。
- **对话工作区**：主卡片暖白表面与细边；空态改为赤陶淡底圆角图标章 + 更大标题；用户消息气泡与 Markdown 行内代码统一使用 `PrimaryBg`，工具卡、思考/上下文展开面板用 `PrimaryFillQuaternary`，Markdown 表头也改为薄雾主色底。过程行、工具行、复制按钮 hover 同为薄雾主色，滚动条与标签继承暖色令牌。输入卡改为暖色玻璃面、16 DIP 圆角、清晰暖灰描边与双层柔和阴影，正文四周留 12 DIP、15/1.55 字阶，聚焦时卡片描边点亮为赤陶；底部只保留添加图片/上下文等上下文动作与发送区，不再显示「本机运行」标签。
- **生成中排队操作**：生成中且输入框为空时，右下角仍是主色实心「停止生成」方钮。输入文字或图片后出现两枚 34 DIP 圆钮：左侧中性描边「停止生成」（悬停转主色淡底），右侧主色实心「加入排队」（Lucide `ListPlus`，`PrimaryHover` / `PrimaryActive` 反馈）。点击加入排队与按 Enter（开启 Enter 发送时）/ `Cmd/Ctrl+Enter` 共用 `submitDraft`：以编辑器 `k.Text()` 为准提交 `App.Send`，忙时进入当前会话 `Queue`，立即清空草稿与编辑器并在输入框上方显示「待发送 N 条」；成功后排队按钮隐藏、停止键恢复。纯图片在生成中仍不可排队。底部提示在生成中无草稿时为「生成中 · … 排队」，有草稿时精简为「… 加入排队」，给两枚按钮留足窄屏空间。
- **常规设置（Onevra Settings，独占整版）**：不再自己拼左栏/页头/form.Group，整块由 `components.Settings` 绘制。打开设置后隐藏对话侧栏（会话、新建按钮、搜索框），也不套 `pageFrame` 外边距、圆角卡片或独立返回条，暖白/暖炭 Surface 与原生左栏从 36 DIP 标题栏下方直接铺到窗口四边。设置期间标题栏（header）左侧、品牌之前由宿主绘制唯一的「返回对话」按钮：它使用共享的 `kit.BackButton`，是 28 DIP 高的主色淡底胶囊（`PrimaryBg` + `PrimaryBorder`、8 DIP 圆角），左侧使用 Lucide `ArrowLeft` 矢量图标并着主色，文案用高对比 `tk.Text` 600 字重；悬停切换 `PrimaryBgHover` / `PrimaryBorderHover`，按下时箭头转 `PrimaryActive`，并随所选主色调整体变化，不再是无按钮面的裸文字。无障碍名称精简为「返回对话」。侧栏开关与重复的设置齿轮暂时收起，退出后恢复，不改变原侧栏开合状态和活动会话。保留全部原有分类：个人资料、Agent、机器人、环境、外观与输入、技能自检、leader 监听、可选插件设置、其他。每个字段是独立 `SettingsItem`（稳定 ID、标题、常驻说明、搜索关键词）；名称、路径、主色调色板、环境编辑器等宽控件 `Stacked`，开关与数值框保持右侧对齐。右栏页头只随分类显示标题，不传 `HeaderActions` / `Close`，因此没有取消、保存或右栏 X。搜索按条目跨分类返回结果并保留完整左栏，无结果显示空态；Esc 有词先清词。所有改动仍先进入 `form.Form` 草稿，只有点标题栏「返回对话」时才统一校验并应用全部配置（包含非当前分类里的草稿）；成功后落盘、重载监听/自检循环，回到原活动会话并恢复对话侧栏与普通标题栏，校验失败则留在设置页并切到出错字段所在分类（同时清空搜索）。无搜索词时按 Esc 与「返回对话」共用同一应用入口，不再提供会丢弃草稿的取消/关闭按钮。设置页独占整版后 `Narrow` 直接按整窗宽度判断：小于 620 DIP 时传 `Narrow: true`，左栏换成「设置分类」下拉并堆叠行，标题栏仍保留返回入口。记忆、团队、供应商等其它整页仍保留主侧栏。
- **全局导航、头像与细节一致性（整体评审后的优化）**：把设置页验证过的返回按钮提炼为 [kit.BackButton](../../ada_chat/internal/ui/kit/nav.go)，记忆页、项目组汇总、插件列表、插件整页与能力抽屉明细全部换用同一枚主色导航胶囊。原先记忆/团队/插件页右侧是灰色裸文字箭头，能力明细是普通描边按钮且带 Unicode 箭头；现在统一为矢量箭头 + 高对比文案、同样的 28 DIP 高度与悬停/按下反馈，并移除宿主所有以 `←`/`×` 字符充当图标的按钮。插件右侧抽屉的宿主关闭键改为 Onevra 紧凑图标按钮 + Lucide `X`，可访问名称「关闭插件抽屉」。对话中未绑定机器人或只读查看时的占位头像改为与真实机器人头像同一几何的主色 14% 淡底圆角图标块，不再是一枚灰色线稿机器人；真实机器人的身份色与图标不受影响。常显的侧栏「搜索对话」与 `Ctrl/⌘+K` 真正联动：快捷键在侧栏收起时先展开侧栏，再把键盘焦点交给搜索框，可直接输入；聚焦时 Esc 清空关键词但保留搜索框。
- **设置与供应商**：供应商与机器人弹窗继续使用 Onevra Sidebar；机器人弹窗与供应商左栏选中项由宿主覆写为 `PrimaryBg`，未选中的模型行 hover 为薄雾主色。输入框、下拉等原生控件自身表面保持 Onevra 中性材质，不把控件填充误当选中底色。供应商左栏略加宽，副标题使用紧凑类型名（OpenAI / Replay），避免截断。
- **供应商添加 / 修改弹窗（即时生效）**：供应商详情页的「供应商信息」为只读摘要：名称、带主色图标的类型、可换行的 Endpoint（留空显示「使用官方端点」）、API Key 状态（仅显示「已设置（隐藏显示）」或未设置时的环境变量提示），默认供应商切换与删除入口留在摘要下方。页头右侧「修改供应商」和左栏 `+` 打开同一个 600 DIP 宽的 Onevra Dialog；修改自动带出现有值，API Key 默认掩码并可点眼睛临时显示。弹窗内沿用设置页的 `settingsFieldRowSized` 字段行、Onevra TextBox/Select 与底部「取消编辑 / 确认添加」或「取消编辑 / 确认修改」动作。确认时先校验名称、类型与 http(s) Endpoint；失败留在弹窗内报错且不改 Prefs，成功后立即更新 `App.Prefs`、调用 `SavePrefs` 落盘并显示 Toast，不再需要页头「取消 / 保存」，供应商页头只保留标题。新增不生成占位项，确认后选中新供应商、设为当前并清空搜索；修改保留 ID、模型列表与当前模型选择。页内其它操作同样即时落盘：设为当前供应商、点击模型行或星标切换当前模型、删除模型、添加/编辑模型（确认后立即写入并同步思考级别标签）、删除供应商；最后一个供应商不可删除。所有变更经 `updateProviders` 快照，整份配置校验失败时回滚候选列表与界面状态；弹窗的「取消编辑」仅放弃本次输入。供应商分栏的整高分格线从页头分隔线延伸到底部：左栏 220 DIP 只设上下 12 DIP，搜索行/空态/底部计数自己加横向 12 DIP，列表沿用 Onevra `components.Sidebar` 内置的横向 12 DIP，避免双重缩进；选中项底色因此与搜索框左缘及含 `+` 的搜索行右缘对齐。右栏列内边距为上 12、左右 16、下 12 DIP，标题和「修改供应商」与左栏搜索行同高起始。
- **首次引导**：由普通表单卡改为带赤陶品牌标记、暖色阴影的向导卡，并加入真正的 Onevra Stepper；Stepper 容器底由中性 `FillQuaternary` 改为 `PrimaryFillQuaternary`，全部字段说明与校验规则不变。
- **插件抽屉 / 插件列表**：抽屉插件图标统一主色 14% 淡底，宿主自绘的插件格/列表 hover 改为薄雾主色；列表卡片保持暖白表面 + 细边，聚焦行是赤陶淡底与强调色描边。
- **记忆、团队汇总、任务与日志**：记忆记录与团队共享记忆统一为描边暖白卡片（不再是大块灰底）；团队任务/需求卡使用薄雾主色底与描边；托管任务只读提示条用 `PrimaryBg`；能力抽屉参数卡、技能预览、技能自检报告用薄雾主色底；运行日志选中行用 `PrimaryBg`。角色/项目组模板选中卡为 `PrimaryBg` + 主色描边，未选中 hover 为薄雾主色。
- **插件卡片与插件页**：宿主 `FlatTokens` 随新主题下发暖色背景/面板/文字/边框/圆角与赤陶 accent；`TodoCard.aui` 的完成色/进行中色与中性 fallback 一并换成 Onevra 语义令牌。AUI 运行时的按钮、TextBox、Progress、Modal 等已是真实 Onevra 控件，MCP/定时任务等插件整页内的输入框与按钮与宿主表单风格一致。

## 4. 视觉对照

### 工作区

| 浅色 | 暗色 |
| --- | --- |
| ![浅色工作区](images/onevra-light-workspace.png) | ![暗色工作区](images/onevra-dark-workspace.png) |

### 整体评审后的统一细节

| 无绑定机器人：主色淡底占位头像 | 能力明细：共享返回胶囊与矢量图标 |
| --- | --- |
| ![无绑定机器人的占位头像](images/onevra-chat-fallback.png) | ![能力明细返回胶囊](images/onevra-caps-detail.png) |

记忆、项目组汇总、插件列表、MCP 等整页的返回入口也已在下方对应截图中统一为主色导航胶囊。

### 设置

| 浅色 | 暗色 |
| --- | --- |
| ![浅色设置](images/onevra-light-settings.png) | ![暗色设置](images/onevra-dark-settings.png) |

| 按条目搜索（整页 / 跨分类结果 / 保留导航 / 无保存关闭按钮） | 窄屏 560 DIP（整页 / `Narrow` 分类选择器 / 标题栏保留返回） |
| --- | --- |
| ![设置搜索](images/onevra-settings-search.png) | ![窄屏设置](images/onevra-settings-narrow.png) |

| 技能自检（开关 / 数值 / 自检状态） | 环境（自动检测 / 可编辑命令路径） |
| --- | --- |
| ![技能自检设置](images/onevra-settings-skill-audit.png) | ![环境设置](images/onevra-settings-env.png) |

### 引导与弹窗

| 首次引导（Onevra Stepper） | 机器人编辑弹窗（Onevra Dialog / Button） |
| --- | --- |
| ![引导确认页](images/onevra-onboarding-confirm.png) | ![机器人弹窗](images/onevra-bot-dialog.png) |

### 供应商、插件与任务

| 供应商信息（只读摘要） | 模型列表（添加/编辑模型仍为弹窗） |
| --- | --- |
| ![供应商信息](images/onevra-provider-info.png) | ![模型列表](images/onevra-provider-models.png) |

| 修改供应商弹窗 | 添加供应商弹窗 |
| --- | --- |
| ![修改供应商弹窗](images/onevra-provider-inputs.png) | ![添加供应商弹窗](images/onevra-provider-add.png) |

| 插件抽屉 | 插件列表 |
| --- | --- |
| ![插件抽屉](images/onevra-plugin-tray.png) | ![插件列表](images/onevra-plugin-list.png) |

| 任务板弹窗 |  |
| --- | --- |
| ![任务板](images/onevra-task-board.png) |  |

### 其他整页

| 记忆 | 团队汇总 |
| --- | --- |
| ![记忆](images/onevra-memory.png) | ![团队汇总](images/onevra-team-overview.png) |

### 控件切换复核（表单 / 下拉 / 插件运行时）

| 修改供应商弹窗（Onevra Dialog / TextBox / Select / Button） | 权限下拉（Onevra Select 玻璃浮层） |
| --- | --- |
| ![供应商表单](images/onevra-provider-inputs.png) | ![下拉选择](images/onevra-select-popup.png) |

| 首次引导输入（Onevra TextBox） | MCP 插件整页（AUI → Onevra 运行时） |
| --- | --- |
| ![引导输入](images/onevra-onboarding.png) | ![MCP 插件运行时](images/onevra-mcp-runtime.png) |

### 侧栏新建入口与输入区

| 侧栏新建：Onevra FloatingButtonGroup（Muted · Horizontal 横向占满） | 指针悬停「+ 添加机器人」：组件共享高亮 |
| --- | --- |
| ![侧栏新建工具条与输入区](images/onevra-composer.png) | ![FloatingButtonGroup 悬停高亮](images/onevra-sidebar-create.png) |

| 同时有项目组与未分组：收起位于「未分组」右侧 | 切换目标：「+ 新建项目组」与 Toggle.On 主色淡底 |
| --- | --- |
| ![下移到未分组右侧的全部收起](images/onevra-sidebar-collapse.png) | ![切换到新建项目组目标](images/onevra-sidebar-switch-team.png) |

### 生成中排队（点击按钮或快捷键加入待发送）

| 生成中已输入：独立「停止生成」+ 主色「加入排队」 | 加入排队后：草稿清空，本轮结束后自动发送 |
| --- | --- |
| ![生成中已输入](images/onevra-composer-busy.png) | ![已加入排队](images/onevra-composer-queued.png) |

截图来自 MyGo `ui.Tester` 无头渲染的最终帧，未手工修图。浅色/暗色核心截图由 `TestOnevraWorkspaceLightAndDark` 在颜色过渡播完后捕获；其余由现有 UI 测试在对应业务状态下捕获。

## 5. 验证

```powershell
cd ada_chat
gofmt -l internal/design internal/ui internal/app internal/plugins
go vet ./internal/design ./internal/ui/... ./internal/plugins ./internal/app
go test ./... -count=1

cd ../ada_t
go vet ./backend/mygoui ./backend/lobe
go test ./... -count=1

cd ../ada_go
go test ./platform/plugin ./platform/install -count=1
```

- `ada_chat` 全部包通过：`cmd/ada_chat`、`internal/app`、`internal/bot`、`internal/bus`、`internal/design`、`internal/plugins`、`internal/rpcclient`、`internal/ui`、`internal/ui/kit`。
- 新增/扩展的回归断言：
  - `TestOnevraIsTheDefaultAppearance`：默认赤陶、旧 `ink` 迁移、明暗结构色逐项等于 Onevra 调色板、原生主题强调色/背景/圆角同步、插件扁平令牌与 Info 跟随主色；
  - `kit_test.go`：真实 Onevra 主按钮像素色与点击、Badge、Dialog 确认/取消契约；
  - `TestOnevraWorkspaceLightAndDark`：浅/暗工作区与暗色设置页最终帧及背景像素；断言侧栏选中行、用户气泡/行内代码在明暗两种模式下都实际绘制为 `PrimaryBg`，并刷新对照截图；
  - `TestMarkdownInlineCodeUsesAccentSurface`：行内代码主题取 `PrimaryBg`，不得回退到中性灰 `FillSecondary`；
  - `TestHostBackgroundsStayOnAccentAxis`：AST 扫描 `ada_chat/internal/ui` 全部生产 Go 源码，禁止宿主自绘代码直接使用 `FillSecondary` / `FillTertiary` / `FillQuaternary` / `SurfaceHover` / `SurfacePressed`，防止以后再漏掉灰底；
  - `TestSettingsLayout` / `TestSettingsSearch` / `TestSettingsNarrowUsesCategorySelector`：整页布局、标题栏（header）内「返回对话」位于「设置」标题上方且页面无独立返回条、官方 Settings 的分组导航、按条目跨分类搜索且保留导航、560 DIP 窄屏仍可切换分类与返回；`TestGeneralSettingsIsPage` 校验打开后隐藏对话侧栏与标题栏重复入口，设置页内无取消/保存/关闭设置按钮，返回前不提前应用、点击返回后跨分类草稿全部生效并恢复原会话、侧栏与标题栏开关；`TestSettingsEscapeAppliesAll` 校验 Esc 的无词路径同样应用并退出；`TestLeftPanesUsePageBackground` 与 `TestOnevraWorkspaceLightAndDark` 校验整页铺满到窗口边缘、原生 Settings 导航 3.5% 叠层与右侧容器底直接位于标题栏下方；
  - 整体评审回归：`TestShortcutSearchFocusesAndEscapeClears` 校验常显搜索框默认可见、`Ctrl/⌘+K` 直接聚焦、输入后 Esc 清词但保留输入框、手动收起侧栏后快捷键先展开再聚焦；`TestDrawerSlotOpensAndCloses` 改点可访问名称「关闭插件抽屉」；记忆、项目组汇总、插件列表、插件占位页、MCP、定时任务与能力明细的返回测试统一查找「返回对话」/「返回能力列表」；无绑定机器人占位头像随 `TestStreamingMessageShowsLoading` 的聊天气泡快照一并复核；
  - 侧栏品牌、新建工具条与收起位置回归：`TestSidebarCreateGroupUsesFloatingToolbar` 验证顶部不再有文本「机器人」，存在 28 DIP 的「A哒 Logo」以及侧栏品牌名「A哒」，品牌行在工具条上方；角色 toolbar「新建操作」内主操作是普通按钮「添加机器人」，切换项是仅图标的原生 Toggle「切换为新建项目组」；主操作宽 ≥100 DIP、切换项为不宽于主操作的方形按钮，两者同高同行不重叠；工具条与搜索框同 X 同宽（220 DIP），主操作中心位于托盘左半、切换项中心位于右半，间距大于 8 DIP；搜索框在工具条下方，「全部收起」已移到搜索框下方、与「项目组」标题同一行并位于其右侧。默认不显示「新建项目组」主操作；点击切换项后不出现 dialog，主操作变为「新建项目组」且边界与切换前完全一致，切换项更名为「切换为添加机器人」；随后点击主操作打开含「软件交付组」的项目组表单。`TestSidebarCreateSwitchKeepsBotMode` 验证默认直接点「添加机器人」打开含「角色模板」的机器人表单。`TestSidebarAllCollapsedOnOpenAndButton` 验证同时存在项目组与组外机器人时只有一个「全部收起」，它位于「未分组」标题右侧并垂直居中，点击后仍收起全部组员、会话与归档。`TestAppIcon` 验证 `AppLogo()` 解码得到 256×256 且跨帧复用；`TestBotContextMenuRemove` 改用侧栏按钮角色验证撤销后机器人行回来；浅色赤陶、暗色、紫罗兰暗色均检查了 Logo、横向铺满托盘与 Toggle.On 主色淡底；
  - 排队交互回归：`TestComposerQueuesTypedMessageWithShortcut` 走真实输入框焦点：生成中输入「测试」后不插入 Frame 立刻按 Cmd/Ctrl+Enter，断言 Queue 收到完整文本、绑定草稿与编辑器均清空、输入框上方出现「待发送 1 条」；`TestComposerQueuesWithButtonWhileBusy` 输入并渲染后断言同时存在「加入排队」与「停止生成」，点击「加入排队」立即入队、清空草稿、显示待发送面板并隐藏排队键；原有 `TestComposerShowsQueue`、`TestQueueDoesNotSqueezeComposer` 与 `internal/app` 的忙时排队、本轮结束自动出队、停止清空队列继续通过；
  - 供应商弹窗回归：`TestProviderManagerLayout` 验证页头没有取消/保存按钮、点击 `+` 仅打开空白「添加供应商」弹窗、不再预生成「供应商 2」；空名称在弹窗内提示「供应商名称不能为空」；填写名称与 Endpoint 并点「确认添加」后立即写入两个供应商并切换当前供应商，模型弹窗说明保存后即时生效。`TestProviderEditorModal` 验证详情页无内嵌可编辑名称/Endpoint/API Key 输入框、只读摘要正确显示 Endpoint 与 API Key 状态；修改弹窗带出现有值；Esc 只关闭弹窗；非法 Endpoint 保持弹窗并显示 http(s) 提示且 Prefs 未变；修正后点「确认修改」立即落盘名称/Endpoint，供应商 ID、API Key、两个模型与当前模型 `deepseek-chat` 全部保留。新增 `TestProviderMutationsPersistImmediately` 覆盖设为当前供应商、点击模型行切换当前模型、确认删除当前模型并回退、确认新增模型立即进入 Prefs 与列表、删除当前供应商并回退到剩余项、拒绝删除最后一个供应商。`TestProviderPageSpacing` 守住左栏搜索框与供应商项同左缘、搜索行（含 `+`）与选中项底色同右缘、右栏详情与搜索行同高起始；`TestModelEditorModal` 与 `TestProviderSearch` 继续通过；
  - 设置/供应商搜索 Esc 清空、Onevra 导航切换、开关/分段保存、全部模态表单与已有 100+ 交互用例继续通过。
- `ada_go` 插件与安装包测试通过；插件主题测试改为读取宿主实际下发的 Onevra 令牌，不再写死旧 `#ffffff / #1a1a1a`。
- `ada_t` 全部包通过；AUI `Popup/Modal/AlertDialog/Tabs` 的开合、键盘、事件与百分比尺寸用例继续通过。`AskForm` 遮罩取消用例等待 Onevra Dialog 的 180ms 淡入结束后点击；`Modal` 70% 尺寸用例扣除 Onevra 1 DIP 描边后断言红色填充区为 628×488（面板外沿仍是窗口 70%）。
- 本次视觉核对范围为无头渲染帧与像素/交互断言；没有在真实桌面上进行人工鼠标键盘走查，Onevra 的 Windows 玻璃材质在具体 DWM 环境中的最终合成效果仍建议在发布前人工确认。

## 6. 稳定性修复：完成态 Markdown 空指针

打包后的开发快照在真实会话收尾时曾触发：

```text
github.com/lobehub/lobe-mygo/pkg/markdown.Markdown
  .../pkg/markdown/markdown.go:159
ada_chat/internal/ui.markdownView
  .../ada_chat/internal/ui/mermaid.go:101
ada_chat/internal/ui.(*UI).finalText
```

根因路径是上游 `lobe-mygo` 的 Markdown 包装器把含 `Theme` 指针的 `mmd.Options` 缓存在 `ui.Local` 私有状态里；真实会话从流式 `messageBody` 切换到 `processSummary + finalText` 时，出现缓存标记已置位但 `o.Theme` 仍为 nil，随后读取 `o.Theme.FontSize` 崩溃。该问题只在完成态的真实会话组合中出现，普通 Markdown 单测和无状态首帧不敏感。

修复位于 [ada_chat/internal/ui/markdown_render.go](../../ada_chat/internal/ui/markdown_render.go)：

- 聊天正文、思考过程、上下文详情与工具结果全部改走本地 `renderMarkdown`，不再调用上游 `markdown.Markdown`；
- 保留 Lobe 的 Chat/Default 字阶、代码块 Snippet/Highlighter、流式 Reveal 与 Onevra 主题令牌；
- 每帧构造独立的 `mmd.Options`（含非空 `Theme`）并交给 MyGo 官方 `ui/markdown.View` / `Stream`，不跨帧解引用可能为空的主题缓存；
- 新增 `markdown_regression_test.go`，覆盖「两段 PartContext → BotDelta 增量 → BotTurnDone → 折叠/展开过程」的真实生命周期，并保留 Mermaid、思考流式、工具卡与视觉基线测试。

修复后已重新执行 `mygo dev -background`，在本机真实窗口打开原崩溃会话（注入「工具索引」「当前时间」后完成的回答），Markdown 标题、粗体与列表正常渲染，进程稳定无 panic；验证后停止了诊断实例并清理了它留下的实例锁。
