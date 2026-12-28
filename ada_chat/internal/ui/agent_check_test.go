package ui

// 批 D AGENT 轻核对界面：异常轮次一条折叠核对行（点开页内
// 展开证据），正常轮次静默；与统一继续按钮共存不双入口。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestAgentCheckFoldUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	m := &app.Message{
		ID: 3, Role: app.RoleAssistant, At: now.Add(-time.Minute),
		ExecMode: app.ExecModeAgent, Text: "改完了。",
		Tools: []*app.ToolCall{
			{ID: "t1", Name: "edit_file", State: app.ToolDone,
				Args: `{"path":"a.go","old":"x","new":"y"}`},
			{ID: "t2", Name: "subagent", State: app.ToolFailed,
				Args:    `{"agent":"explore","description":"安全护栏"}`,
				Details: `{"subagent":{"childSessionId":"child-1","status":"error"}}`},
		},
		Parts: []app.Part{{Kind: app.PartText, Text: "改完了。"}},
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "改 a.go", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeAgent, Updated: now,
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "改 a.go", At: now.Add(-2 * time.Minute)},
				m,
			},
		}},
	}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"核对", "有写入无验证 · 子任务失败 1 个", "展开",
		// 统一继续同一行：失败子会话续派一个主按钮+副文案。
		"续派失败子任务", "续派 1 个失败子会话",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("AGENT 异常轮次应显示 %q,实际: %q", want, texts)
		}
	}
	// 折叠默认不展开证据；点开页内展开，不弹窗。
	if strings.Contains(texts, "改动 1 个文件（a.go）无验证记录") {
		t.Fatalf("核对行默认应折叠证据,实际: %q", texts)
	}
	if err := tt.Click("展开核对"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"改动 1 个文件（a.go）无验证记录", "子任务失败：安全护栏"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("展开核对应显示证据 %q,实际: %q", want, texts)
		}
	}
	uiShot(t, tt, "agent-check-wide.png")
	// 窄窗同口径不挤叠。
	tt = hostui.NewTester(u.Root(), 700, 860)
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "有写入无验证") {
		t.Fatalf("窄窗应含核对行,实际: %q", texts)
	}
	uiShot(t, tt, "agent-check-narrow.png")

	// 正常轮次（写入+验证通过、无失败子任务）静默：无核对行无继续按钮。
	m.Tools = []*app.ToolCall{
		{ID: "t1", Name: "edit_file", State: app.ToolDone,
			Args: `{"path":"a.go","old":"x","new":"y"}`},
		{ID: "t3", Name: "run_shell", State: app.ToolDone,
			Args: `{"command":"go test ./..."}`, Result: "ok"},
	}
	tt = hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, notWant := range []string{"有写入无验证", "子任务失败", "续派失败子任务", "展开核对"} {
		if strings.Contains(texts, notWant) {
			t.Fatalf("AGENT 正常轮次应静默,不应显示 %q,实际: %q", notWant, texts)
		}
	}
}
