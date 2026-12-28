package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// botApp 在最小工作台上加一个带会话的机器人:侧栏是一级目录 + 二级会话的结构。
func botApp(t *testing.T) *app.App {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 2, Name: "小助手", Workspace: t.TempDir(), Icon: "bot", Color: "#7858f9"}}
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", Preview: "开始聊点什么", Updated: time.Now(), BotID: 2}}
	return a
}

// TestBotContextMenuRemove 守住「移除机器人」:右键入口先开确认弹窗,
// 确认后机器人与它名下的对话一起消失;提示里的撤销把两者一起放回。
func TestBotContextMenuRemove(t *testing.T) {
	a := botApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()

	menuFrame(t, tt, "小助手")
	// 菜单弹窗有入场动画:先让它落定,否则最末一项会点在动画中的空位上。
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	choose(t, tt, "移除机器人")
	if _, ok := tt.Find("移除机器人"); !ok {
		t.Fatalf("移除机器人应先打开确认弹窗")
	}
	shot(t, tt, "bot-remove-dialog.png")

	choose(t, tt, "确认移除")
	if len(a.Bots) != 0 {
		t.Fatalf("确认后机器人应被移除,实际还剩 %d 个", len(a.Bots))
	}
	if len(a.Sessions) != 0 {
		t.Fatalf("确认后它名下的对话应一起移除,实际还剩 %d 条", len(a.Sessions))
	}
	// 一条会话都不剩:对话区回到空工作台,侧栏也不再有机器人行。
	if _, ok := tt.Find("还没有对话"); !ok {
		t.Fatalf("移除后对话区应显示空工作台")
	}

	// 撤销:机器人与其会话一起回来,侧栏重新出现机器人行。
	if _, ok := tt.Find("撤销"); !ok {
		t.Fatalf("移除提示里应带撤销")
	} else if err := tt.Click("撤销"); err != nil {
		t.Fatalf("点撤销失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if len(a.Bots) != 1 || a.Bots[0].Name != "小助手" {
		t.Fatalf("撤销后机器人应回来")
	}
	if len(a.Sessions) != 1 || a.Sessions[0].BotID != 2 {
		t.Fatalf("撤销后它名下的对话应回来")
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "小助手"); !ok {
		t.Fatalf("撤销后侧栏应重新出现机器人行: %v", tt.AccessAll())
	}
}
