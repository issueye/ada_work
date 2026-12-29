package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// 深色场景:摘要条、用户气泡、极简结论行内代码 chip;批1 后
// 契约/验证/改动只在详情弹窗、右轨已删入口全在头部。
// 截图经 ADA_CHAT_SHOT_DIR 落盘。
func TestDarkDesignReportScene(t *testing.T) {
	isolateStatePath(t)
	now := time.Now().Add(-24 * time.Hour)
	original := make([]*app.Message, 26)
	for i := range original {
		original[i] = &app.Message{ID: 100 + i, Role: app.RoleUser, Text: "原文", At: now}
	}
	validation := []string{
		`run_shell $env:PATH="C:\go\bin;$env:PATH"; go test ./...（通过）：ok`,
		"run_shell cd ada_chat && go vet ./...（通过）：ok",
	}
	for i := 0; i < 10; i++ {
		validation = append(validation,
			fmt.Sprintf("run_shell go test ./... -count=%d（通过）：ok", i+1))
	}
	a := &app.App{
		Bots: []*app.Bot{{ID: 1, Name: "程序员", Workspace: "robots/kako",
			Icon: "code", Color: "#13c2c2", Model: "deepseek-flash-1214", Thinking: "max"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "分析 [ada_kaki]", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Todo:  &app.Todo{Steps: []app.TodoStep{{Content: "收尾", Status: "completed"}}},
			Usage: &app.Usage{ContextUsed: 180000, ContextWindow: 1000000},
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleAssistant, At: now,
					Text: "回顾 · 记住 3 条 · 生成 1 个技能 · 归纳/汇总",
					Compact: &app.CompactInfo{State: app.CompactDone,
						OriginalCount: 26, KeptCount: 4, Original: original}},
				{ID: 2, Role: app.RoleUser, At: now,
					Text: "继续上一轮未完成的部分。先用已收集的内容收敛，不要从头重做。未完成项：修复测试并跑全量验证；契约未完成 A1：改动覆盖目标且不越出边界。做完按契约逐项核对汇报。"},
				{ID: 3, Role: app.RoleAssistant, At: now, ExecMode: app.ExecModeRobot,
					Elapsed: 18*time.Minute + 29*time.Second,
					Ack:     "收到。继续上一轮未完成的部分，后台推进，做完逐项汇报。",
					Report: &app.ExecReport{
						Conclusion: "ui 包测试已全部通过，全量构建、vet 与测试均通过；遗留 5 条 TODO 已清掉 3 条，gofmt 差异已收尾。\n\n" +
							"视图只运行一次的问题已定位：`ui_sidebar`、`ui_panes` 等区域改为在 `Dynamic` 中读取全局版次信号，`refreshUI` 驱动后切换会话界面正常刷新。",
						Checks: []app.BriefCheck{
							{ID: "D1", Text: "修复测试", Done: true, State: "done"},
							{ID: "D2", Text: "全量验证", Done: true, State: "done"},
							{ID: "D3", Text: "清 TODO", Done: true, State: "done"},
							{ID: "D4", Text: "gofmt 收尾", Done: true, State: "done"},
							{ID: "A1", Text: "改动覆盖目标且不越出边界", State: "unverified"},
						},
						Changes: []string{"ui_main.go", "ui_sidebar.go", "ui_panes.go",
							"chat.go", "exec_mode.go"},
						Validation: validation,
					}},
			},
		}},
	}
	a.Prefs.Theme = "dark"
	u := New(a)
	u.contextHintDismissed = map[int]int{1: 180000}

	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 对话区只结论;核对/验证/改动不在对话区,详情徽标报异常。
	for _, want := range []string{"ui_sidebar", "详情"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("宽窗深色场景应显示 %q,实际: %q", want, texts)
		}
	}
	for _, gone := range []string{"先回复已折叠", "契约核对", "4/5 已核对",
		"12 项全部通过", "ui_main.go · ui_sidebar.go 等 5 个文件",
		"任务浮层", "展开能力栏"} {
		if strings.Contains(texts, gone) {
			t.Fatalf("对话区/右轨不应再有 %q: %q", gone, texts)
		}
	}
	uiShot(t, tt, "dark-impl-wide.png")
	// 检查器一级详情(带 1 项异常徽标):核对/验证/改动都在。
	openDetailViaInspector(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("展开改动"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"契约核对", "4/5 已核对 · 1 项未核对",
		"验证", "12 项全部通过 · go test ./... · go vet ./...",
		"改动", "ui_main.go", "ui_sidebar.go", "exec_mode.go"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("一级详情应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Contains(texts, "$env:PATH") {
		t.Fatalf("验证折叠行不应带原始命令前缀: %q", texts)
	}
	if err := tt.Click("关闭检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// 窄窗:头部入口仍在(检查器),结论不挤叠,无右轨。
	tt = hostui.NewTester(u.Root(), 760, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("任务浮层"); ok {
		t.Fatal("不应再有右侧细轨")
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "技能") || !strings.Contains(texts, "详情") ||
		!strings.Contains(texts, "ui_sidebar") {
		t.Fatalf("窄窗头部入口/结论不符: %q", texts)
	}
	if strings.Contains(texts, "契约核对") {
		t.Fatalf("窄窗对话区不应有契约核对: %q", texts)
	}
	uiShot(t, tt, "dark-impl-narrow.png")
}
