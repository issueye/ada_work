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
| SurfaceHover / 柔和选中 | `#eceae4` | `#36332e` | 侧栏选中、悬停反馈 |
| SurfacePressed | `#d9d7d2` | `#403c36` | 按下态 |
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

- **主色调**：新增 `terracotta`（赤陶）为默认值，旧偏好里的 `ink` 自动归一到赤陶；`blue / violet / teal / green / amber / rose` 仍可在「设置 → 外观与输入 → 主色调」选择，只替换强调色，中性面、语义色与圆角继续保持 Onevra 风格。
- **Info 跟随强调色**：不额外引入蓝色品牌色，进行中、提示、插件 `info` 令牌均取主色，避免暖色界面里出现孤立蓝色（例如待办插件的「进行中」）。
- **几何与字阶**：标准控件圆角 8 DIP、卡片 12 DIP、模态 16 DIP；控件间距以 4 DIP 为节奏；正文 14、辅助文字 12/13。
- **可访问性**：继续保留 `design_test.go` 的 WCAG 对比度断言：浅色三级文字、占位符、错误/警示/成功文字与主按钮各状态 ≥4.5:1，机器人头像身份色保持可读。

## 2. 直接使用的 Onevra 组件

适配层位于 [ada_chat/internal/ui/kit/kit.go](../../ada_chat/internal/ui/kit/kit.go)，只负责把宿主原有调用描述映射到 Onevra 外观，不隐藏另一套色值。

| 宿主位置 | Onevra 组件 | 效果 |
| --- | --- | --- |
| 全局主操作、次操作、返回/取消/保存 | `components.Button` + `ButtonPrimary / ButtonOutline / ButtonSecondary / ButtonGhost / ButtonLink` | 赤陶实心主按钮；暖色描边次按钮；紧凑按钮仍保留统一圆角与字重 |
| 标题栏、面板、列表行、模型操作等图标动作 | `components.IconButton` + `IconButtonPlain / IconButtonCompact` | 统一图标命中区，自带玻璃提示与可访问名称 |
| 对话标题、来源、状态、优先级、团队标记 | `components.Badge` | 中性、Accent、Success、Warning、Danger 五色调，带图标时自动对齐 |
| 重命名、删除确认、审批、模型/供应商编辑等全部模态 | `components.Dialog` + Onevra `Text / IconButton / Button` | 暖色玻璃面板、细暖边、16 DIP 圆角、柔和阴影、背景/Esc 关闭与出入动画 |
| 全局 Toast | `components.Toasts`（右下） | 替换旧的 ToastHost；`feedback.ShowToast` 调用点继续复用同一 MyGo 通知队列 |
| 设置开关、团队共享插件开关 | `components.Switch` | 赤陶轨道 + 发光滑块；按住/拖动的玻璃透镜效果由 Onevra 原生提供 |
| 「搜索设置」「搜索供应商」 | `components.TextBox` + `LeadingIcon` | 暖色输入面、清晰占位符、前缀图标；Esc 清空筛选的交互保持 |
| 深浅色三态 | `components.Tabs` + `TabsSegmented` | 圆角轨道与浮起的选中片段 |
| 设置、供应商、机器人弹窗左侧导航 | `components.Sidebar / SidebarSection / SidebarItem / SidebarItemWithContent` | 选中项为柔和暖灰底 + 赤陶图标，不再整块高饱和填充；供应商保留副标题与星标 |
| 首次引导步骤 | `components.Stepper` | 完成步赤陶实心勾选、当前步强调环、连接线动画；原可读进度文案保留 |

宿主中复杂的表单字段、右键菜单、Markdown/Mermaid、代码块、命令与输入法行为仍由既有 MyGo / lobe 部件承载，但外观已经由上面的 Onevra 令牌驱动，而非保留旧冷色主题。

## 3. 页面与视觉变化

- **窗口与标题栏**：暖白/暖炭窗口底色；Windows 自绘按钮改为圆角工具条面，关闭悬停仍是红色但只染按钮本身；标题「本地」改为 Onevra 中性徽章。
- **主侧栏与会话区**：选中会话/机器人改为柔和暖灰圆角行，去掉旧主色竖条与高饱和填充；头像身份色保留并继续适配明暗；用户、插件、设置导航图标统一赤陶。
- **对话工作区**：主卡片暖白表面与细边；空态改为赤陶淡底圆角图标章 + 更大标题；消息气泡、工具卡、滚动条、标签继承暖色令牌。输入卡改为更亮的暖色玻璃面、16 DIP 圆角与双层柔和阴影，发送按钮使用赤陶强调色。
- **设置与供应商**：真实 Onevra 侧栏、搜索框、分段控件、开关与徽章；两栏都保持轻量暖底。供应商左栏略加宽，副标题使用紧凑类型名（OpenAI / Replay），避免截断。
- **首次引导**：由普通表单卡改为带赤陶品牌标记、暖色阴影的向导卡，并加入真正的 Onevra Stepper；全部字段说明与校验规则不变。
- **插件抽屉 / 插件列表**：抽屉图标统一赤陶淡底；列表从大片米灰块改为暖白表面 + 细边卡片，聚焦行是赤陶淡底与强调色描边。
- **记忆、团队汇总**：记忆记录改为描边暖白卡片，作用域用赤陶标识；团队概览与成员改为两组信息卡，成员头像是统一赤陶图标语言，空组继续使用新空态。
- **插件卡片**：宿主 `FlatTokens` 随新主题下发暖色背景/面板/文字/边框/圆角与赤陶 accent；`TodoCard.aui` 的完成色/进行中色与中性 fallback 一并换成 Onevra 语义令牌。

## 4. 视觉对照

### 工作区

| 浅色 | 暗色 |
| --- | --- |
| ![浅色工作区](images/onevra-light-workspace.png) | ![暗色工作区](images/onevra-dark-workspace.png) |

### 设置

| 浅色 | 暗色 |
| --- | --- |
| ![浅色设置](images/onevra-light-settings.png) | ![暗色设置](images/onevra-dark-settings.png) |

### 引导与弹窗

| 首次引导（Onevra Stepper） | 机器人编辑弹窗（Onevra Dialog / Button） |
| --- | --- |
| ![引导确认页](images/onevra-onboarding-confirm.png) | ![机器人弹窗](images/onevra-bot-dialog.png) |

### 供应商、插件与任务

| 供应商页 | 插件抽屉 |
| --- | --- |
| ![供应商](images/onevra-provider-models.png) | ![插件抽屉](images/onevra-plugin-tray.png) |

| 插件列表 | 任务板弹窗 |
| --- | --- |
| ![插件列表](images/onevra-plugin-list.png) | ![任务板](images/onevra-task-board.png) |

### 其他整页

| 记忆 | 团队汇总 |
| --- | --- |
| ![记忆](images/onevra-memory.png) | ![团队汇总](images/onevra-team-overview.png) |

截图来自 MyGo `ui.Tester` 无头渲染的最终帧，未手工修图。浅色/暗色核心截图由 `TestOnevraWorkspaceLightAndDark` 在颜色过渡播完后捕获；其余由现有 UI 测试在对应业务状态下捕获。

## 5. 验证

```powershell
cd ada_chat
gofmt -l internal/design internal/ui internal/app internal/plugins
go vet ./internal/design ./internal/ui/... ./internal/plugins ./internal/app
go test ./... -count=1

cd ../ada_go
go test ./platform/plugin ./platform/install -count=1
```

- `ada_chat` 全部包通过：`cmd/ada_chat`、`internal/app`、`internal/bot`、`internal/bus`、`internal/design`、`internal/plugins`、`internal/rpcclient`、`internal/ui`、`internal/ui/kit`。
- 新增/扩展的回归断言：
  - `TestOnevraIsTheDefaultAppearance`：默认赤陶、旧 `ink` 迁移、明暗结构色逐项等于 Onevra 调色板、原生主题强调色/背景/圆角同步、插件扁平令牌与 Info 跟随主色；
  - `kit_test.go`：真实 Onevra 主按钮像素色与点击、Badge、Dialog 确认/取消契约；
  - `TestOnevraWorkspaceLightAndDark`：浅/暗工作区与暗色设置页最终帧及背景像素；
  - 设置/供应商搜索 Esc 清空、Onevra 导航切换、开关/分段保存、全部模态表单与已有 100+ 交互用例继续通过。
- `ada_go` 插件与安装包测试通过；插件主题测试改为读取宿主实际下发的 Onevra 令牌，不再写死旧 `#ffffff / #1a1a1a`。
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
