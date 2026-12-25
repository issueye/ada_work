package ui

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// TestBotBoardPage 批 M:看板整页渲染 plan 四列/监听/工具健康,窄窗堆叠不挤叠。
func TestBotBoardPage(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{
		Bots: []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "ftp 改 sftp", Updated: time.Now(),
			Todo: &app.Todo{Title: "迁移", Steps: []app.TodoStep{
				{Content: "盘点 ftp 调用点", Status: "completed", Acceptance: "清单齐全", Evidence: "search_files 12 处"},
				{Content: "改传输层", Status: "in_progress", Acceptance: "sftp 连通"},
				{Content: "等测试服务器", Status: "blocked"},
				{Content: "写文档", Status: "pending"},
			}},
			Messages: []*app.Message{{Role: app.RoleAssistant, Streaming: true, Tools: []*app.ToolCall{
				{Name: "subagent", State: app.ToolDone, Details: `{"subagent":{"childSessionId":"c1","agent":"explore","description":"盘点调用点","status":"done","toolCalls":9}}`},
				{Name: "edit_file", State: app.ToolFailed},
				{Name: "edit_file", State: app.ToolFailed},
			}}},
			WatchEvents: []app.BotWatchEvent{{At: time.Now(), Level: "warning", Text: "工具连错,已注入纠正"}},
			Usage:       &app.Usage{InputTokens: 12000, OutputTokens: 800, ContextUsed: 60000, ContextWindow: 200000},
		}},
	}
	u := New(a)
	u.openBotBoard(1)
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"bot-board-wide.png", 1280, 860},
		{"bot-board-narrow.png", 760, 860},
	} {
		tt := mui.NewTester(u.Root, tc.w, tc.h)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		for _, want := range []string{"看板 · 程序员", "待办", "进行", "阻塞", "完成", "验收: 清单齐全", "证据: search_files 12 处", "监听事件", "子代理", "工具 3 次 · 失败 2 · 连错 2 · 最近 edit_file · 上下文 30% · 本轮入 12000 / 出 800 token"} {
			if _, ok := tt.Find(want); !ok {
				t.Fatalf("%s 应显示 %q,实际文本: %q", tc.name, want, tt.Texts())
			}
		}
		if _, ok := tt.AccessByRole(mui.RoleDialog, ""); ok {
			t.Fatalf("%s 看板不应弹窗", tc.name)
		}
		uiShot(t, tt, tc.name)
	}
	// 行内留言纠偏入口:点开后出现输入与注入按钮(弹窗深度 0)。
	tt := mui.NewTester(u.Root, 1280, 860)
	tt.Frame()
	if err := tt.Click("留言纠偏"); err != nil {
		t.Fatalf("点留言纠偏失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("注入"); !ok {
		t.Fatal("应出现行内注入按钮")
	}
}
