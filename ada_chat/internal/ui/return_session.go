package ui

// return_session.go 是各整页「返回会话」入口的单一出处:
// 文案、图标/尺寸/hover/焦点环(经 rkit.BackButtonEx)、
// 来源记录与返回目标折算只此一份,各页 header 左侧接入
// returnSessionButton,不再各写按钮与目标口径。
// 已接入:任务页、记忆页、插件列表页、队列弹窗。
// 未接入(结构不合,另批):供应商/插件整页走 pageHeader
// 右侧 Actions、设置页在标题栏且带保存/放弃/独立窗三态,
// 它们仍是旧「返回对话」形态;看板页随后整删,不接入。

import (
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// returnSessionLabel 是返回入口的统一文案(无障碍名);
// 可见形态是箭头图标+「返回会话」,与文案同义。
const returnSessionLabel = "← 返回会话"

// returnSessionButton 是共享返回键:窄窗不收缩(NoShrink
// 在 BackButtonEx 内),header 换行时仍在首行左侧可达。
func returnSessionButton(tk *ui.Signal[*theme.Tokens], onClick func()) {
	rkit.BackButtonEx(tk, "返回会话", returnSessionLabel, onClick)
}

// hostPageOpen 报告当前是否已在某个宿主整页上(不含看板:
// 看板随后整删,其进出不参与来源口径)。整页之间互跳时
// 来源仍是最初进入整页前的会话,不被中途页覆盖。
func (u *UI) hostPageOpen() bool {
	return u.settingsPageOpen || u.providerPageOpen ||
		u.pluginListPage || u.memoryPage || u.taskPage ||
		u.pluginPageOwner() != ""
}

// noteReturnSessionSource 在打开整页/队列弹窗前记下当前
// 会话作返回目标;已在整页上时保留最初来源,不覆盖。
func (u *UI) noteReturnSessionSource() {
	if u.App == nil || u.hostPageOpen() {
		return
	}
	if u.App.SessionByID(u.App.ActiveID) != nil {
		u.pageReturnSessionID = u.App.ActiveID
	}
}

// returnSessionTarget 折算返回目标:来源会话还在就回它;
// 无来源/来源已删时回当前机器人主会话,再没有回第一条。
func (u *UI) returnSessionTarget() int {
	if u.App.SessionByID(u.pageReturnSessionID) != nil {
		return u.pageReturnSessionID
	}
	botID := 0
	if cur := u.App.Current(); cur != nil {
		botID = cur.BotID
	}
	if main := u.App.MainSession(botID); main != nil && !main.Archived {
		return main.ID
	}
	for _, b := range u.App.Bots {
		if main := u.App.MainSession(b.ID); main != nil && !main.Archived {
			return main.ID
		}
	}
	if len(u.App.Sessions) > 0 {
		return u.App.Sessions[0].ID
	}
	return 0
}

// backToReturnSession 离开整页回来源会话:各页返回键与
// Esc 共用这一条路(弹窗开着时 Esc 归弹窗,不进这里)。
// 引导页期间没有会话可回,只关整页回引导。
func (u *UI) backToReturnSession() {
	target := u.returnSessionTarget()
	u.pageReturnSessionID = 0
	if target != 0 && !u.onboardActive {
		u.SelectConversation(target)
		return
	}
	u.closeHostPages()
}
