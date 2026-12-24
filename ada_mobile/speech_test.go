package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReportSpeechTextStripsMarkdown(t *testing.T) {
	md := "# 结论\n\n" +
		"**已修复**朗读，见 [说明](https://example.com/x) 与 `tts.go`。![截图](a.png)\n\n" +
		"> 引用一行\n" +
		"- 列表一\n" +
		"- [x] 已完成项\n" +
		"1. 第一步\n"
	got := reportSpeechText(md, false)
	joined := strings.Join(got, "|")
	for _, want := range []string{"结论", "已修复朗读，见 说明 与 tts.go。", "引用一行", "列表一", "已完成项", "第一步"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("分句 %q 缺 %q", joined, want)
		}
	}
	for _, bad := range []string{"**", "https://", "截图", "#", "[x]"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("分句 %q 不应含 %q", joined, bad)
		}
	}
}

func TestReportSpeechTextCodeBlockAndTable(t *testing.T) {
	md := "结论先行。\n\n```go\nline1\nline2\nline3\n```\n\n" +
		"| 项目 | 结果 |\n| --- | --- |\n| 测试 | 通过 |\n| 构建 | 通过 |\n\n收尾。"
	got := reportSpeechText(md, false)
	joined := strings.Join(got, "|")
	if !strings.Contains(joined, "代码块，3 行。") {
		t.Fatalf("代码块占位不对: %q", joined)
	}
	if strings.Contains(joined, "line1") {
		t.Fatalf("代码内容不应朗读: %q", joined)
	}
	if !strings.Contains(joined, "表格，2 行 2 列，表头是项目、结果。") {
		t.Fatalf("表格占位不对: %q", joined)
	}
	if strings.Contains(joined, "通过") {
		t.Fatalf("表格数据行不应朗读: %q", joined)
	}
}

func TestReportSpeechTextHashPathURL(t *testing.T) {
	md := "提交 d7b8689 已推送，长哈希 259c9c8bc906d6078e4e0570421885dabb68b539c 已跳过。" +
		"文件在 ada_mobile/internal/tts/model.go，链接 https://example.com/a/b 不读。" +
		"日期 2026/12/24 与纯数字 1234567 保留，snake_case_name 不剥下划线。"
	got := strings.Join(reportSpeechText(md, false), "")
	if !strings.Contains(got, "提交 d 7 b 8 6 8 9") {
		t.Fatalf("短哈希应逐字读: %q", got)
	}
	if strings.Contains(got, "259c9c") {
		t.Fatalf("长哈希应跳过: %q", got)
	}
	if !strings.Contains(got, "model.go") || strings.Contains(got, "internal/tts") {
		t.Fatalf("路径只读文件名: %q", got)
	}
	if strings.Contains(got, "example.com") {
		t.Fatalf("URL 应跳过: %q", got)
	}
	if !strings.Contains(got, "2026/12/24") || !strings.Contains(got, "1234567") {
		t.Fatalf("日期/纯数字不应误伤: %q", got)
	}
	if !strings.Contains(got, "snake_case_name") {
		t.Fatalf("snake_case 不应被斜体剥除误伤: %q", got)
	}
}

func TestReportSpeechSummaryFirstParagraphTruncatedAtSentence(t *testing.T) {
	first := strings.Repeat("这是结论句。", 40) // 240 字
	md := "# 标题\n\n" + first + "\n\n## 细节\n\n细节段不应进摘要。"
	got := reportSpeechText(md, true)
	joined := strings.Join(got, "")
	if strings.Contains(joined, "细节") || strings.Contains(joined, "标题") {
		t.Fatalf("摘要只取首段结论: %q", joined)
	}
	if n := utf8.RuneCountInString(joined); n > speechSummaryMaxRunes || n < 140 {
		t.Fatalf("摘要长度 %d 应在 140–200 字并截在句界: %q", n, joined)
	}
	if !strings.HasSuffix(joined, "。") {
		t.Fatalf("摘要应截在句界: %q", joined)
	}
	// 首段短时原样读，不拼后续段落。
	short := reportSpeechText("短结论。\n\n第二段。", true)
	if len(short) != 1 || short[0] != "短结论。" {
		t.Fatalf("短摘要 = %v", short)
	}
	if got := reportSpeechText("", true); len(got) != 0 {
		t.Fatalf("空报告摘要应为空: %v", got)
	}
	if got := reportSpeechText("  \n\n", false); len(got) != 0 {
		t.Fatalf("空报告全文应为空: %v", got)
	}
}

func TestReportSpeechFullSentenceSplitAndCap(t *testing.T) {
	long := strings.Repeat("甲，", 80) + "乙。" // 单句超 120 字
	md := "第一句。第二句！第三句？第四句；" + long + "\n新行一句"
	got := reportSpeechText(md, false)
	if len(got) < 6 {
		t.Fatalf("分句太少: %v", got)
	}
	for _, s := range got {
		if n := utf8.RuneCountInString(s); n > speechSentenceMaxRunes {
			t.Fatalf("单句 %d 字超上限: %q", n, s)
		}
	}
	joined := strings.Join(got, "")
	for _, want := range []string{"第一句。", "第二句！", "第三句？", "第四句；", "新行一句"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("分句缺 %q: %q", want, joined)
		}
	}
}
