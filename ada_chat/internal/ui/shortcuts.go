package ui

// shortcuts.go 是窗口级快捷键:搜索、新建会话与设置。
//
// 它们只在没有弹窗/菜单时生效——弹窗里可能正在输入,全局快捷键抢键会破坏
// 表单。搜索快捷键从侧栏挪到这里,是为了让侧栏收起时也能直接按 Ctrl/⌘+K。

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
)

// handleShortcuts 处理一帧内的全局快捷键;没有按到任何键时是空操作。
func (u *UI) handleShortcuts(c *mui.Context) {
	if u.overlayOpen() {
		return
	}
	if mods, key, ok := display.HotkeyBinding("mod+k", display.HotkeyAuto); ok && c.Shortcut(mods, key) {
		// 侧栏收起时直接打开它:搜索框在侧栏里,只开搜索框等于不可见。
		u.sidebarOpen = true
		u.searchOpen = true
		c.Invalidate()
		return
	}
	if mods, key, ok := display.HotkeyBinding("mod+n", display.HotkeyAuto); ok && c.Shortcut(mods, key) {
		u.newSessionShortcut(c)
		return
	}
	if mods, key, ok := display.HotkeyBinding("mod+comma", display.HotkeyAuto); ok && c.Shortcut(mods, key) {
		u.openSettings()
		c.Invalidate()
		return
	}
	if u.searchOpen && c.Shortcut(0, mui.KeyEscape) {
		u.searchOpen = false
		u.query = ""
		c.Invalidate()
	}
}

// newSessionShortcut 给当前对话的机器人新开一条会话;没有对话时用第一个机器人。
// 它不改变「先选机器人」的产品语义:没有机器人就提示去添加。
func (u *UI) newSessionShortcut(c *mui.Context) {
	var botID int
	if s := u.App.Current(); s != nil {
		botID = s.BotID
	}
	if bot := u.App.BotByID(botID); bot == nil {
		if len(u.App.Bots) == 0 {
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "还没有机器人", Description: "先在侧栏添加一个机器人。", Type: feedback.ToastInfo,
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
	return u.settingsUp || u.agentUp || u.providerUp || u.providerDeleteUp || u.modelDeleteUp ||
		u.renameUp || u.approvalUp || u.subagentUp || u.teamUp || u.teamRemoveUp ||
		u.teamBoardUp || u.teamDeleteUp || u.teamOverviewUp || u.contextUp || u.skillUp ||
		u.logsUp || u.botUp || u.botDeleteUp || u.bundleConfirmUp || u.userMenu ||
		u.chatMenu || u.memDeleteUp
}
