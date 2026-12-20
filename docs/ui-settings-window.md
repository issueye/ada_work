# 常规设置独立窗口

日期：2026-12-20

## 行为

- 主窗口点击标题栏齿轮、按 `Ctrl/⌘+,`，或在左下角用户菜单选择「常规设置」时，不再把主窗口切成设置整页，而是打开独立的原生窗口 **「A哒 · 设置」**。
- 主窗口保持原样：侧栏、会话、正在输入的内容、能力栏与皮肤均不被替换；设置窗口可以与主窗口并排使用，主窗口隐藏到托盘时也可以单独打开设置。
- 再次点击任意设置入口会恢复/显示并聚焦已打开的设置窗口，不会重复创建。
- 设置窗口默认 1060×860 DIP，最小 640×560，可自由缩放/最大化，使用自己的窗口位置尺寸记忆键 `ada-chat-settings`，不覆盖主窗口的 `ada-chat-main` 状态。
- 两个窗口共享同一个 `App` 状态与偏好；设置窗口拥有自己的 `UI` 视图、Onevra Settings 表单与关闭生命周期。表单保存采用**基线三方合并**：只把草稿相对打开/上次保存时真正改过的常规字段补丁到当前偏好，供应商、插件停用列表、机器人模板、引导标记及主窗新改的主题不会被旧快照覆盖。主窗外部改主题会通知设置窗重绘并同步未编辑的外观字段；设置窗随后显式改动同一字段时以显式草稿为准。
- 居中限宽（最大 1000 DIP）时，左侧留白延续原生 Settings 导航的 3.5% 墨色叠层到窗口左缘，不再形成独立空白竖条；右侧留白与内容 Surface 同色。1060 宽时左侧视觉上是连续的暖色侧栏，1192 宽内嵌页与任意皮肤下都按当前主题 token 动态计算。

![独立设置窗口](images/settings-window-standalone.png)

![外观与皮肤设置](images/settings-window-appearance.png)

## 保存、放弃与关闭

- 设置窗口沿用此前打磨的脏状态语义，并使用独立窗口语境的文案：
  - 无改动：顶部主操作是「关闭设置」，点击/Esc/原生关闭都只是关闭设置窗口，不写盘，不弹「设置已保存」。
  - 有改动：标题栏变为「保存并关闭」+「放弃更改」。保存成功写盘后通知主窗口、关闭设置窗口；主窗口下一帧应用新的明暗/主色调/皮肤并显示一次「设置已保存」。
  - 写盘失败：恢复内存里的旧偏好，保持设置窗口打开并提示失败原因，可修正后重试。
  - 有改动时点击 Windows 自定义 X 或原生关闭：宿主 `Window.OnClose` 先询问视图，`InterceptSettingsWindowClose()` 返回 true 则 `PreventDefault`，窗口内弹出「放弃未保存的更改？」确认。选择「继续编辑」保留草稿；选择「放弃更改」恢复上次保存值后关闭窗口；Esc 同样先确认。
  - 托盘「退出」/应用级 Quit 是显式退出：即使设置草稿为脏也直接放行并丢弃草稿，不写盘、不阻断退出。宿主用 `OnBeforeQuit → quitStarted` 与 `OnQuitCanceled → quitCanceled` 成对维护退出状态，避免主窗已销毁后仍留下孤儿设置窗或让主窗关闭转托盘失效。
- 内嵌设置整页（`UI.openSettings()` / 无独立窗口回调的环境）仍保留，旧的无头测试与嵌入场景不受影响；应用入口通过 `SetOpenSettingsWindow` 统一分流到独立窗口。
- 外观页底部提供「恢复默认外观」：一键把外观草稿还原为跟随系统 + 赤陶 + Onevra 原生皮肤；Enter 发送等非外观偏好不受影响。还原只改草稿，仍需「保存并关闭」落盘，也可放弃。
- 独立窗挂接同一个插件宿主，插件贡献的 `settings.tab` 仍出现为「插件设置 → 扩展设置」，并随设置窗 Publish/SyncTheme；「其他 → 重新运行设置向导」经 `SetRerunOnboarding` 交主窗进入引导，设置窗在清理草稿后正常关闭，无宿主桥接时不会切到空壳。
- 独立窗拥有自己的异步 `dispatch`（`sw.Update`）：目录/文件选择器在后台 goroutine 完成后回本窗重绘，迟到的结果遇到已销毁窗口直接丢弃；技能「立即自检」完成回调主动 Invalidate 所属窗口，因此独立窗无需等鼠标移动或主窗刷新即可显示结果。
- 固定单色皮肤下主窗不再显示「明暗切换」菜单，设置页深浅色项改为只读说明，不写不生效的持久 `Theme`。Onevra 预览卡始终用草稿 Accent 与草稿/系统外观取色，不受当前 Bowel 原始 accent 或强制暗色污染；固定浅色包同样标「浅」。

![未保存关闭确认](images/settings-window-close-confirm.png)

## 实现位置

- `ada_chat/internal/ui/settings_window.go`：
  - `NewSettingsWindow(app)`：创建仅设置视图；
  - `SetOpenSettingsWindow` / `requestOpenSettings`：主窗口入口分流；
  - `settingsWindowRoot`：只画标题栏、设置面板、确认框与 Toasts，跳过主窗口全局快捷键/侧栏/对话；
  - `finishSettingsExit`：内嵌恢复主区或关闭独立原生窗口；
  - `InterceptSettingsWindowClose`：未保存关闭确认；
  - `SetSettingsApplied` / `NotifySettingsSaved`：成功保存后的跨窗口回调。
  - `SetSharedPrefsChanged` / `syncExternalSettings`：主窗外部外观写入后的设置窗同步；`SetRerunOnboarding`：向导重跑桥接。
- `ada_chat/internal/ui/settings_merge.go`：`mergeSettingsPrefs` 显式三方合并与 `cloneSettingsPrefs` 基线深拷贝；供应商与外部维护字段始终取当前共享值。
- `ada_chat/internal/ui/window.go`：`SettingsWindowOptions` 定义独立标题、尺寸、最小尺寸、自绘标题栏/圆角与状态键。
- `ada_chat/cmd/ada_chat/settings_window.go`：宿主 `trayApp` 管理 `settingsWin/settingsView`，`mygo.NewWindow` 创建独立原生窗口，挂接插件宿主、自有 `sw.Update` 调度、向导桥接与图标；处理已存在时的 Restore/Show/Focus、原生 `OnClose` 脏检查拦截、`OnClosed` 清理引用，以及保存后刷新主窗口。显式退出时 `shouldInterceptSettingsClose` 直接放行。
- 主窗口的齿轮、快捷键与用户菜单都走 `requestOpenSettings`；设置窗口使用共享 `App`，所以主题、皮肤、供应商与其它保存逻辑不需要第二套实现。

## 验证

- `settings_window_test.go`：
  - 独立根只显示设置（无「添加机器人/搜索对话/输入框」），窗口标题/尺寸/最小尺寸/独立状态键正确；
  - 独立窗口选「樱」并保存：草稿不提前影响共享偏好，保存落盘 `skin=sakura`，宿主回调一次，设置视图结束；主视图收到 Notice 后显示「设置已保存」并按新皮肤重绘；
  - 原生关闭拦截：干净允许；有改动拦截并弹确认；继续编辑保留草稿/窗口；确认放弃恢复旧值并结束；
  - 主窗口齿轮与用户菜单只请求独立窗口回调，不切换主视图内嵌设置。
  - 「恢复默认外观」只还原 Theme/Accent/Skin 三项并保留 Enter 发送等；保存并关闭后写回原生默认值。
- `settings_window_gallery_test.go` 渲染独立 1060×860 窗口全部 8 个分类，断言各页关键内容与布局可读并输出人工核对截图。
- `settings_window_review_test.go`：两窗并发偏好三方合并（主窗切深色、停用插件、写模板/引导标记后设置窗只改名保存均保留）、外部更新后显式外观草稿优先、固定皮肤不露隐藏切换且深浅色只读、向导重跑路由主窗/无桥接不空壳、异步选择器不阻塞且回本窗调度、后台自检主动请求设置窗重绘、写盘失败回滚/保留草稿/修正后重试成功、预览卡草稿 accent 与外观取色。
- `settings_window_plugin_internal_test.go`：真实 `settings.tab` 插件经独立窗挂接后出现「插件设置」分类并实际绘制插件内容。
- `cmd/ada_chat/settings_window_test.go`：脏设置窗普通关闭仍拦截；`quitStarted` 后放行；`quitCanceled` 后复位为可拦截。
- 像素断言：独立 1060 宽窗口 x=4 的左缘像素等于当前原生导航叠层、右缘等于 Surface；1192 宽内嵌页同样验证左缘连续，避免居中留白回归。
- 原有内嵌设置整页、返回/保存/放弃、Toast、皮肤与全量 UI 测试保持通过；截图由 1060×860 无头渲染帧人工核对。
- 原生多窗口创建/焦点切换由 MyGo `NewWindow` 承担；无头测试覆盖宿主路由、生命周期回调与视图行为，真实 DWM 下两个窗口的并排/焦点/托盘交互仍建议启动新版后人工确认一次。
