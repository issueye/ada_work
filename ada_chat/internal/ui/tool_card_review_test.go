package ui_test

// 工具卡片评审整改的界面回归：编辑/写入不再铺原始 JSON 转义串，改用带上下文的
// diff 预览；展示层去掉 BOM、统一 LF；多行 shell 结果按等宽代码块保留换行。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func toolCardAppForReview(t *testing.T, name string, args any, result string, open bool) (*app.App, *hostui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	call := &app.ToolCall{ID: "review-1", Name: name, Args: string(raw), State: app.ToolDone, Result: result, Open: open}
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, Text: "跑完了", Streaming: true, At: time.Now(),
		Parts: []app.Part{{Kind: app.PartTool, ToolID: call.ID}},
		Tools: []*app.ToolCall{call},
	}}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	return a, tt
}

func TestToolCardEditShowsDiffInsteadOfRawJSON(t *testing.T) {
	_, tt := toolCardAppForReview(t, "edit_file", map[string]any{
		"path": "main.go",
		"old":  "package main\n\nfunc add(a, b int) int {\n\treturn a + b\n}",
		"new":  "package main\n\nfunc add(a, b int) int {\n\treturn a + b + 1\n}",
	}, "已替换 1 处(main.go)", true)
	joined := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"变更", "main.go", "return a + b", "return a + b + 1", "+1", "−1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("edit_file 卡片缺少 diff 内容 %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, `"old"`) || strings.Contains(joined, `\n`) && strings.Contains(joined, `"new"`) {
		t.Fatalf("edit_file 不应再展示整段原始 JSON 转义参数:\n%s", joined)
	}
	shot(t, tt, "tool-card-edit-diff.png")
}

func TestToolCardWriteShowsBOMNoticeAndLFPreview(t *testing.T) {
	_, tt := toolCardAppForReview(t, "write_file", map[string]any{
		"path":    "main.go",
		"content": "\ufeffpackage main\r\n\r\nfunc main() {}\r\n",
	}, "已写入 main.go(28 bytes)", true)
	joined := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"文件内容", "main.go", "+3 行", "含 UTF-8 BOM（EF BB BF）", "package main", "func main() {}"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("write_file 卡片缺少 %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "\ufeff") {
		t.Fatalf("预览不应把 BOM 当正文显示:\n%q", joined)
	}
	if strings.Contains(joined, `\r\n`) {
		t.Fatalf("预览不应显示转义的 CRLF:\n%s", joined)
	}
	shot(t, tt, "tool-card-write-bom.png")
}

func TestToolCardResultKeepsMultilineLayout(t *testing.T) {
	_, tt := toolCardAppForReview(t, "run_shell", map[string]any{
		"command": "node check.js", "title": "检查字段结构",
	}, "const x = 1\nconst y = 2\nconst z = 3\n", true)
	joined := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"const x = 1", "const y = 2", "const z = 3"} {
		if !tt.HasText(want) {
			t.Fatalf("多行结果应逐行保留 %q:\n%s", want, joined)
		}
	}
	if tt.HasText("const x = 1 const y = 2 const z = 3") {
		t.Fatalf("多行代码不应被 Markdown 压成一个段落:\n%s", joined)
	}
	shot(t, tt, "tool-card-result-code.png")
}

func TestToolCardUnifiedDiffResultUsesDiffLayout(t *testing.T) {
	result := "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n-oldValue\n+newValue\n"
	_, tt := toolCardAppForReview(t, "run_shell", map[string]any{
		"command": "git diff", "title": "查看改动",
	}, result, true)
	joined := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"diff --git a/a.go b/a.go", "oldValue", "newValue"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("统一 diff 结果缺少 %q:\n%s", want, joined)
		}
	}
	shot(t, tt, "tool-card-result-diff.png")
}
