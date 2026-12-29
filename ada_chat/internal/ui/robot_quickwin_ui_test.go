package ui

// 批 A 快赢 UI:顶栏「看板」直达、侧栏「记忆」行、右键「记忆块」
// 预选(经 openMemoryPageForBot);批1 后 Ack/过程只在详情弹窗。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestRobotQuickWinEntries(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "甲", Workspace: t.TempDir(), Icon: "bot", Color: "#62626a"},
			{ID: 2, Name: "乙", Workspace: t.TempDir(), Icon: "bot", Color: "#62626a"},
		},
		ActiveID: 10,
		Sessions: []*app.Session{{
			ID: 10, BotID: 1, Title: "主会话", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 11, Role: app.RoleUser, Text: "修托盘", At: now},
				{ID: 12, Role: app.RoleAssistant, At: now, ExecMode: app.ExecModeRobot,
					Elapsed: 3 * time.Minute,
					Ack:     "收到。目标：修托盘；交付：改动落盘；验收：测试通过。后台推进，做完逐项汇报。",
					Report:  &app.ExecReport{Conclusion: "已修复", Qualifier: "改动 1 个文件"},
					Tools:   []*app.ToolCall{{Name: "edit_file", State: app.ToolDone}},
				},
			},
		}},
	}
	if _, err := a.AppendMemoryBlock(2, app.BlockUser, "乙的专属记忆", "用户", 5, ""); err != nil {
		t.Fatal(err)
	}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 顶栏看板 + 侧栏记忆行都在。
	for _, want := range []string{"看板", "记忆", "任务"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("应显示入口 %q,实际: %q", want, texts)
		}
	}
	// 批1 极简:完成后对话区只剩结论,先回复/过程/用时进详情。
	if !strings.Contains(texts, "已修复") {
		t.Fatalf("完成后对话区应留结论: %q", texts)
	}
	for _, gone := range []string{"先回复已折叠", "查看过程", "用时 3 分钟", "后台推进"} {
		if strings.Contains(texts, gone) {
			t.Fatalf("对话区不应再有 %q: %q", gone, texts)
		}
	}
	openTurnDetailPanel(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	// 弹窗宽档过程默认展开;窄档折叠时点开。
	if tt.HasText("展开过程") {
		if err := tt.Click("展开过程"); err != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "先回复") ||
		!strings.Contains(texts, "后台推进") || !strings.Contains(texts, "全量过程") {
		t.Fatalf("一级详情应含先回复与全量过程: %q", texts)
	}
	if err := tt.Click("关闭轮次详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	// 顶栏看板直达当前机器人看板页。
	if err := tt.Click("看板"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "看板 · 甲") {
		t.Fatalf("顶栏看板应直达甲的看板: %q", texts)
	}
	// 右键「记忆块」直达预选:预选乙,块内容是乙的。
	u.openMemoryPageForBot(2)
	if u.memBotID != 2 {
		t.Fatalf("记忆块应预选乙: memBotID=%d", u.memBotID)
	}
	tt = hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "乙的专属记忆") {
		t.Fatalf("预选后应显示乙的记忆块: %q", texts)
	}
	// 侧栏记忆行同口径打开(默认预选当前会话机器人)。
	u.memoryPage = false
	tt = hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	if err := tt.Click("记忆"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !u.memoryPage {
		t.Fatal("侧栏记忆行应打开记忆页")
	}
}
