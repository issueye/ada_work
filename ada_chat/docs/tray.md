# 托盘图标与自绘菜单

> 状态：已实现。参考 `work_go` 的托盘菜单结构：托盘图标 + MyGo flyout 自绘面板，
> Linux 的 AppIndicator 才退化为原生菜单。

## 行为

- 启动 `ada_chat` 后，`cmd/ada_chat/tray.go` 的 `trayApp.startTray` 用 `mygo.NewTray`
  创建图标（嵌入 `resources/tray.png`，64×64，取名自 `assets/logo/ada-logo-64.png`）。
- Windows / macOS：不给 `TrayOptions.Menu`，点击或右键托盘图标调用 `toggleTrayPanel`：
  用 `mygo.NewFlyout` 在图标旁打开 `mui` 画的面板。再点图标或按 Esc/点别处关闭，面板
  关闭回调清掉指针。
- Linux：`TrayOptions.Menu` 使用 `buildTrayMenu()` 的原生菜单；菜单项来自
  `trayPanelEntries()`，与自绘面板的 Label/Hint/选中/禁用状态同源。
- 面板行：
  1. 显示主窗口（鼠标恢复、显示、聚焦）
  2. 隐藏到托盘
  3. 新建对话（为当前对话的机器人开一条新会话；没有当前机器人取第一个）
  4. 分隔线 + 「最近对话」标题 + 最近 6 条未归档的普通对话（radio，当前项打勾）
  5. 分隔线 + 退出
- 没有窗口时「隐藏到托盘」禁用；没有机器人时「新建对话」禁用；没有对话时显示一条禁用的
  「还没有对话」。
- 键盘：↑/↓ 在可用行间移动并回绕，Enter 执行；禁用行与标题/分隔线不参与选择。
- 面板高度按行数计算（`trayPanelHeight`），flyout 创建时就是正确大小，无须二次 fit。

## 关闭到托盘与真正退出

`main.go` 在 `WhenReady` 里给主窗口注册 `OnClose`：如果 `desk.quitting` 还是 false
且托盘存在，`PreventDefault` 后 `win.Hide()`。后台任务与进程继续运行；`OnBeforeQuit`
（启动前注册）会把 `quitting` 置位，托盘的「退出」、`mygo.App.Quit()`、Cmd+Q 和系统
结束会话因此能正常关闭窗口并回到 main 的清理代码（停插件、保存 state、关进程）。
托盘创建失败时 `a.tray` 为 nil，关闭窗口仍直接退出。

## 主题与绘制

`trayPanelView(c)` 每帧调 `applyTrayTheme`：用户选了 light/dark 就用 Lobe 的
`theme.Default().Theme(...)` 调 `c.SetTheme`，跟随系统则 `theme.Apply`。面板底色必须使用
不透明的 `theme.TokensOf(c).BgContainer` 同时填 root 与内容框（`c.Theme().Surface` 来自
Lobe 的半透明 `FillTertiary`，会让后面的窗口透出来）；其余状态色取 `c.Theme()` 的
`SurfaceHover / Accent / AccentText / Border / TextMuted`。绘制：

- 顶部一行 36 DIP：Ada Chat（粗体） + 版本（开发版或 `v0.2.3`）
- 每行 34 DIP、8 DIP 内边距；图标 + 单行省略的标题 + 可选 Hint + 勾选标记
- 鼠标悬停浅底，键盘选中 accent 底，禁用行用弱化文字
- 面板底始终是实色（light/dark 都不透明）；`TestTrayPanelIsOpaque` 会检查四角与中心
  的 alpha 必须为 `0xffff`

## 验证与调试

- `go test ./cmd/ada_chat`：图标 PNG 规格、行数据、高度、鼠标点击、radio 选中迁移、
  新建对话、退出、方向键/Enter 与回绕、不透明底、原生菜单镜像、无窗口保护。
- `go test ./internal/ui`：`UI.SelectConversation` 会先退出记忆页/插件列表/插件整页，
  再切会话，避免托盘切换后仍被整页盖住。
- 真实平台仍需手动确认托盘图标与 flyout 位置（无头 tester 不等同于原生托盘）。
- 面板截图：`$env:ADA_CHAT_SHOT_DIR = "<dir>"; go test ./cmd/ada_chat -run TestTrayPanelClick`
  会写出 `tray-panel.png`。真实程序可用 `ADA_CHAT_TRAY_PANEL=<png>` 或 `-` 自测。
