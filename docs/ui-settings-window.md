# 常规设置独立窗口

日期：2026-12-20

## 入口与布局

- 主窗口标题栏齿轮、`Ctrl/⌘+,` 与左下角用户菜单「常规设置」统一经 `UI.requestOpenSettings` 打开独立原生窗口 **「A哒 · 设置」**；再次请求会恢复/显示并聚焦已有窗口，不重复创建。主窗口的侧栏、会话、输入草稿、能力栏与皮肤保持原样。
- 默认 1060×860 DIP，最小 640×560，使用独立窗口状态键 `ada-chat-settings`，不覆盖主窗口位置尺寸记忆。
- **左侧为什么曾空出一条**：Onevra 原生 `Settings` 自己带左导航背景，旧布局又把最大 1000 DIP 的整块面板居中。1060 宽窗口便留下左右各 30 DIP（1046 实际更窄）的面板外空白；之前仅把导航的 3.5% 墨色叠层补到这段外部留白，颜色虽连续，但那 23–30 DIP 仍是不属于导航的空白列，截图红框正好落在其中。
- 现在独立窗口把有界面板 `AlignSelf(mui.Start)`：上限仍是 1000 DIP，但在 1060 宽下从 `x=0` 开始，原生导航直接贴窗口左缘，标题「设置」与搜索框采用 Onevra 自带的内边距（搜索框实测 `X≤24`，旧居中约 35）；右侧超过面板宽度的留白延续内容 Surface，同色不显边界。1192 宽的内嵌旧页仍按原设计居中并延续左侧叠层，不回归。
- 两个窗口共享同一个 `App` 状态与偏好。独立窗口在设置项层面实时提交，但每次只基于**当前** `App.Prefs` 更新本次明确改变的字段，因此不会用旧表单快照覆盖主窗同时写入的主题、供应商、插件停用列表、机器人模板或引导标记。

![独立设置窗口：贴左原生导航、只读摘要与修改入口](ui-settings-window/images/settings-window-standalone.png)

## 不再全局保存：两种设置方式

独立窗口取消了「先改一堆草稿，再点保存并关闭/放弃更改」的全局提交。各类设置按控件语义分成两类：

### 1. 修改设置项立即生效

适用于选择、开关与可直接撤销的外观项：

| 分类 | 立即生效项 |
| --- | --- |
| 外观与输入 | 深浅色分段（默认/双色皮肤可用）、主色调 7 个色点、界面皮肤 24 张单选卡、「恢复默认外观」、Enter 发送 |
| 技能自检 | 定期自检、只报告、合并后润色；「立即自检」本身是动作 |
| leader 监听 | 启用监听 |

- 点选/切换的同一帧末尾，`flushImmediateSettings` 把对应字段写入 `App.Prefs` 并 `SavePrefs`，随即可见（主题、主色、皮肤会重绘本窗并刷新主窗）。
- 成功只调用 `SetSettingsLiveApplied → 主窗 Invalidate`，设置窗保持打开，不弹延迟的「设置已保存」。写盘失败则恢复内存旧值、把开关/选择回滚到已生效状态并提示「保存设置失败」，不会显示假成功。
- 立即生效项会按需重载技能自检/leader 监听循环；不会触碰正在单项编辑中的未提交文本。「恢复默认外观」现在点击就以跟随系统 + 赤陶 + Onevra 生效并落盘，仍保留 Enter 发送等非外观偏好。
- 固定单色皮肤下，主窗不显示无效的「明暗切换」，设置窗深浅色只显示只读模式说明，不写隐藏 Theme。Onevra 预览卡始终按当前/草稿 Accent 与真实系统或草稿明暗取色。

![立即生效：外观页没有全局保存按钮](ui-settings-window/images/settings-window-appearance.png)

### 2. 点「修改」后出现「保存 / 取消」

适用于文本、路径、数值及需要整体校验的列表。只读时每个设置项显示**当前已生效值摘要**与一个「修改」按钮（屏幕阅读器名称如「修改显示名称」）；点击修改后才在设置项下方展开输入控件与 **保存**（主色实心）、**取消**（文本按钮）。

| 分类 | 显式编辑项 |
| --- | --- |
| 个人资料 | 显示名称 |
| Agent | Agent 路径、Agent preset（文件输入 + 选择文件） |
| 机器人 | 数据目录、机器人根目录（目录输入 + 选择目录）、无进展中断（1–60 分钟） |
| 环境 | 命令路径列表（命令名、绝对路径、添加/删除项、选择文件）；点「检测环境」会进入该项编辑并填入草稿 |
| 技能自检 | 检查周期（1–8760 小时） |
| leader 监听 | 无活动提醒、长任务提醒、同一任务冷却（1–1440 分钟）、每任务每小时提醒上限（1–1000 条） |

- **一次只编辑一项**：某项展开后，其它显式项的「修改」禁用并显示禁止光标，避免点击另一项时静默丢失文本。
- **保存**：只校验当前项（不存在的文件/目录、非法整数范围、环境路径重名/相对路径等显示在该项内的 Error 色文字），基于最新 `App.Prefs` 补丁当前项后写盘；成功后表单回到只读摘要并显示规范化值（去首尾空白、绝对路径、默认值映射），窗口保持打开，主窗收到一次「设置已保存」提示与重绘。失败保持编辑器、用户文本和错误，修正后可重试。
- **取消 / Esc**：只丢弃当前项未提交文本并恢复已保存摘要，不写盘；关闭设置窗同样丢弃未点保存的单项输入，不影响此前已立即生效的其它设置。
- **标题栏与关闭**：独立窗标题栏只有「关闭设置」，不再出现「保存并关闭 / 放弃更改」，原生 X/Esc/应用退出也不再有全局脏确认。显式保存与立即生效已各自处理落盘；应用退出仍由 `OnBeforeQuit → quitStarted`、`OnQuitCanceled → quitCanceled` 维护宿主状态。
- **并发合并**：显式保存与立即生效提交都从调用当下的当前共享偏好派生，只补丁本次明确改变的字段，不再整份覆盖；`mergeSettingsPrefs` 仍负责外部外观同步与旧内嵌路径。主窗外部改主题会通知设置窗重绘并同步未编辑的 Theme；设置窗随后明确点另一个外观选项时立即生效并成为最新值。

![单项编辑：显示名称输入与保存/取消](ui-settings-window/images/settings-window-edit-name.png)

![单项编辑：环境命令列表展开，其它项保持只读](ui-settings-window/images/settings-window-edit-env.png)

## 插件、异步与向导

- 独立窗挂接同一个插件宿主，贡献 `settings.tab` 的插件仍出现为「插件设置 → 扩展设置」，根视图每帧 Publish/SyncTheme；插件皮肤切换主题去重键包含 `SkinOf`。
- 独立窗拥有自己的 `sw.Update` 调度：目录/文件选择器在后台 goroutine 完成后回本窗重绘，迟到的结果遇到已销毁窗口丢弃；技能后台自检完成主动 `invalidateOwnWindow`，无需移动鼠标或等主窗刷新。
- 「其他 → 重新运行设置向导」经 `SetRerunOnboarding` 交主窗口 `RerunOnboarding` 进入引导并关闭设置窗；无宿主桥接时留在设置页，不进入空壳。

## 实现位置

- `ada_chat/internal/ui/settings_standalone.go`：`editableSetting` 单项外壳、`begin/cancel/saveSettingsEdit`、分项校验 `validateSettingsEdit`、只读摘要 `settingSummary`、`flushImmediateSettings`、`commitStandalonePrefs`、`syncImmediateDrafts`。
- `ada_chat/internal/ui/settings_pane.go`、`settings_env.go`：独立窗分支把设置项接到上述两类；立即生效控件仍绑定原表单/辅助状态，显式项仅在编辑态绘制输入与保存/取消。旧内嵌整页 `savePrefs`/脏状态路径保留兼容。
- `ada_chat/internal/ui/settings_window.go`：`NewSettingsWindow`、独立根、`SetSettingsApplied`/`NotifySettingsSaved`（显式保存）、`SetSettingsLiveApplied`（立即生效仅重绘）、`SetSharedPrefsChanged`、`SetRerunOnboarding`、`invalidateOwnWindow`。
- `ada_chat/internal/ui/settings_merge.go`：`mergeSettingsPrefs` 与 `cloneSettingsPrefs` 保留外部字段的三方合并、外部外观同步。
- `ada_chat/internal/ui/titlebar.go`：独立窗标题只保留「关闭设置」；旧内嵌页仍保留原返回/保存文案。
- `ada_chat/cmd/ada_chat/settings_window.go`：宿主挂接插件、自有调度、向导桥接、图标、显式保存 toast 与立即生效主窗重绘。

## 验证

- `settings_window_test.go`：1060×860 独立根不含主工作区；搜索框 `X≤24` 与最左像素锁定导航从窗口左缘起铺、右侧 Surface 连续；选「樱」同一帧 `Prefs.Skin=sakura` 写盘、`live=1/saved=0`、主窗下帧按新皮肤重绘且不出现延迟保存提示；显示名称只读→修改→保存/取消/关窗丢弃全链路；恢复默认立即生效且保留 Enter 发送。
- `settings_standalone_test.go`：真实点击主色点与全部立即生效开关（Enter/定期自检/只报告/合并后润色/启用监听），逐项核对落盘与无显式保存提示；11 个显式编辑项逐项「保存」精确提交当前字段并保留编辑期间外部停用的插件；11 组非法草稿保持编辑器、原值与磁盘不变；同一时刻只有一个修改按钮可用。
- `settings_window_review_test.go`：双窗并发外部修改合并、外部改主题后的立即选择、固定皮肤只读、向导路由、异步选择/自检自发重绘、立即生效与显式保存各自的写盘失败回滚/重试、预览取色。
- `settings_window_gallery_test.go` + 上述截图测试：全部 8 个分类、只读态、显示名称编辑态、环境列表编辑态在独立窗尺寸渲染并由 `ADA_CHAT_SHOT_DIR` 落盘；刷新后的截图位于 `docs/ui-settings-window/images/` 与 `docs/ui-skins/images/settings-skin-catalog.png`。
- `cmd/ada_chat/settings_window_test.go`：普通关闭与显式退出均不被独立窗拦截；退出取消复位宿主标记。
- 原有内嵌整页保存/放弃测试继续保留并通过；真实 Windows DWM 多窗口焦点/托盘交互仍建议发布前在桌面人工确认一次。
