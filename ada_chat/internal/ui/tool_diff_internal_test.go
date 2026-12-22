package ui

import (
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func TestNormalizeToolTextStripsBOMAndUnifiesNewlines(t *testing.T) {
	got, bom := normalizeToolText("\ufeff第一行\r\n第二行\r第三行\n")
	if !bom {
		t.Fatal("应检测到开头 UTF-8 BOM")
	}
	if got != "第一行\n第二行\n第三行\n" {
		t.Fatalf("CRLF/CR 应统一为 LF: %q", got)
	}
	if plain, ok := normalizeToolText("没有 BOM"); ok || plain != "没有 BOM" {
		t.Fatalf("普通文本不应被改动: %q %v", plain, ok)
	}
	if got, ok := normalizeToolText("\ufeff"); !ok || got != "" {
		t.Fatalf("只有 BOM 时应剥成空串: %q %v", got, ok)
	}
}

func TestParseToolArgsAcceptsBOMAndPrettyPrintIndents(t *testing.T) {
	args := parseToolArgs("\ufeff{\"path\":\"a.go\",\"n\":2}")
	if args == nil || args["path"] != "a.go" {
		t.Fatalf("带 BOM 的参数也应能解析: %+v", args)
	}
	if got := ToolParamLineForTest(&app.ToolCall{Name: "read_file", Args: "\ufeff{\"path\":\"a.go\"}"}); got != "a.go" {
		t.Fatalf("标题主参数不应因 BOM 丢失: %q", got)
	}
	pretty := prettyToolArgs(`{"path":"a.go","all":true}`)
	if !strings.Contains(pretty, "\n  \"path\"") || strings.Contains(pretty, "\ufeff") {
		t.Fatalf("参数应缩进且无 BOM: %q", pretty)
	}
	if got := prettyToolArgs("not json"); got != "not json" {
		t.Fatalf("非 JSON 应原样返回（仅换行清洗）: %q", got)
	}
}

func TestToolChangeForEditShowsLineDiffWithContext(t *testing.T) {
	call := &app.ToolCall{Name: "edit_file", Args: `{"path":"a.go","old":"package a\n\nfunc old() {\n}\n","new":"package a\n\nfunc newer() {\n}\n"}`}
	info, ok := toolChangeFor(call)
	if !ok {
		t.Fatal("edit_file 应生成变更预览")
	}
	if info.Added != 1 || info.Removed != 1 {
		t.Fatalf("应只计 1 行增 1 行删: %+v", info)
	}
	if info.Path != "a.go" || info.Write {
		t.Fatalf("路径/类型不符: %+v", info)
	}
	foundAdd, foundDel, foundContext := false, false, false
	delAt, addAt := -1, -1
	for idx, l := range info.Lines {
		switch {
		case l.Kind == '+' && l.Text == "func newer() {":
			foundAdd = true
			addAt = idx
		case l.Kind == '-' && l.Text == "func old() {":
			foundDel = true
			delAt = idx
		case l.Kind == ' ' && strings.Contains(l.Text, "package a"):
			foundContext = true
		}
	}
	if !foundAdd || !foundDel || !foundContext {
		t.Fatalf("diff 缺新增/删除/上下文: %+v", info.Lines)
	}
	if delAt > addAt {
		t.Fatalf("同一处改动应先显示删除行再显示新增行: %+v", info.Lines)
	}
	if len(info.Lines) >= 4 && info.Lines[0].Kind == '+' {
		t.Fatal("公共前后缀应作为上下文保留，diff 不应从新增行开始")
	}
}

func TestToolChangeForTreatsCRLFOnlyAsNewlineDiff(t *testing.T) {
	// Windows 的 CRLF 与 Unix 的 LF 是同一段文字：不能显示为整篇重写。
	call := &app.ToolCall{Name: "edit_file", Args: `{"path":"a.txt","old":"a\r\nb\r\nc","new":"a\nb\nc"}`}
	info, ok := toolChangeFor(call)
	if !ok {
		t.Fatal("应识别编辑")
	}
	if !info.OnlyNewlineDiff || info.Added != 0 || info.Removed != 0 || len(info.Lines) != 0 {
		t.Fatalf("仅 CRLF/LF 差异应单独提示、不计变更行: %+v", info)
	}
}

func TestToolChangeForWriteFileStripsBOMFromPreview(t *testing.T) {
	call := &app.ToolCall{Name: "write_file", Args: `{"path":"a.go","content":"\ufeffpackage a\r\n\r\nfunc f() {}\r\n"}`}
	info, ok := toolChangeFor(call)
	if !ok {
		t.Fatal("write_file 应生成变更预览")
	}
	if !info.Write || !info.HasBOM || info.Added != 3 {
		t.Fatalf("写入应计 3 行并记录 BOM: %+v", info)
	}
	if len(info.Lines) == 0 || info.Lines[0].Text != "package a" || strings.Contains(info.Lines[0].Text, "\ufeff") {
		t.Fatalf("预览首行不应带 BOM: %+v", info.Lines)
	}
	if got := info.statText(); got != "+3 行" {
		t.Fatalf("写入摘要应显示 +3 行: %q", got)
	}
}

func TestToolChangeForCapsHugeDiff(t *testing.T) {
	line := strings.Repeat("x", 20)
	old := strings.Repeat(line+" old\n", 300)
	new := strings.Repeat(line+" new\n", 300)
	info, ok := toolChangeFor(&app.ToolCall{Name: "edit_file", Args: `{"path":"big.txt","old":` + quoteJSON(old) + `,"new":` + quoteJSON(new) + `}`})
	if !ok {
		t.Fatal("大文件编辑仍应有摘要")
	}
	if !info.Truncated || info.Omitted <= 0 || len(info.Lines) > toolDiffMaxLines+1 {
		t.Fatalf("巨大 diff 应截断并标出省略: omitted=%d lines=%d truncated=%v", info.Omitted, len(info.Lines), info.Truncated)
	}
	if info.Lines[len(info.Lines)-1].Kind != '~' {
		t.Fatalf("截断说明应在最后一行: %+v", info.Lines[len(info.Lines)-1])
	}
}

func quoteJSON(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func TestToolResultDiffDetectionAndLanguageHeuristics(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n-old\n+new\n"
	if !toolResultLooksLikeDiff(diff) {
		t.Fatal("统一 diff 应被识别")
	}
	if toolResultLooksLikeDiff("+ just a plus line\n- just a minus line") {
		t.Fatal("没有 diff 头的普通 +/− 行不应误判")
	}
	if got := toolResultDiffLines(diff); len(got) < 4 || got[3].Kind != '+' || got[3].Text != "new" {
		t.Fatalf("diff 解析行不符: %+v", got)
	}
	if !toolResultPrefersMarkdown("# 报告\n\n- 一项\n") {
		t.Fatal("Markdown 结构应仍走报告排版")
	}
	if !toolResultPrefersMarkdown("1. 第一步\n2. 第二步\n") {
		t.Fatal("有序列表也应识别为 Markdown")
	}
	if toolResultPrefersMarkdown("const x = 1\nconst y = 2\n") {
		t.Fatal("普通代码输出不应走 Markdown（会吞掉单换行）")
	}
}
