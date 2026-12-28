package ui

import (
	"github.com/egoist/mygo/ui"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// TestFinishedTurnWithInjectedContextRendersFinalMarkdown 守住真实会话里的一种
// 完成态:回答前面有两段 PartContext(工具索引/当前时间),最终只展开 Markdown 汇报。
// 这类消息在流式结束前走 messageBody,结束后切到 processSummary + finalText。
// 用户态曾报告 finalText -> lobe markdown.Markdown 的 o.Theme.FontSize 空指针;
// 现在改由本地 renderMarkdown -> MyGo markdown.View/Stream 渲染,本用例走完
// 上下文注入 → 正文增量 → BotTurnDone → 展开/折叠过程的真实生命周期。
func TestFinishedTurnWithInjectedContextRendersFinalMarkdown(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	const answer = "你好！我是你的机器人助手，有什么可以帮你的吗？\n\n" +
		"我可以帮你做这些事：\n\n" +
		"- **写代码 / 读文件**：读写工作区里的文件、跑命令、搜索代码\n" +
		"- **查资料**：联网搜索、抓取网页内容\n" +
		"- **看屏幕**：截图看当前界面（需要授权）\n" +
		"- **干活儿编排**：多步骤任务建计划、后台跑任务、定时任务（每天/每小时重复）\n" +
		"- **多机器人协作**：派活给别的机器人、开协作\n" +
		"- **记忆**：记住你的偏好和事实，以后用得上\n\n" +
		"直接说需求就行，比如「帮我查一下 XX」「看看这个项目目录的结构」「每天早上 9 点提醒我…」。"
	now := time.Now()
	msg := &app.Message{
		ID: 33, Role: app.RoleAssistant, At: now, Streaming: true,
		Parts: []app.Part{
			{Kind: app.PartContext, Text: "工具索引", Detail: "【工具索引】\n以下工具按需加载。"},
			{Kind: app.PartContext, Text: "当前时间", Detail: "## 当前时间\n2026-12-14 20:24 星期一 UTC+08:00"},
		},
	}
	a := &app.App{
		ActiveID: 1,
		Prefs:    app.Prefs{Theme: "light", Accent: "amber", Onboarded: true},
		Bots:     []*app.Bot{{ID: 2, Name: "小A", Workspace: t.TempDir()}},
		Sessions: []*app.Session{{
			ID: 1, BotID: 2, Title: "你好", Updated: now,
			Messages: []*app.Message{
				{ID: 32, Role: app.RoleUser, At: now.Add(-time.Minute), Text: "你好"},
				msg,
			},
		}},
	}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("工具索引") || !tt.HasText("当前时间") {
		t.Fatalf("流式阶段过程没有渲染: %v", tt.Texts())
	}
	// 真实事件顺序:注入上下文先到 → 正文增量到达 → BotTurnDone 收尾。
	a.BotDelta(2, msg.ID, "你好！")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	a.BotDelta(2, msg.ID, "我是你的机器人助手，有什么可以帮你的吗？")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	a.BotTurnDone(2, msg.ID, answer)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("你好！我是你的机器人助手，有什么可以帮你的吗？") {
		t.Fatalf("最终 Markdown 汇报没有渲染: %v", tt.Texts())
	}
	if !tt.HasText("已完成") {
		t.Fatalf("过程摘要应折叠显示: %v", tt.Texts())
	}
	// 展开过程再收起,确认两种结构来回切换后 Markdown 的本地状态仍然有效。
	clickProcessSummary(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	clickProcessSummary(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("你好！我是你的机器人助手，有什么可以帮你的吗？") {
		t.Fatal("过程再次折叠后最终 Markdown 汇报消失了")
	}
}

// clickProcessSummary 点击「已完成 · 用时 …」过程摘要行;其可访问名称带有
// 耗时等动态后缀,所以按角色 + 前缀定位按钮中心。
func clickProcessSummary(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleButton && strings.HasPrefix(a.Name, "已完成") {
			tt.ClickAt(a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2)
			return
		}
	}
	t.Fatalf("找不到过程摘要按钮: %+v", tt.AccessAll())
}
