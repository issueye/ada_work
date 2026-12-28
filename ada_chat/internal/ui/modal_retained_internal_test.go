package ui

// 批 E 第三轮弹窗壳真保留式守卫:壳视图只建一次、等值帧零
// 重跑、取消/Esc 关闭写回宿主、确认执行动作;宽/窄/深色截图
// 经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestModalRetainedShellBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "小A", Workspace: ws, Icon: "bot", Color: "#5e6ad2"}},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "旧名字",
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot, Updated: time.Now()}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1180, 860)
	tt.Frame()

	u.renameDraft = "旧名字"
	u.renameUp = true
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	br := u.modalBridges["rename"]
	if br == nil {
		t.Fatal("弹窗桥未创建")
	}
	if !tt.HasText("重命名对话") || !tt.HasText("取一个在列表里好认的名字。") {
		t.Fatalf("重命名弹窗未画出: %v", tt.Texts())
	}
	if info, ok := tt.AccessByRole(ui.RoleDialog, "重命名对话"); !ok || info.Bounds.W != 440 {
		t.Fatalf("弹窗宽度应为 440,得到 ok=%v %.0f", ok, info.Bounds.W)
	}
	if br.Builds != 1 {
		t.Fatalf("壳视图应只运行一次,实际 %d", br.Builds)
	}
	skips := br.Skips
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if br.Builds != 1 || br.Skips <= skips {
		t.Fatalf("等值帧重跑: builds=%d skips %d->%d", br.Builds, skips, br.Skips)
	}
	shotInternal(t, tt, "modal-rename-wide.png")
	tt.Resize(620, 860)
	tt.Frame()
	shotInternal(t, tt, "modal-rename-narrow.png")
	tt.Resize(1180, 860)
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if br.Builds != 1 {
		t.Fatalf("切深色重建了壳视图: builds=%d", br.Builds)
	}
	shotInternal(t, tt, "modal-rename-dark.png")
	u.App.Prefs.Theme = ""
	tt.Frame()

	// Esc 关闭写回宿主字段。
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.renameUp {
		t.Fatal("Esc 后 renameUp 应为 false")
	}
	// 取消按钮关闭。
	u.renameUp = true
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点取消失败: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.renameUp {
		t.Fatal("取消后 renameUp 应为 false")
	}
	// 确认执行重命名并关闭。
	u.renameDraft = "新名字"
	u.renameUp = true
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("重命名"); err != nil {
		t.Fatalf("点重命名失败: %v", err)
	}
	tt.Frame()
	if u.renameUp || a.Sessions[0].Title != "新名字" {
		t.Fatalf("确认后应改名并关闭: up=%v title=%q", u.renameUp, a.Sessions[0].Title)
	}
	if br.Builds != 1 {
		t.Fatalf("多次开合重建了壳视图: builds=%d", br.Builds)
	}
}
