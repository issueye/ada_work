package ui

// shortcuts.go 是窗口级快捷键:搜索、新建会话与设置。
//
// 它们只在没有弹窗/菜单时生效——弹窗里可能正在输入,全局快捷键抢键会破坏
// 表单。搜索框常显在侧栏里；侧栏收起时按 Ctrl/⌘+K 会先展开侧栏再聚焦搜索。

import (
	"ada_chat/internal/hostui"
)

// handleShortcuts 处理一帧内的全局快捷键;没有按到任何键时是空操作。
func (u *UI) handleShortcuts(c *hostui.Context) {
	if u.overlayOpen() {
		return
	}
	if mods, key, ok := HotkeyBinding("mod+k", HotkeyAuto); ok && c.Shortcut(mods, key) {
		// 搜索框常显在宽侧栏里：先确保侧栏可见，再请求下一帧聚焦；
		// 窄窗图标轨没有搜索框位置,改开轨侧搜索浮层。
		u.sidebarOpen = true
		u.focusSearch = true
		if u.sidebarNarrow(c) {
			u.railSearch = true
		}
		c.Invalidate()
		return
	}
	if mods, key, ok := HotkeyBinding("mod+n", HotkeyAuto); ok && c.Shortcut(mods, key) {
		u.newSessionShortcut(c)
		return
	}
	if mods, key, ok := HotkeyBinding("mod+comma", HotkeyAuto); ok && c.Shortcut(mods, key) {
		u.requestOpenSettings()
		c.Invalidate()
		return
	}
}

// newSessionShortcut 给当前对话的机器人新开一条会话;没有对话时用第一个机器人。
// 它不改变「先选机器人」的产品语义:没有机器人就提示去添加。
func (u *UI) newSessionShortcut(c *hostui.Context) {
	var botID int
	if s := u.App.Current(); s != nil {
		botID = s.BotID
	}
	if bot := u.App.BotByID(botID); bot == nil {
		if len(u.App.Bots) == 0 {
			hostui.ShowToast(c, hostui.ToastProps{
				Title: "还没有机器人", Description: "先在侧栏添加一个机器人。", Type: hostui.ToastInfo,
			})
			return
		}
		botID = u.App.Bots[0].ID
	}
	bot := u.App.BotByID(botID)
	if bot == nil {
		return
	}
	u.newBotSession(c, bot)
}

// overlayOpen 报告当前是否有弹窗/菜单/抽屉占着界面。
// 只列会抢键盘输入的层:提示条、图片预览不在此列。
func (u *UI) overlayOpen() bool {
	return u.settingsPageOpen || u.providerPageOpen || u.providerDeleteUp || u.modelDeleteUp ||
		u.renameUp || u.approvalUp || u.subagentUp || u.subPanelOpen || u.collabRemoveUp ||
		u.collabDeleteUp || u.contextUp || u.cmdPanelUp ||
		u.logsUp || u.botUp || u.botDeleteUp || u.userMenu ||
		u.chatMenu || u.logClearConfirm ||
		u.settingsLeaveConfirm || u.capsOpen || u.pluginTrayUp
}
