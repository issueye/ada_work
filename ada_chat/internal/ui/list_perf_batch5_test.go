package ui

// 卡顿修复批5 基准:对话 300 行挂载(ui.List 虚拟化后只建
// 视口行)、任务 1000 行挂载、坏图片重复查询(负缓存)。
// 旧口径对照:对话全量建 300 行节点、任务全量建行、坏图
// 每帧读盘重试。

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

// BenchmarkChatMount300Rows 量打开 300 行重历史会话首帧挂载。
func BenchmarkChatMount300Rows(b *testing.B) {
	u := New(heavyHistoryApp(b))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt := hostui.NewTester(u.Root(), 1280, 900)
		tt.Frame()
		tt.Close()
	}
}

func taskHeavyApp(b testing.TB, tasks int) *app.App {
	b.Helper()
	b.Cleanup(app.SetStatePath(filepath.Join(b.TempDir(), "state.json")))
	now := time.Now()
	sess := &app.Session{
		ID: 10, BotID: 1, Title: "主会话", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeRobot, Updated: now,
	}
	for i := 0; i < tasks; i++ {
		details := fmt.Sprintf(`{"subagent":{"childSessionId":"child-%d","agent":"execute",`+
			`"description":"子任务 %d:核对模块并修复","status":"ok","model":"m1","steps":5,`+
			`"toolCalls":42,"startedAt":%q,"endedAt":%q}}`,
			i, i, now.Add(-time.Hour).Format(time.RFC3339),
			now.Add(-30*time.Minute).Format(time.RFC3339))
		sess.Messages = append(sess.Messages, &app.Message{
			ID: i + 1, Role: app.RoleAssistant, At: now.Add(-time.Hour),
			Tools: []*app.ToolCall{{
				ID: fmt.Sprintf("call-%d", i), Name: "subagent",
				State: app.ToolDone, Details: details,
			}},
		})
	}
	return &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: b.TempDir(), Icon: "bot", Color: "#5e6ad2"}},
		ActiveID: 10, Sessions: []*app.Session{sess},
	}
}

// BenchmarkTaskListMount1000 量打开 1000 任务列表首帧挂载。
func BenchmarkTaskListMount1000(b *testing.B) {
	u := New(taskHeavyApp(b, 1000))
	u.taskPage = true
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt := hostui.NewTester(u.Root(), 1280, 900)
		tt.Frame()
		tt.Close()
	}
}

// BenchmarkImageBadPathQuery 量坏图片路径每帧查询成本
// (负缓存后只查 map,不读盘)。
func BenchmarkImageBadPathQuery(b *testing.B) {
	dir := b.TempDir()
	bad := filepath.Join(dir, "missing.png")
	c := newImageCache(nil)
	c.get(bad, 640)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.get(bad, 640)
	}
	if _, _, reads := c.stats(); reads != 0 {
		b.Fatalf("不存在文件不应进解码: reads=%d", reads)
	}
}

// TestTaskListVirtualizedMount:1000 任务首帧只建视口行,
// 快照全量(滚动可达全部)。
func TestTaskListVirtualizedMount(t *testing.T) {
	u := New(taskHeavyApp(t, 1000))
	u.taskPage = true
	tt := hostui.NewTester(u.Root(), 1280, 900)
	defer tt.Close()
	tt.Frame()
	br := u.taskPageRetained
	if br == nil || br.Snap.Peek() == nil {
		t.Fatal("任务桥未创建")
	}
	if n := len(br.Snap.Peek().Flat); n < 1000 {
		t.Fatalf("快照应全量: flat=%d", n)
	}
	if br.rowBuilds >= 200 {
		t.Fatalf("List 应只挂载视口行: rowBuilds=%d total=1000", br.rowBuilds)
	}
}
