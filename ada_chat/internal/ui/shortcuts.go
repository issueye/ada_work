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
	// 插件抽屉与插件 Modal(已放行/排队)同属抢键盘的层:
	// 此前不在名单,插件弹窗开着按 Ctrl/⌘+N/K/, 会在模态层
	// 底下新建会话/开设置。
	if u.Plugins != nil && u.Plugins.DrawerOwner() != "" {
		return true
	}
	if u.pluginModalActive() {
		return true
	}
	return u.settingsPageOpen || u.providerPageOpen || u.providerDeleteUp || u.modelDeleteUp ||
		u.renameUp || u.approvalUp || u.taskModalUp || u.queueModalUp || u.inboxUp || u.collabRemoveUp ||
		u.collabDeleteUp || u.contextUp || u.cmdPanelUp ||
		u.logsUp || u.botUp || u.botDeleteUp || u.userMenu ||
		u.chatMenu || u.logClearConfirm ||
		u.settingsLeaveConfirm || u.pluginTrayUp ||
		// 会话三弹窗(轮次详情/产出/能力)与技能自检、删对话
		// 确认、供应商/模型编辑、版本弹窗此前漏在名单外:
		// 弹窗开着按全局快捷键会在模态层底下改上下文。
		u.turnDetailUp || u.outputsUp || u.capsUp || u.skillAuditUp ||
		u.confirmDel || u.providerEditor || u.modelEditor || u.compDialogUp
}

// pluginModalActive 报告插件 Modal 是否已放行或排队中。
func (u *UI) pluginModalActive() bool {
	coord := u.modalCoordinator
	if coord == nil {
		return false
	}
	if len(coord.Active()) > 13 && coord.Active()[:13] == "plugin-modal-" {
		return true
	}
	for _, id := range coord.Queued() {
		if len(id) > 13 && id[:13] == "plugin-modal-" {
			return true
		}
	}
	return false
}
