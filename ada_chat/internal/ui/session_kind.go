package ui

import (
	"ada_chat/internal/hostui"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
)

// sideSessionMenuItems 是旁聊专属菜单项:带回结论/转正/丢弃。
// 主会话给「新建旁聊」入口,菜单项带上分段当前模式——模式
// 创建时定性,点之前就该知道会建成哪种。侧栏右键与对话菜单共用。
func (u *UI) sideSessionMenuItems(s *app.Session) []sideMenuItem {
	if s == nil || s.TaskID != 0 {
		return nil
	}
	if s.IsSideSession() {
		// 丢弃是不可逆动作:武装后菜单项变「确认丢弃」,
		// 再点一次才执行(内联确认,不叠弹窗)。
		discardLabel := "丢弃旁聊"
		if u.confirmArmed(discardSideConfirmKey(s.ID)) {
			discardLabel = "确认丢弃旁聊（整段删除，无法恢复）"
		}
		return []sideMenuItem{
			{Key: "bring-main", Label: "结论带回主会话", Icon: lucide.Undo2()},
			{Key: "promote", Label: "转正为主会话", Icon: lucide.ArrowUpCircle()},
			{Key: "discard-side", Label: discardLabel, Icon: lucide.Trash2(), Danger: true},
		}
	}
	// 旁聊不分类型:模式跟随侧栏新建分段的当前状态。
	return []sideMenuItem{
		{Key: "new-side", Label: "新建旁聊（" + execModeLabel(u.createExecMode()) + "）", Icon: lucide.MessageSquarePlus()},
	}
}

// discardSideLabel 是丢弃旁聊菜单文案:武装确认态时
// 明示确认语义(侧栏菜单与对话菜单共用)。
func (u *UI) discardSideLabel(s *app.Session) string {
	if s != nil && u.confirmArmed(discardSideConfirmKey(s.ID)) {
		return "确认丢弃旁聊（整段删除，无法恢复）"
	}
	return "丢弃旁聊"
}

// handleSideSessionAction 执行旁聊菜单动作,返回是否已处理。
func (u *UI) handleSideSessionAction(c *hostui.Context, s *app.Session, key string) bool {
	switch key {
	case "bring-main":
		main, err := u.App.BringSideConclusionToMain(s.ID)
		if err != nil {
			hostui.ShowToast(c, hostui.ToastProps{Title: "带回失败", Description: err.Error(), Type: hostui.ToastError})
			return true
		}
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "结论已带回主会话", Description: main.Title, Type: hostui.ToastSuccess,
		})
	case "promote":
		if err := u.App.PromoteSideSession(s.ID); err != nil {
			hostui.ShowToast(c, hostui.ToastProps{Title: "转正失败", Description: err.Error(), Type: hostui.ToastError})
			return true
		}
		u.SelectConversation(s.ID)
		hostui.ShowToast(c, hostui.ToastProps{Title: "已转正为主会话", Description: s.Title, Type: hostui.ToastSuccess})
	case "discard-side":
		if !u.confirmArmed(discardSideConfirmKey(s.ID)) {
			u.armInlineConfirm(discardSideConfirmKey(s.ID))
			hostui.ShowToast(c, hostui.ToastProps{
				Title:       "再点一次「确认丢弃旁聊」执行",
				Description: "旁聊整段将被删除，无法恢复；15 秒内有效。",
				Type:        hostui.ToastInfo,
			})
			return true
		}
		u.clearInlineConfirm()
		if err := u.App.DiscardSideSession(s.ID); err != nil {
			hostui.ShowToast(c, hostui.ToastProps{Title: "丢弃失败", Description: err.Error(), Type: hostui.ToastError})
			return true
		}
		hostui.ShowToast(c, hostui.ToastProps{Title: "旁聊已丢弃", Description: s.Title, Type: hostui.ToastInfo})
	case "new-side":
		if b := u.botForSession(s); b != nil {
			u.newSideSessionMode(c, b, u.createExecMode())
		}
	default:
		return false
	}
	return true
}

// sessionKindLabel 是标题栏/侧栏的会话类型标识。
func sessionKindLabel(s *app.Session) string {
	if s == nil || s.TaskID != 0 {
		return ""
	}
	if s.IsMainSession() {
		return "主会话"
	}
	if s.IsSideSession() {
		return "旁聊"
	}
	return ""
}
