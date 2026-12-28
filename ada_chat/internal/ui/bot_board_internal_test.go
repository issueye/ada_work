package ui

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// TestBotBoardPage:看板新布局——chips 切换、空状态一行、步骤一行
// 证据折叠、其他会话紧凑行,窄窗不挤叠、弹窗深度 0。
func TestBotBoardPage(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	sessions := []*app.Session{{
		ID: 1, BotID: 1, Title: "ftp 改 sftp", Updated: now,
		Todo: &app.Todo{Title: "迁移", Steps: []app.TodoStep{
			{ID: "s1", Content: "盘点 ftp 调用点", Status: "completed", Acceptance: "清单齐全", Evidence: "search_files 12 处", BriefRefs: []string{"A1", "D1"}},
			{ID: "s2", Content: "改传输层", Status: "completed", Acceptance: "sftp 连通", Evidence: "已连通"},
		}},
		Messages: []*app.Message{{Role: app.RoleAssistant, Streaming: true, Tools: []*app.ToolCall{
			{Name: "subagent", State: app.ToolDone, Details: `{"subagent":{"childSessionId":"c1","agent":"explore","description":"盘点调用点","status":"done","toolCalls":9}}`},
			{Name: "edit_file", State: app.ToolFailed},
			{Name: "edit_file", State: app.ToolFailed},
		}}},
		Usage: &app.Usage{InputTokens: 12000, OutputTokens: 800, ContextUsed: 60000, ContextWindow: 200000},
	}}
	for i := 2; i <= 7; i++ {
		sessions = append(sessions, &app.Session{
			ID: i, BotID: 1, Title: fmt.Sprintf("会话%d", i),
			Updated: now.Add(-time.Duration(i) * time.Hour),
			Todo: &app.Todo{Steps: []app.TodoStep{
				{ID: "s1", Content: "做事", Status: "completed"},
			}},
		})
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		Sessions: sessions,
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
		tt := hostui.NewTester(u.Root(), tc.w, tc.h)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		// 设计稿行式:meta 合并一行(含计划计数)、完成单行行式、
		// 任务图一行式、子代理紧凑行;窄窗隐藏契约引用。
		want := []string{
			"看板 · 程序员", "全部 7", "完成 2",
			"盘点 ftp 调用点", "证据 ›", "其他会话",
			"子任务任务图 · 1", "已完成 · 第1轮",
			"子代理 · 1", "盘点调用点", "9 工具", "子会话 ›",
			"工具 3 次 · 失败 2 · 连错 2 · 最近 edit_file · 上下文 30% · 本轮入 12k/出 800 token · 待办 0 · 进行 0 · 阻塞 0",
			"展开其余 2 个会话",
		}
		if tc.w >= 900 {
			want = append(want, "契约 A1·D1")
		}
		for _, want := range want {
			if _, ok := tt.Find(want); !ok {
				t.Fatalf("%s 应显示 %q,实际文本: %q", tc.name, want, tt.Texts())
			}
		}
		// 证据默认折叠:验收/证据全文不占屏。
		if _, ok := tt.Find("清单齐全"); ok {
			t.Fatalf("%s 证据应默认折叠", tc.name)
		}
		if _, ok := tt.AccessByRole(ui.RoleDialog, ""); ok {
			t.Fatalf("%s 看板不应弹窗", tc.name)
		}
		uiShot(t, tt, tc.name)
	}
	// 展开证据:页内展开验收/证据,不弹窗。
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("展开证据"); err != nil {
		t.Fatalf("点展开证据失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"清单齐全", "search_files 12 处", "收起 ‹"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("展开后应显示 %q,实际文本: %q", want, tt.Texts())
		}
	}
	// chips 切到「全部」:只剩紧凑行,无详情步骤。
	if err := tt.Click("全部 7"); err != nil {
		t.Fatalf("点全部 chip 失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("盘点 ftp 调用点"); ok {
		t.Fatal("全部视图不应显示详情步骤")
	}
	if _, ok := tt.Find("展开其余 3 个会话"); !ok {
		t.Fatalf("全部视图应折叠紧凑行,实际文本: %q", tt.Texts())
	}
	// 行内留言纠偏入口:切回详情后点开出现输入与注入按钮(弹窗深度 0)。
	u.boardSelSession = 1
	tt.Frame()
	if err := tt.Click("留言纠偏"); err != nil {
		t.Fatalf("点留言纠偏失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("注入"); !ok {
		t.Fatal("应出现行内注入按钮")
	}
}
