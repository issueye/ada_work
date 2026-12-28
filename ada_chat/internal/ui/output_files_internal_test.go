package ui

// 产出文件可点开守卫(设计稿批1):清单来源/去重、已不存在
// 置灰禁用、右键菜单项、路径解析安全、结论内联链接、
// 打开/定位命令拼装;渲染守卫断言清单行与已不存在明示。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestOutputFilesOfAndMissing(t *testing.T) {
	ws := t.TempDir()
	wb := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "工作会话摘要.md"),
		[]byte("# 摘要\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wb, "deliverable.md"),
		[]byte("# 交付\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &app.ExecReport{
		Artifacts: []string{"工作会话摘要.md", "https://example.com/x.zip"},
		Changes: []string{
			"工作会话摘要.md", // 与产物同名去重
			"main.go",   // 源码不进产出清单
			"旧草稿.md",    // 已删:置灰已不存在
			"deliverable.md",
		},
	}
	files := outputFilesOf(r, ws, wb)
	if len(files) != 3 {
		t.Fatalf("产出清单应 3 个(去重/源码/URL 排除): %+v", files)
	}
	if !files[0].Exists || files[0].Name != "工作会话摘要.md" {
		t.Fatalf("首个应为存在的摘要: %+v", files[0])
	}
	var missing, deliverable *outputFileSnap
	for i := range files {
		switch files[i].Name {
		case "旧草稿.md":
			missing = &files[i]
		case "deliverable.md":
			deliverable = &files[i]
		}
	}
	if missing == nil || missing.Exists {
		t.Fatalf("旧草稿应明示不存在: %+v", missing)
	}
	if deliverable == nil || !deliverable.Exists ||
		!strings.HasPrefix(deliverable.Path, wb) {
		t.Fatalf("工作台相对路径应解析到工作台: %+v", deliverable)
	}
	// 已不存在:打开/定位/预览禁用,复制路径保留。
	items := fileMenuItems(*missing)
	want := map[string]bool{
		"打开文件": true, "在文件夹中显示": true,
		"复制路径": false, "在产出页签预览": true,
	}
	for _, it := range items {
		if it.Divider {
			continue
		}
		if it.Disabled != want[it.Label] {
			t.Fatalf("菜单项 %q Disabled=%v want %v", it.Label, it.Disabled, want[it.Label])
		}
	}
	// 存在文本文件:四项全可用;二进制预览禁用。
	for _, it := range fileMenuItems(files[0]) {
		if !it.Divider && it.Disabled {
			t.Fatalf("存在文件菜单项不应禁用: %+v", it)
		}
	}
	exe := resolveOutputFile("app.exe", ws, wb)
	for _, it := range fileMenuItems(exe) {
		if it.Key == "preview" && !it.Disabled {
			t.Fatal("二进制文件预览应禁用")
		}
	}
}

func TestResolveOutputFileSafety(t *testing.T) {
	ws := t.TempDir()
	// 逃逸相对路径不解析、不假装存在。
	f := resolveOutputFile("../secret.md", ws, "")
	if f.Exists || f.Path != "" {
		t.Fatalf("逃逸路径不应解析: %+v", f)
	}
	f = resolveOutputFile("../../etc/passwd", ws, "")
	if f.Exists || f.Path != "" {
		t.Fatalf("逃逸路径不应解析: %+v", f)
	}
	// 绝对路径不存在:明示不存在,路径保留供复制核对。
	abs := filepath.Join(ws, "nope.md")
	f = resolveOutputFile(abs, ws, "")
	if f.Exists || f.Path != abs || f.Display != "nope.md" {
		t.Fatalf("绝对不存在路径: %+v", f)
	}
	// 子目录相对路径正常解析。
	if err := os.MkdirAll(filepath.Join(ws, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "docs", "a.md"),
		[]byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f = resolveOutputFile("docs/a.md", ws, "")
	if !f.Exists || f.Display != "docs/a.md" {
		t.Fatalf("子目录解析: %+v", f)
	}
}

func TestLinkifyConclusion(t *testing.T) {
	files := []outputFileSnap{
		{Name: "工作会话摘要.md", Raw: "docs/工作会话摘要.md"},
		{Name: "a.md", Raw: "a.md"},
	}
	got := linkifyConclusion(
		"已整理成工作会话摘要.md，含事项；见 `a.md` 与 [旧](https://x) 和 xa.mdx。",
		files)
	if !strings.Contains(got, "[工作会话摘要.md](ada-file:0)") {
		t.Fatalf("结论文件名应内联链接: %s", got)
	}
	if strings.Contains(got, "[a.md](ada-file:1)") {
		t.Fatalf("代码段/词内子串不应链接: %s", got)
	}
	got = linkifyConclusion("路径 docs/工作会话摘要.md 已落盘", files)
	if !strings.Contains(got, "[docs/工作会话摘要.md](ada-file:0)") {
		t.Fatalf("原始路径应整段链接: %s", got)
	}
	if idx, ok := parseFileLink("ada-file:2"); !ok || idx != 2 {
		t.Fatalf("parseFileLink: %d %v", idx, ok)
	}
	if _, ok := parseFileLink("https://example.com"); ok {
		t.Fatal("普通链接不应误判文件链接")
	}
}

func TestFileOpenCommand(t *testing.T) {
	name, args := fileOpenCommand("windows", `C:\a b\摘要.md`, false)
	if name != "rundll32" || len(args) != 2 || args[1] != `C:\a b\摘要.md` {
		t.Fatalf("windows 打开命令: %s %v", name, args)
	}
	name, args = fileOpenCommand("windows", `C:\a\摘要.md`, true)
	if name != "explorer" || args[0] != `/select,C:\a\摘要.md` {
		t.Fatalf("windows 定位命令: %s %v", name, args)
	}
	name, args = fileOpenCommand("darwin", "/a/b.md", true)
	if name != "open" || args[0] != "-R" {
		t.Fatalf("darwin 定位命令: %s %v", name, args)
	}
	name, args = fileOpenCommand("linux", "/a/b.md", true)
	if name != "xdg-open" || args[0] != "/a" {
		t.Fatalf("linux 定位命令: %s %v", name, args)
	}
}

func TestOutputListRender(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "工作会话摘要.md"),
		[]byte("# 摘要\n"), 0o644); err != nil {
		t.Fatal(err)
	}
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
					ExecMode: app.ExecModeRobot, Elapsed: time.Minute,
					Report: &app.ExecReport{
						Conclusion: "已把本轮工作整理成工作会话摘要.md，含已完成事项。",
						Changes:    []string{"工作会话摘要.md", "旧草稿.md"},
					}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	for _, want := range []string{
		"产出文件 · 2", "工作会话摘要.md", "旧草稿.md",
		"已不存在", "打开", "定位", "复制路径",
		"文件已被移动或删除 · 仅保留记录",
	} {
		if !tt.HasText(want) {
			t.Fatalf("产出清单应显示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "output-files-wide.png")
	tt.Resize(700, 900)
	tt.Frame()
	shotInternal(t, tt, "output-files-narrow.png")
}
