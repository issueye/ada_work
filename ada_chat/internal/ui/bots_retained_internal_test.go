package ui

// 批 E 第四轮机器人弹窗真保留式守卫:表单视图打开时只建一次、
// 等值帧零重跑、切页不重建整表;宽/窄/深色截图经
// ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestBotDialogRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Workspace: t.TempDir()}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openBotDialog()
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	dialogFrame(tt)
	br := u.botDialogRetained
	if br == nil {
		t.Fatal("机器人弹窗桥未创建")
	}
	if !tt.HasText("角色模板") || !tt.HasText("工作目录") {
		t.Fatalf("表单未画出: %v", tt.Texts())
	}
	built, skips := br.Builds, br.Skips
	for range 5 {
		tt.Frame()
	}
	if br.Builds != built {
		t.Fatalf("等值帧不应重建表单: builds=%d→%d", built, br.Builds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d→%d", skips, br.Skips)
	}
	shotInternal(t, tt, "bot-dialog-retained-wide.png")
	// 切到环境变量页:只重建右栏,整表不重建;添加变量行出现。
	if err := tt.Click("环境变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("添加变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(u.botEnvRows) != 1 {
		t.Fatalf("添加变量应加一行,实际 %d", len(u.botEnvRows))
	}
	if br.Builds != built {
		t.Fatalf("切页/加行不应重建整表: builds=%d→%d", built, br.Builds)
	}
	shotInternal(t, tt, "bot-dialog-retained-env.png")
	tt.Resize(640, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "bot-dialog-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "bot-dialog-retained-dark.png")
}
