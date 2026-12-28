package ui_test

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestToolCardScrollsInternally 守住工具卡片的展开高度:内容再长也限制在
// 320 DIP 内,超出部分在卡片内部滚动(截图人工核对,测试保证能渲染出来)。
func TestToolCardScrollsInternally(t *testing.T) {
	a := baseApp(t)
	call := &app.ToolCall{
		ID: "call-1", Name: "http_request", Open: true, State: app.ToolDone,
		Args:   `{"url":"https://github.com/trending/go","prompt":"` + strings.Repeat("很长的参数需要折行,不能只看到前半截。", 12) + `"}`,
		Result: strings.Repeat("很长的结果行，需要在卡片内部滚动。\n", 400),
	}
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, At: time.Now(), Streaming: true,
		Parts: []app.Part{
			{Kind: app.PartReasoning, Text: "先想一想", Open: false},
			{Kind: app.PartTool, ToolID: call.ID},
		},
		Tools: []*app.ToolCall{call},
	}}

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	if _, ok := tt.Find("http_request"); !ok {
		t.Fatalf("工具卡片应渲染出来")
	}
	// 展开内容的第一行仍应可见(滚动容器里)。
	if _, ok := tt.Find("参数"); !ok {
		t.Fatalf("工具卡片展开后应显示参数区")
	}
	shot(t, tt, "tool-card-scroll.png")
}

// TestScrollToEndButton 守住「回到底部」浮动按钮:列表在末尾时隐藏,滚离末尾后出现,
// 点击后回到末尾并隐藏。
func TestScrollToEndButton(t *testing.T) {
	a := baseApp(t)
	now := time.Now()
	var msgs []*app.Message
	for i := 0; i < 14; i++ {
		msgs = append(msgs, &app.Message{
			ID: i + 1, Role: app.RoleAssistant, At: now,
			Parts: []app.Part{{Kind: app.PartText, Text: strings.Repeat("这是一段把对话撑高的正文。\n\n", 4)}},
		})
	}
	a.Sessions[0].Messages = msgs

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	if _, ok := tt.Find("回到底部"); ok {
		t.Fatalf("列表停在末尾时不应显示回到底部按钮")
	}

	// 向上滚一段(负 dy 看更早的消息),按钮应出现。
	tt.Scroll(500, 300, 0, -600)
	tt.Frame()
	rect, ok := tt.Find("回到底部")
	if !ok {
		t.Fatalf("滚离末尾后应出现回到底部按钮")
	}
	if center := rect.X + rect.W/2; center < 580 || center > 700 {
		t.Fatalf("回到底部按钮应在对话区水平居中, center=%.1f", center)
	}
	if footer, ok := tt.Find("发送"); ok && rect.Y+rect.H >= footer.Y {
		t.Fatalf("回到底部按钮应在输入框上方: button.bottom=%.1f footer.y=%.1f", rect.Y+rect.H, footer.Y)
	}
	shot(t, tt, "chat-scroll-button.png")

	// 点它:回到末尾,按钮消失。
	tt.ClickAt(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("回到底部"); ok {
		t.Fatalf("点击回到底部后按钮应隐藏")
	}
	shot(t, tt, "chat-scroll-bottom.png")
}

// TestTurnDoneCollapsesDetails 一轮结束后的视觉结果:工具参数/结果收起,
// 思考折成标题行,只有报告(正文)保持展开。
func TestTurnDoneCollapsesDetails(t *testing.T) {
	a := baseApp(t)
	call := &app.ToolCall{
		ID: "c1", Name: "run_shell", Open: true, State: app.ToolDone,
		Args: `{"program":"git"}`, Result: "ok",
	}
	now := time.Now()
	m := &app.Message{
		ID: 1, Role: app.RoleAssistant, At: now.Add(-2*time.Minute - 36*time.Second),
		Streaming: true, Text: "报告：已经完成",
		Parts: []app.Part{
			{Kind: app.PartReasoning, Text: "先想一想", Open: true},
			{Kind: app.PartTool, ToolID: call.ID},
			{Kind: app.PartText, Text: "报告：已经完成"},
		},
		Tools: []*app.ToolCall{call},
	}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{m}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 900, 760)
	tt.Frame()
	if _, ok := tt.Find("参数"); !ok {
		t.Fatalf("运行中展开的工具卡片应显示参数")
	}
	a.BotTurnDone(1, m.ID, "报告：已经完成")
	tt.Frame()
	// 折叠有动画:等它收完再看。
	for i := 0; i < 10 && tt.FramePending(); i++ {
		tt.Advance(120 * time.Millisecond)
		tt.Frame()
	}
	if _, ok := tt.Find("参数"); ok {
		t.Fatalf("一轮结束后工具参数应折叠")
	}
	if _, ok := tt.Find("报告：已经完成"); !ok {
		t.Fatalf("报告正文应保持可见")
	}
	// 过程折成一行:结果、耗时、工具数;工具卡片整行消失。
	summary := "已完成 · 用时 2 分 36 秒 · 1 个工具"
	if _, ok := tt.Find(summary); !ok {
		t.Fatalf("过程应折成一行 %q: %v", summary, tt.Texts())
	}
	if _, ok := tt.Find("run_shell"); ok {
		t.Fatalf("折起后工具卡片不应占行: %v", tt.Texts())
	}
	shot(t, tt, "chat-turn-done-collapsed.png")

	// 点这一行才展开过程;再点一次收起。
	if err := tt.Click(summary); err != nil {
		t.Fatalf("展开过程失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("run_shell"); !ok {
		t.Fatalf("展开后应看到工具卡片: %v", tt.Texts())
	}
	if err := tt.Click(summary); err != nil {
		t.Fatalf("收起过程失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("run_shell"); ok {
		t.Fatalf("再次收起后工具卡片应隐藏")
	}
}

// TestProcessTextAlignsWithRowText 守住展开后的对齐:中间段落缩进到与
// 工具/思考行的文字同一列,而不是贴在图标列下面。
func TestProcessTextAlignsWithRowText(t *testing.T) {
	a := baseApp(t)
	call := &app.ToolCall{ID: "c1", Name: "plugin_guide", State: app.ToolDone, Result: "ok"}
	paragraph := "能。我先看一下当前环境的插件规范和现有的插件，再给你准确的说法。"
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, At: time.Now().Add(-2 * time.Minute),
		Streaming: false, Elapsed: 2 * time.Minute,
		Parts: []app.Part{
			{Kind: app.PartReasoning, Text: "先确认插件规范"},
			{Kind: app.PartTool, ToolID: "c1"},
			{Kind: app.PartText, Text: paragraph},
			{Kind: app.PartText, Text: "按插件规范，这里应使用 TS 工具插件。"},
		},
		Tools: []*app.ToolCall{call},
	}}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1100, 900)
	tt.Frame()
	summary := "已完成 · 用时 2 分钟 · 1 个工具"
	if err := tt.Click(summary); err != nil {
		t.Fatalf("展开过程失败: %v", err)
	}
	tt.Frame()

	sumRect, ok := tt.Find(summary)
	if !ok {
		t.Fatalf("汇总行不见了: %v", tt.Texts())
	}
	rowRect, ok := tt.Find("思考过程")
	if !ok {
		t.Fatalf("思考行不见了: %v", tt.Texts())
	}
	parRect, ok := tt.Find(paragraph)
	if !ok {
		t.Fatalf("中间段落不见了: %v", tt.Texts())
	}
	// 列布局:行内边距 10 + 图标槽 14 + 间距 6 = 30。
	const indent = 30
	if d := parRect.X - rowRect.X; d < indent-0.5 || d > indent+0.5 {
		t.Fatalf("段落应与行文字同列: row.x=%.1f paragraph.x=%.1f", rowRect.X, parRect.X)
	}
	if d := parRect.X - sumRect.X; d < indent-0.5 || d > indent+0.5 {
		t.Fatalf("段落应与汇总行文字同列: summary.x=%.1f paragraph.x=%.1f", sumRect.X, parRect.X)
	}
}
