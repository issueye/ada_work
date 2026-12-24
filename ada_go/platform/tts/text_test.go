package tts

import (
	"strings"
	"testing"
)

func TestCleanTextMarkdown(t *testing.T) {
	md := "\uFEFF# 报告标题\r\n\r\n" +
		"这是一段 **加粗** 与 *斜体* 和 ~~删除~~ 以及 `inline_code` 的说明，\n" +
		"参考 [官方文档](https://example.com/doc) 和 ![截图](https://example.com/a.png)。\n" +
		"访问 https://example.com/raw 查看详情，源码在 /var/log/ada/server.log。\n" +
		"提交 a1b2c3d4e5f6 已修复，长哈希 0123456789abcdef0123456789abcdef01234567 已忽略。\n\n" +
		"- 第一项\n> 引用内容\n1. 有序项\n\n---\n\n" +
		"```go\nfmt.Println(\"ignore me\")\nfmt.Println(\"ignore me too\")\n```\n\n" +
		"| 引擎 | 状态 |\n| --- | --- |\n| edge | 可用 |\n| deepseek | 可用 |\n"

	got := CleanText(md)
	for _, frag := range []string{
		"报告标题",
		"这是一段 加粗 与 斜体 和 删除 以及 inline_code 的说明",
		"参考 官方文档 和 。",
		"访问 查看详情，源码在 server.log。",
		"已修复，长哈希 已忽略。",
		"第一项", "引用内容", "有序项",
		"代码块，2 行。",
		"表格，2 行 2 列，表头是引擎、状态。",
	} {
		if !strings.Contains(got, frag) {
			t.Errorf("清洗结果缺少 %q，实际:\n%s", frag, got)
		}
	}
	for _, bad := range []string{"#", "**", "~~", "`", "|", "```", "https://", "<div>", "ignore me", "0123456789abcdef", "\uFEFF"} {
		if strings.Contains(got, bad) {
			t.Errorf("清洗结果不应包含 %q，实际:\n%s", bad, got)
		}
	}
	// 幂等：再清洗一次结果不变。
	if again := CleanText(got); again != got {
		t.Fatalf("清洗应幂等，二次结果:\n%s\n首次:\n%s", again, got)
	}
}

func TestCleanTextPlainAndSSML(t *testing.T) {
	plain := "你好，这是 A哒聚合语音服务的试听测试。"
	if got := CleanText(plain); got != plain {
		t.Fatalf("纯文本不应被改动: %q", got)
	}
	// 尖括号/与号交给 Edge 的 SSML 转义处理，不在此变成 HTML 实体。
	s := "a < b & c > d"
	if got := CleanText(s); got != s {
		t.Fatalf("算术符号不应被改写: %q", got)
	}
	if esc := edgeEscapeXML(s); strings.Contains(esc, "<") || strings.Contains(esc, "& c") {
		t.Fatalf("SSML 转义异常: %q", esc)
	}
	if got := CleanText("<div>去掉标签</div>"); got != "去掉标签" {
		t.Fatalf("HTML 标签应剥离: %q", got)
	}
	if got := CleanText("  \n --- \n  "); got != "" {
		t.Fatalf("空/水平线应清洗为空: %q", got)
	}
}
