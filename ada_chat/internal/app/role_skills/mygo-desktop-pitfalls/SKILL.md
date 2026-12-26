---
name: mygo 桌面已知坑
description: 当任务涉及 mygo 桌面宿主（托盘图标、flyout 面板、窗口关闭到托盘、App.Quit 退出、多窗口/主线程）时使用。只含仓内已验证口径，未核实 API 标注待验证，不要凭记忆猜。
version: 1.0.0
---

# mygo 桌面已知坑（托盘 / flyout / Quit）

证据来源：`ada_chat/docs/tray.md`、`ada_chat/cmd/ada_chat/tray.go`、`main.go`、`settings_window.go`、`ada_chat/README.md` 及对应测试（`tray_test.go`、`settings_window_test.go`）。ada_chat 锁定 mygo v0.10.0（`ada_chat/go.mod`）；其它工程版本可能不同，套用前先核对 go.mod。本技能没写的 API 行为一律视为未核实：先查该版本源码/文档，再真机验证，不要编造。

## 托盘：平台分工不同

- Windows/macOS：`mygo.NewTray` 只给图标与 ToolTip，不给 `TrayOptions.Menu`；左键、右键都开自绘 flyout 面板（`tray.OnClick` / `OnRightClick` → toggle）。
- Linux：AppIndicator 只能显示原生菜单，必须给 `TrayOptions.Menu`，且不要指望点击回调开自绘面板。原生菜单与自绘面板共用同一份行数据（文案/顺序/选中/禁用同源），状态变化后 Linux 要重建菜单 `tray.SetMenu(...)`，其它平台面板每帧自己读状态、只需 `panel.Invalidate()`。
- 托盘创建失败不是致命错误：记日志、托盘指针留 nil，应用照常跑；但此时窗口关闭按钮直接退出（没有托盘可藏），关闭逻辑必须按「托盘是否存在」分支，不能假设托盘一定在。

## flyout 面板

- 创建：`mygo.NewFlyout(FlyoutOptions{Tray: 锚点托盘, Placement: PlacementBottom, Gap, Width, Height, Focusable: true, Shadow: true, Popover: 仅 darwin 为 true, Content: mui.View(...)})`。高度按行数预先算好，创建时就是正确大小，不要指望事后二次 fit。
- 开合：再点托盘图标 toggle 关闭；Esc/点别处关闭（文档口径）。`panel.OnClosed` 里清指针时要判 `a.panel == panel`，避免旧面板的关闭回调清掉新面板。
- 主动关闭：先把指针置 nil 再 `panel.Close()`，且先判 `!panel.IsDestroyed()`；顺序反了容易在回调里重入。
- 底色必须不透明：root 与内容框都填实色（如主题 `BgContainer`）；半透明的 Surface 色会让后面的窗口透出来。仓内有不透明度测试守这条。
- 无头 tester 不等于原生托盘：图标位置、flyout 锚定位置必须真机手动确认。仓内验收钩子：`ADA_CHAT_TRAY_PANEL=<png>` 启动后自动开面板截图并退出，设为 `-` 则留下打开的面板。

## 关闭到托盘 vs 真正退出（Quit）

这是最容易写错的一组，仓内口径：

- 主窗口 `OnClose`：仅当「不在退出中且托盘存在」时 `e.PreventDefault()` + `win.Hide()` 藏到托盘（进程、后台任务、插件继续跑）；否则放行真关闭。
- 「正在退出」状态靠启动前注册的 `mygo.App.OnBeforeQuit` 置位（托盘「退出」、`App.Quit()`、Cmd+Q、系统结束会话都会先触发它），`OnQuitCanceled` 必须复位——不复位的话，此后点关闭按钮会误以为仍在退出而直接销毁主窗。
- 退出中其它窗口的关闭拦截必须让行：例如设置窗的未保存确认，退出时不得再拦。原因是 MyGo 退出时已先关主窗，此时取消退出会留下一个没有主窗/托盘入口的孤儿设置窗。
- 托盘菜单「退出」项在原生菜单里用 `Role: mygo.RoleQuit`，自绘面板里走 `mygo.App.Quit()`；测试里用可替换钩子替掉 `App.Quit`，不要在测试里真退出进程。
- 清理顺序：`App.Run()` 返回后才 `stopTray()`（关 flyout + `tray.Destroy()`），窗口本身由 MyGo 关闭；不要在 Run 之前或窗口回调里销毁托盘。

## 窗口与主线程

- 托盘/窗口回调都在 UI 主线程；后台 goroutine 要动窗口必须回主线程：`mygo.RunOnMain(fn)`，或经宿主 dispatch（`win.Update(fn)`）。独立窗口（设置窗/插件窗）有自己的 dispatch 与重绘，回调里先判 `!win.IsDestroyed()` 再 Update/Invalidate。
- 把窗口带回来：先判非 nil 且未销毁，最小化时 `Restore()`，再 `Show()` + `Focus()` + `Invalidate()`；只 Show 不 Focus/Invalidate 会出现窗口回来但没焦点/画面旧的问题。
- 独立窗复用：已存在且未销毁就 Restore/Show/Focus/Invalidate 聚焦，不要重复 NewWindow；`OnClosed` 里清指针同样要判是不是自己那扇。

## 待验证（仓内无证据，不要猜）

以下仓内没有已验证结论，用到时先查 mygo 对应版本源码并真机实测，再把结论补回本技能：

- flyout 失焦自动关闭的精确时机与例外（弹窗/文件选择器打开时是否误关）。
- 托盘图标/ToolTip 运行期更新 API 与各平台生效情况。
- 多显示器、DPI 缩放下 flyout 锚定位置；Wayland 下托盘可用性。
- `App.Exit(code)` 与 `App.Quit()` 的清理差异（仓内仅截图钩子用 Exit，正常退出走 Quit）。
