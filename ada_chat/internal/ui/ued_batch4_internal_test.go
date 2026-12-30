package ui

// UED 批4 视觉对齐守卫:弹窗高度按内容自适应收缩(不再
// 固定 760 下半空白)、状态条悬浮显隐不挤压正文。气泡/
// 四级字/身份色断言在 design 与 bots_theme 测试。

import (
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestUEDCapsModalShrinksToContent(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots: []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(),
			Icon: "bot", Color: "#5e6ad2", State: app.BotRunning,
			Caps: &app.Capabilities{
				Tools:   []string{"read_file"},
				Plugins: []string{"fs-local"},
				ToolDetails: []app.CapTool{
					{Name: "read_file", Summary: "读取工作区文件", ReadOnly: true},
				},
			}}},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "主会话",
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot,
			Updated: now}},
	}
	u := New(a)
	u.openCaps()
	u.capsTab = 1
	tt := hostui.NewTester(u.Root(), 1500, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	top, ok := tt.Find("能力")
	if !ok {
		t.Fatalf("能力弹窗标题未画出: %v", tt.Texts())
	}
	bottom, ok := tt.Find("工具由 agent 在 RPC hello 里报告；机器人没启动时计数显示「—」，不假装 0。工具无禁用开关。")
	if !ok {
		t.Fatalf("能力弹窗尾注未画出: %v", tt.Texts())
	}
	// 内容只有一行工具:标题到尾注应远小于旧固定高 760
	// 的内容区(约 700),证明面板按内容收缩、无 45% 空白。
	if span := bottom.Y + bottom.H - top.Y; span > 520 {
		t.Fatalf("能力弹窗未按内容收缩: 标题到尾注 %.0fpx", span)
	}
}

func TestUEDStatusBarOverlayDoesNotShiftBody(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	// 长历史填满视口:正文顶锚定,状态条若进布局会把
	// 首条消息顶下 32px,悬浮则纹丝不动。
	msgs := []*app.Message{}
	for i := 0; i < 30; i++ {
		msgs = append(msgs,
			&app.Message{ID: 100 + i*2, Role: app.RoleUser,
				Text: "历史问题", At: now},
			&app.Message{ID: 101 + i*2, Role: app.RoleAssistant,
				Text: "历史回答。", At: now,
				ExecMode: app.ExecModeRobot})
	}
	msgs[0].Text = "首条历史问题"
	sess := &app.Session{
		ID: 1, BotID: 1, Title: "长会话", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeRobot, Updated: now, Messages: msgs,
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir()}},
		ActiveID: 1, Sessions: []*app.Session{sess},
	}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	// 滚到顶锚定首条,排除底锚定下流式行高差的干扰。
	tt.Scroll(640, 400, 0, -100000)
	tt.Frame()
	idle, ok := tt.Find("首条历史问题")
	if !ok {
		t.Fatalf("首条消息未画出: %v", tt.Texts())
	}
	// 最新轮转执行中:状态条出现。
	last := sess.Messages[len(sess.Messages)-1]
	last.Streaming = true
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !tt.HasText("停止本轮") {
		t.Fatalf("执行中应有悬浮状态条: %v", tt.Texts())
	}
	tt.Scroll(640, 400, 0, -100000)
	tt.Frame()
	running, ok := tt.Find("首条历史问题")
	if !ok {
		t.Fatalf("执行中首条消息未画出: %v", tt.Texts())
	}
	if running.Y != idle.Y {
		t.Fatalf("状态条显隐挤压正文: 空闲 y=%.1f 执行中 y=%.1f",
			idle.Y, running.Y)
	}
}
