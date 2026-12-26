package ui

import (
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// 指令面板:附件旁「+」点开单层浮层,首个指令「摘要」;
// 键盘上下/回车/Esc 可达,窄窗不挤叠;执行切旁聊不污染主会话。
func TestCommandPanelUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		ActiveID: -1,
		Sessions: []*app.Session{{
			ID: -1, BotID: 1, Title: "分析 ada_kaki", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: -2, Role: app.RoleUser, Text: "升级 mygo", At: now},
				{ID: -3, Role: app.RoleAssistant, Text: "已升级并推送", At: now},
			},
		}},
	}
	u := New(a)
	for _, tc := range []struct {
		name string
		w, h int
	}{{"cmd-panel-wide.png", 1280, 860}, {"cmd-panel-narrow.png", 700, 860}} {
		tt := mui.NewTester(u.Root, tc.w, tc.h)
		tt.Frame()
		if err := tt.Click("指令"); err != nil {
			t.Fatalf("%s 点 +: %v", tc.name, err)
		}
		tt.Frame()
		if !u.cmdPanelUp {
			t.Fatalf("%s 面板应打开", tc.name)
		}
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"指令", "摘要", "在旁聊生成当前会话摘要，不影响主会话", "Enter 执行"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 面板应显示 %q,实际: %q", tc.name, want, texts)
			}
		}
		uiShot(t, tt, tc.name)
		// Esc 关闭。
		tt.Key(0, mui.KeyEscape)
		tt.Frame()
		if u.cmdPanelUp {
			t.Fatalf("%s Esc 应关闭面板", tc.name)
		}
	}

	// 键盘:打开后上下不越界,回车执行摘要切旁聊。
	tt := mui.NewTester(u.Root, 1280, 860)
	tt.Frame()
	if err := tt.Click("指令"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, mui.KeyDown)
	tt.Frame()
	tt.Key(0, mui.KeyUp)
	tt.Frame()
	if u.cmdSel != 0 {
		t.Fatalf("单指令上下不应越界,sel=%d", u.cmdSel)
	}
	tt.Key(0, mui.KeyEnter)
	tt.Frame()
	if u.cmdPanelUp {
		t.Fatal("回车执行后面板应关闭")
	}
	if a.ActiveID == -1 {
		t.Fatal("摘要应切到旁聊")
	}
	if side := a.Current(); side == nil || !side.IsSideSession() {
		t.Fatalf("当前应为摘要旁聊: %+v", side)
	}
	if len(a.SessionByID(-1).Messages) != 2 {
		t.Fatal("主会话不应被污染")
	}
}
