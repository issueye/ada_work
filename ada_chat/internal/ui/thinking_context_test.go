package ui_test

// thinking_context_test.go 守批 S 界面:上下文 193K 时输入框上方
// 行内提示新开会话(不弹窗、不阻断),框内右下显示上下文百分比
// (框下整行用量已整删);宽/窄两档截图核对不挤叠。

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// thinkingContextApp 造 48 分钟那轮的用量形态:上下文开局 193K、
// 本轮输出 293K、思考 284K(占 97%)。
func thinkingContextApp(t *testing.T) *app.App {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}}
	a.Prefs.Providers = []app.Provider{{
		Models: []app.ModelSpec{{ID: "m1", ContextWindow: 1000000, Thinking: "max"}},
	}}
	s := a.Sessions[0]
	s.BotID = 1
	s.Title = "ftp 改 sftp"
	s.Messages = []*app.Message{
		{ID: 1, Role: app.RoleUser, Text: "把 ftp 改成 sftp", At: time.Now().Add(-48 * time.Minute)},
		{ID: 2, Role: app.RoleAssistant, Text: "已完成迁移。", At: time.Now().Add(-48 * time.Minute),
			Elapsed: 48 * time.Minute, ReasoningElapsed: 47 * time.Minute,
			Tools: []*app.ToolCall{{ID: "t1", Name: "edit_file", State: app.ToolDone}},
			Parts: []app.Part{
				{Kind: app.PartReasoning, Text: "先盘点调用点…"},
				{Kind: app.PartTool, ToolID: "t1"},
				{Kind: app.PartText, Text: "已完成迁移。"},
			}},
	}
	s.Usage = &app.Usage{
		InputTokens: 193000, OutputTokens: 293000, ReasoningTokens: 284000,
		CacheRead: 180000, LastInputTokens: 193000, LastCacheRead: 180000,
		ContextUsed: 193000, ContextWindow: 1000000, Model: "m1",
	}
	return a
}

func TestThinkingContextHintWideNarrow(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"thinking-context-wide.png", 1280, 860},
		{"thinking-context-narrow.png", 760, 860},
	} {
		a := thinkingContextApp(t)
		h := todoHost(t, a)
		u := ui.New(a)
		u.SetPlugins(h)
		tt := hostui.NewTester(u.Root(), tc.w, tc.h)
		tt.Frame()
		// 行内提示:占用量 + 建议 + 一键新开,不弹窗。
		waitText(t, tt, "上下文已用 193K / 1M(19%),新任务建议新开会话(旧会话保留),或摘要压缩当前会话继续;继续发送也可以,自动压缩按模型阈值触发。")
		waitText(t, tt, "新开会话")
		// 框内上下文百分比 + 过程行思考耗时占比;框下无缓存/用量行。
		if !tt.HasText("上下文 19%") {
			t.Fatalf("%s 框内应显示上下文 19%%: %v", tc.name, tt.Texts())
		}
		if tt.HasText("缓存命中") || tt.HasText("思考占输出") {
			t.Fatalf("%s 框下整行用量应已删除: %v", tc.name, tt.Texts())
		}
		waitText(t, tt, "已完成 · 用时 48 分钟 · 思考约 47 分钟(97%) · 1 个工具")
		if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); ok {
			t.Fatalf("%s 上下文提示不应弹窗", tc.name)
		}
		shot(t, tt, tc.name)
	}
}

func TestContextHintDismissAndNewSession(t *testing.T) {
	a := thinkingContextApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	waitText(t, tt, "上下文已用 193K / 1M(19%),新任务建议新开会话(旧会话保留),或摘要压缩当前会话继续;继续发送也可以,自动压缩按模型阈值触发。")

	// 忽略:提示消失,发送不受影响(输入框仍在)。
	if err := tt.Click("忽略"); err != nil {
		t.Fatalf("点忽略失败: %v", err)
	}
	tt.Frame()
	waitNoText(t, tt, "新任务建议新开会话")

	// 上下文再涨 5 万:重新提示;点新开会话切到新会话,旧会话保留。
	a.Sessions[0].Usage.ContextUsed = 250000
	tt.Frame()
	waitText(t, tt, "上下文已用 250K / 1M(25%),新任务建议新开会话(旧会话保留),或摘要压缩当前会话继续;继续发送也可以,自动压缩按模型阈值触发。")
	before := len(a.Sessions)
	if err := tt.Click("新开会话"); err != nil {
		t.Fatalf("点新开会话失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if len(a.Sessions) != before+1 {
		t.Fatalf("应新建一条会话: before=%d after=%d", before, len(a.Sessions))
	}
	// 夹具会话 id 与新会话可能撞号,只认形态:当前是空的新会话,
	// 旧会话(带 250K 用量)仍保留在列表里。
	if a.Current() == nil || len(a.Current().Messages) != 0 || a.Current().Usage != nil {
		t.Fatalf("应切到空的新会话: current=%+v", a.Current())
	}
	oldKept := false
	for _, sess := range a.Sessions {
		if sess.Usage != nil && sess.Usage.ContextUsed == 250000 {
			oldKept = true
		}
	}
	if !oldKept {
		t.Fatal("旧会话应保留")
	}
	waitNoText(t, tt, "新任务建议新开会话")
}

// TestContextHintHiddenBelowThreshold 守住阈值下不提示、生成中不提示。
func TestContextHintHiddenBelowThreshold(t *testing.T) {
	a := thinkingContextApp(t)
	a.Sessions[0].Usage.ContextUsed = 100000
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if tt.HasText("新任务建议新开会话") {
		t.Fatal("100K 未达阈值不应提示")
	}
	// 生成中即使超阈值也不提示,免得运行中途诱导切会话。
	a.Sessions[0].Usage.ContextUsed = 300000
	a.Sessions[0].Messages = append(a.Sessions[0].Messages,
		&app.Message{ID: 3, Role: app.RoleAssistant, Streaming: true, At: time.Now()})
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if tt.HasText("新任务建议新开会话") {
		t.Fatal("生成中不应提示新开会话")
	}
}
