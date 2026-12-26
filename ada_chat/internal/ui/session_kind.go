package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"

	"ada_chat/internal/app"
)

// sideSessionMenuItems 是旁聊专属菜单项:带回结论/转正/丢弃。
// 主会话给「新建旁聊」入口。侧栏右键与对话菜单共用。
func sideSessionMenuItems(s *app.Session) []overlay.MenuItem {
	if s == nil || s.TaskID != 0 {
		return nil
	}
	if s.IsSideSession() {
		return []overlay.MenuItem{
			{Key: "bring-main", Label: "结论带回主会话", Icon: lucide.Undo2()},
			{Key: "promote", Label: "转正为主会话", Icon: lucide.ArrowUpCircle()},
			{Key: "discard-side", Label: "丢弃旁聊", Icon: lucide.Trash2(), Danger: true},
		}
	}
	return []overlay.MenuItem{
		{Key: "new-side-robot", Label: "新建机器人旁聊", Icon: lucide.Bot()},
		{Key: "new-side-agent", Label: "新建 AGENT 旁聊", Icon: lucide.Terminal()},
	}
}

// handleSideSessionAction 执行旁聊菜单动作,返回是否已处理。
func (u *UI) handleSideSessionAction(c *mui.Context, s *app.Session, key string) bool {
	switch key {
	case "bring-main":
		main, err := u.App.BringSideConclusionToMain(s.ID)
		if err != nil {
			feedback.ShowToast(c, feedback.ToastProps{Title: "带回失败", Description: err.Error(), Type: feedback.ToastError})
			return true
		}
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "结论已带回主会话", Description: main.Title, Type: feedback.ToastSuccess,
		})
	case "promote":
		if err := u.App.PromoteSideSession(s.ID); err != nil {
			feedback.ShowToast(c, feedback.ToastProps{Title: "转正失败", Description: err.Error(), Type: feedback.ToastError})
			return true
		}
		u.SelectConversation(s.ID)
		feedback.ShowToast(c, feedback.ToastProps{Title: "已转正为主会话", Description: s.Title, Type: feedback.ToastSuccess})
	case "discard-side":
		if err := u.App.DiscardSideSession(s.ID); err != nil {
			feedback.ShowToast(c, feedback.ToastProps{Title: "丢弃失败", Description: err.Error(), Type: feedback.ToastError})
			return true
		}
		feedback.ShowToast(c, feedback.ToastProps{Title: "旁聊已丢弃", Description: s.Title, Type: feedback.ToastInfo})
	case "new-side-robot":
		if b := u.botForSession(s); b != nil {
			u.newSideSessionMode(c, b, app.ExecModeRobot)
		}
	case "new-side-agent":
		if b := u.botForSession(s); b != nil {
			u.newSideSessionMode(c, b, app.ExecModeAgent)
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
