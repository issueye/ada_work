package ui

// 工作台停靠面板守卫(设计稿批2):宽窗停靠入流、窄窗全宽
// 抽屉、头部打开目录/关闭、路径行、四页签点标记、deliverable
// 默认 Markdown 渲染与原文切换、复制/打开文件、底栏元信息。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func workbenchPanelApp(t *testing.T) (*app.App, string) {
	t.Helper()
	isolateStatePath(t)
	ws := t.TempDir()
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: ws, Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "整理", At: now},
				{ID: 3, Role: app.RoleAssistant, At: now,
					ExecMode: app.ExecModeRobot,
					Report:   &app.ExecReport{Conclusion: "已完成。"}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	dir := a.TaskWorkbenchDir(1, 1)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"plan.md":        "# 计划\n\n目标：整理\n",
		"notes.md":       "# 过程笔记\n\n已定位根因，待确认口径。\n",
		"errors.md":      "# 错误与绕法\n\n<!-- 种子 -->\n",
		"deliverable.md": "# 工作会话摘要\n\n本轮结论与遗留事项汇总。\n\n## 已完成\n\n- 梳理会话上下文\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name),
			[]byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return a, dir
}

func TestWorkbenchHasContent(t *testing.T) {
	if workbenchHasContent("# 标题\n\n<!-- 种子注释 -->\n") {
		t.Fatal("种子模板不应标有内容")
	}
	if !workbenchHasContent("# 标题\n\n正文一行\n") {
		t.Fatal("有正文应标有内容")
	}
	if workbenchHasContent("") {
		t.Fatal("空文件不应标有内容")
	}
}

func TestWorkbenchDockedPanel(t *testing.T) {
	a, dir := workbenchPanelApp(t)
	u := New(a)
	u.workbenchOpen = true
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	snap := u.chatShellRetained.snap()
	if !snap.WorkbenchDocked || snap.WorkbenchNarrow {
		t.Fatalf("宽窗应停靠入流: docked=%v narrow=%v",
			snap.WorkbenchDocked, snap.WorkbenchNarrow)
	}
	if snap.WorkbenchFile != "deliverable.md" {
		t.Fatalf("默认页签应 deliverable: %q", snap.WorkbenchFile)
	}
	// notes 有内容点标记,errors 种子不标,plan 恒不标。
	marks := map[string]bool{}
	for _, f := range snap.Workbench {
		marks[f.Name] = f.HasContent
	}
	if !marks["notes.md"] || marks["errors.md"] || marks["plan.md"] {
		t.Fatalf("页签点标记口径不对: %v", marks)
	}
	for _, want := range []string{
		"任务工作台", "打开目录 ↗", "关闭",
		"plan", "notes", "errors", "deliverable",
		"渲染", "原文", "复制", "打开文件 ↗",
		"工作会话摘要", "本轮结论与遗留事项汇总。",
		"deliverable.md", "只读", "更新于",
	} {
		if !tt.HasText(want) {
			t.Fatalf("停靠面板应显示 %q: %v", want, tt.Texts())
		}
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"),
		"data/tasks/session-1/") {
		t.Fatalf("路径行应显示工作台目录尾段,dir=%q texts=%v",
			dir, tt.Texts())
	}
	// 默认渲染:Markdown 标题不带 #;切原文后源码可见。
	if tt.HasText("# 工作会话摘要") {
		t.Fatal("默认应 Markdown 渲染,不应显示源码 #")
	}
	shotInternal(t, tt, "workbench-docked-wide.png")
	if err := tt.Click("工作台原文视图"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !u.workbenchRaw || !tt.HasText("# 工作会话摘要") {
		t.Fatalf("原文切换应显示源码: raw=%v texts=%v",
			u.workbenchRaw, tt.Texts())
	}
	if err := tt.Click("工作台渲染视图"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.workbenchRaw {
		t.Fatal("切回渲染应清原文态")
	}
	// 页签切换到 notes。
	if err := tt.Click("工作台页签 notes"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.workbenchFile != "notes.md" ||
		!tt.HasText("已定位根因，待确认口径。") {
		t.Fatalf("页签切换失败: file=%q", u.workbenchFile)
	}
	// 窄窗全宽抽屉。
	tt.Resize(700, 900)
	tt.Frame()
	snap = u.chatShellRetained.snap()
	if !snap.WorkbenchNarrow || snap.WorkbenchDocked {
		t.Fatalf("窄窗应全宽抽屉: docked=%v narrow=%v",
			snap.WorkbenchDocked, snap.WorkbenchNarrow)
	}
	if !tt.HasText("任务工作台") {
		t.Fatal("窄窗抽屉应显示面板")
	}
	shotInternal(t, tt, "workbench-drawer-narrow.png")
	// 关闭回对话。
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.workbenchOpen {
		t.Fatal("关闭应收起工作台")
	}
}

func TestWorkbenchPreviewFile(t *testing.T) {
	a, _ := workbenchPanelApp(t)
	ws := a.Bots[0].Workspace
	preview := filepath.Join(ws, "工作会话摘要.md")
	if err := os.WriteFile(preview,
		[]byte("# 预览标题\n\n预览正文。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.previewOutputFile(outputFileSnap{
		Name: "工作会话摘要.md", Path: preview, Exists: true,
	})
	if !u.workbenchOpen || u.workbenchPreview != preview {
		t.Fatalf("预览应开工作台覆盖态: open=%v preview=%q",
			u.workbenchOpen, u.workbenchPreview)
	}
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	for _, want := range []string{"预览标题", "预览正文。", "工作会话摘要.md"} {
		if !tt.HasText(want) {
			t.Fatalf("预览面板应显示 %q: %v", want, tt.Texts())
		}
	}
	// 选四文件页签清预览覆盖态。
	if err := tt.Click("工作台页签 plan"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.workbenchPreview != "" || u.workbenchFile != "plan.md" {
		t.Fatalf("选页签应清预览: preview=%q file=%q",
			u.workbenchPreview, u.workbenchFile)
	}
}
