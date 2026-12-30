package ui_test

// 设计稿批 2:侧栏层级(引导线+缩进、AGENT 小标、选中条、未读
// 徽标)、输入区上下文去重、窄窗图标轨。夹具按设计稿造:机器人
// 「程序员」下主会话/旁聊(含 AGENT 旁聊与长标题)、收件箱未读 2、
// 上下文 2%;宽/窄截图经 ADA_CHAT_SHOT_DIR 落 design-impl-*.png。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func designApp(t *testing.T) *app.App {
	t.Helper()
	a := baseApp(t)
	a.Prefs.Name = "老板"
	a.Prefs.EnterToSend = true
	// Tester 时钟从 Unix(1_000_000) 起走,夹具时间相对它才有相对时间。
	now := time.Unix(1_000_000, 0)
	a.Bots = []*app.Bot{{
		ID: 1, Name: "程序员", Icon: "code", Color: "#13c2c2",
		Workspace: t.TempDir(), State: app.BotRunning,
	}}
	a.Sessions = []*app.Session{
		{
			ID: 1, BotID: 1, Title: "分析【ada_kaki】", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Unread: 1, Updated: now.Add(-3 * time.Minute),
		},
		{
			ID: 2, BotID: 1, Title: "你好", Kind: app.SessionKindSide,
			ExecMode: app.ExecModeRobot, Updated: now.Add(-3 * time.Minute),
			Usage: &app.Usage{ContextUsed: 20000, ContextWindow: 1000000, Model: "deepseek-flash-1214"},
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "你好", At: now.Add(-4 * time.Minute)},
				{ID: 2, Role: app.RoleAssistant, At: now.Add(-4 * time.Minute),
					Text:  "你好。这次就是打个招呼，我会先看一下上次留下的任务工作台记录，确认有没有需要接着做的事，然后直接回复你，不动任何文件。",
					Parts: []app.Part{{Kind: app.PartText, Text: "你好。这次就是打个招呼，我会先看一下上次留下的任务工作台记录，确认有没有需要接着做的事，然后直接回复你，不动任何文件。"}}},
			},
		},
		{
			ID: 3, BotID: 1, Title: "摘要·分析【ada_kaki 汇报去重与侧栏层级】", Kind: app.SessionKindSide,
			ExecMode: app.ExecModeAgent, Updated: now.Add(-22 * time.Hour),
		},
		{
			ID: 4, BotID: 1, Title: "安装技能【https://example.com/skills/very-long-name】", Kind: app.SessionKindSide,
			ExecMode: app.ExecModeAgent, Updated: now.Add(-24 * time.Hour),
		},
	}
	a.ActiveID = 2
	// 待汇报条目挂未读徽标(批 A:已汇报条目清徽标);关主动通知
	// 免得每帧 WakeMailboxConsumers 把它们汇报掉、徽标随之清零。
	a.Prefs.InboxNotifyOff = true
	a.Inbox = []*app.InboxEntry{
		{ID: 1, Kind: app.InboxDone, BotID: 1, Title: "子任务完成", At: now},
		{ID: 2, Kind: app.InboxOutput, BotID: 1, Title: "关键产出", At: now},
	}
	return a
}

// TestSidebarHierarchyDesign 守住宽侧栏层级:主会话/旁聊分组、
// 机器人模式不打标而 AGENT 带小标、任务运行中计数徽标、长标题不挤时间。
func TestSidebarHierarchyDesign(t *testing.T) {
	a := designApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	if err := tt.Click("展开会话"); err != nil {
		t.Fatalf("展开机器人会话失败: %v", err)
	}
	tt.Frame()

	for _, want := range []string{"机器人", "程序员", "主会话", "旁聊", "任务", "插件", "老板"} {
		if !tt.HasText(want) {
			t.Fatalf("宽侧栏缺少 %q: %v", want, tt.Texts())
		}
	}
	// 机器人模式默认不打标:「机器人」只在新建分段与分组名各
	// 出现一次;AGENT 在分段一处 + 旁聊两条各带一个小标。
	if got := countText(tt, "机器人"); got != 2 {
		t.Fatalf("「机器人」只应在分段与分组名各出现一次,实际 %d 次: %v", got, tt.Texts())
	}
	if got := countText(tt, "AGENT"); got != 3 {
		t.Fatalf("AGENT 应为分段一处+小标 2 个,实际 %d: %v", got, tt.Texts())
	}
	// 任务徽标报运行中计数:本夹具无运行中子代理,不显徽标
	// (未读计数在任务页「通知与里程碑」入口)。
	if got := countText(tt, "2"); got != 0 {
		t.Fatalf("无运行中任务不应显计数徽标,实际 %d: %v", got, tt.Texts())
	}
	// 会话行缩进在机器人行内侧,分组头在机器人行与会话之间。
	bot, ok := tt.Access("程序员")
	if !ok {
		t.Fatal("机器人行应可访问")
	}
	main, ok := tt.Access("分析【ada_kaki】")
	if !ok {
		t.Fatal("主会话行应可访问")
	}
	if main.Bounds.X <= bot.Bounds.X || main.Bounds.Y <= bot.Bounds.Y {
		t.Fatalf("主会话应缩进在机器人下: bot=%+v main=%+v", bot.Bounds, main.Bounds)
	}
	// 长标题行不越出侧栏(240),时间仍在行内。
	long, ok := tt.Access("安装技能【https://example.com/skills/very-long-name】")
	if !ok {
		t.Fatal("长标题会话行应可访问")
	}
	if long.Bounds.X+long.Bounds.W > 248 {
		t.Fatalf("长标题行越出侧栏: %+v", long.Bounds)
	}
	if !tt.HasText("1天") {
		t.Fatalf("长标题行的时间应保留: %v", tt.Texts())
	}
	shot(t, tt, "design-impl-wide.png")
}

// TestComposerContextDedup 守住输入区去重:上下文只在框内右下
// 出现一次,框下无整行用量/缓存行,附件与 Enter 提示保留,
// footer 只留版本+五件同批(无缓存/上下文)。
func TestComposerContextDedup(t *testing.T) {
	a := designApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()

	ctxCount := 0
	for _, s := range tt.Texts() {
		if strings.Contains(s, "上下文") {
			ctxCount++
			if !strings.Contains(s, "上下文 2%") || !strings.Contains(s, "Enter 发送") {
				t.Fatalf("上下文应与 Enter 发送同行: %q", s)
			}
		}
		if strings.Contains(s, "缓存命中") || strings.Contains(s, "本轮累计") {
			t.Fatalf("框下整行用量应已删除,仍有 %q", s)
		}
	}
	if ctxCount != 1 {
		t.Fatalf("上下文只应出现一次,实际 %d: %v", ctxCount, tt.Texts())
	}
	if !tt.HasText("图片") {
		t.Fatalf("图片按钮应保留: %v", tt.Texts())
	}
	if _, ok := tt.Access("指令"); !ok {
		t.Fatal("+ 指令按钮应保留")
	}
	// 版本文案随构建戳变化,只要求 footer 有 ada_chat 版本行。
	found := false
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "ada_chat ") {
			found = true
		}
	}
	if !found {
		t.Fatalf("footer 应留版本行: %v", tt.Texts())
	}
}

// TestSidebarRailNarrow 守住窄窗图标轨:760 宽时侧栏收成约 56px,
// 图标入口齐全(新建/机器人/搜索/任务/插件/用户),完整侧栏
// 文字不出现,主区不被挤叠;搜索浮层可开。
func TestSidebarRailNarrow(t *testing.T) {
	a := designApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 760, 900)
	tt.Frame()

	for _, label := range []string{"新建机器人", "程序员", "搜索对话", "任务", "插件", "老板"} {
		info, ok := tt.Access(label)
		if !ok {
			t.Fatalf("图标轨缺少入口 %q", label)
		}
		if info.Bounds.X+info.Bounds.W > 64 {
			t.Fatalf("图标轨入口 %q 越出约 56px 轨: %+v", label, info.Bounds)
		}
	}
	// 完整侧栏的分组/会话文字不出现(主区标题「你好」除外)。
	for _, gone := range []string{"主会话", "旁聊", "分析【ada_kaki】"} {
		if countText(tt, gone) != 0 {
			t.Fatalf("窄窗不应出现完整侧栏文字 %q: %v", gone, tt.Texts())
		}
	}
	// 运行中计数徽标口径同宽栏:无运行中不显。
	if got := countText(tt, "2"); got != 0 {
		t.Fatalf("图标轨无运行中不应显计数徽标,实际 %d: %v", got, tt.Texts())
	}
	// 主区输入框在轨右侧,不挤叠。
	if _, ok := tt.Access("给 程序员 发消息"); !ok {
		t.Fatalf("窄窗主区输入框应可访问: %v", tt.Texts())
	}
	shot(t, tt, "design-impl-narrow.png")

	// 点搜索图标开单层浮层,能看到会话结果。
	if err := tt.Click("搜索对话"); err != nil {
		t.Fatalf("点图标轨搜索失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("分析【ada_kaki】") {
		t.Fatalf("搜索浮层应列出会话: %v", tt.Texts())
	}
	shot(t, tt, "design-impl-narrow-search.png")
}
