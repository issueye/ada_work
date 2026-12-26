package ui_test

// 布局回归:插件自绘弹窗的常驻槽位不能参与页面高度分配。

import (
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestDialogLayerKeepsPageHeight 守住 dialog.layer 的占位尺寸。
// 插件 Modal 关着时如果用一个会增长(Spacer)的占位,列布局会把首页 Row
// 的剩余高度分走一半:聊天卡片与输入框停在窗口上半截,下半截只剩背景。
func TestDialogLayerKeepsPageHeight(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1
	u := ui.New(a)
	u.SetPlugins(todoHost(t, a))
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	r, ok := tt.Find("发送")
	if !ok {
		t.Fatal("找不到输入框底部状态行")
	}
	// 全局 footer 常驻占底部约 23px,输入框状态行在其上方;
	// 阈值仍远高于「占位分走一半高度」时的上半截位置。
	if r.Y < 800 {
		t.Fatalf("页面没有铺满窗口:输入框状态行在 y=%v,应接近窗口底部(900,footer 之上)", r.Y)
	}
}
