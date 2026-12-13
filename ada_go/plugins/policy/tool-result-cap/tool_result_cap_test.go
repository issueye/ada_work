package toolresultcap

// 工具结果上限的行为:小结果原样、大结果保头尾且不超过上限、非文本块不动。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// bigText 是 n 字节、能在字符边界上安全切分的中文正文。
func bigText(n int) string {
	unit := "中文测试。"
	return strings.Repeat(unit, n/len(unit)+1)[:n]
}

// TestCapTruncatesLongText 守住三件事:不超过上限、带省略标记、头尾都在。
func TestCapTruncatesLongText(t *testing.T) {
	body := "HEAD-" + bigText(100<<10) + "-TAIL"
	res := &tools.Result{Content: []llm.Block{{Kind: llm.BlockText, Text: body}}, Status: tools.StatusOK}
	if cut := Cap(res, 4096); cut != 1 {
		t.Fatalf("应截断 1 块,实际 %d", cut)
	}
	got := res.Content[0].Text
	if len(got) > 4096 {
		t.Fatalf("截断后 %d 字节,超过上限 4096", len(got))
	}
	if !strings.Contains(got, "结果已截断") {
		t.Fatalf("缺少省略标记: %q", got[:120])
	}
	if !strings.HasPrefix(got, "HEAD-") {
		t.Fatalf("头部丢失: %q", got[:40])
	}
	if !strings.HasSuffix(got, "-TAIL") {
		t.Fatalf("尾部丢失: %q", got[len(got)-40:])
	}
}

// TestCapKeepsSmallText 守住「小结果不动」:上限不能变成无条件改写。
func TestCapKeepsSmallText(t *testing.T) {
	res := &tools.Result{Content: []llm.Block{{Kind: llm.BlockText, Text: "短结果"}}}
	if cut := Cap(res, 4096); cut != 0 {
		t.Fatalf("小结果不该被截断,实际 %d", cut)
	}
	if res.Content[0].Text != "短结果" {
		t.Fatalf("小结果被改写: %q", res.Content[0].Text)
	}
}

// TestCapSkipsNonText 守住图片/结构化块不被按字节切坏。
func TestCapSkipsNonText(t *testing.T) {
	img := llm.Block{Kind: llm.BlockImage, MimeType: "image/png", Resource: bigText(8192)}
	res := &tools.Result{Content: []llm.Block{img}}
	if cut := Cap(res, 1024); cut != 0 {
		t.Fatalf("图片块不该被截断,实际 %d", cut)
	}
	if len(res.Content[0].Resource) != 8192 {
		t.Fatalf("图片内容被改写: %d", len(res.Content[0].Resource))
	}
}

// TestCapKeepsDetailsAndStatus 守住「只改模型可见正文」:UI 的 details 与状态必须原样。
func TestCapKeepsDetailsAndStatus(t *testing.T) {
	details := json.RawMessage(`{"full":"` + strings.Repeat("x", 1024) + `"}`)
	res := &tools.Result{
		Content: []llm.Block{{Kind: llm.BlockText, Text: bigText(64 << 10)}},
		Details: details, Status: tools.StatusError,
	}
	Cap(res, 2048)
	if res.Status != tools.StatusError {
		t.Fatalf("状态被改写: %v", res.Status)
	}
	if string(res.Details) != string(details) {
		t.Fatalf("details 被改写")
	}
}

// TestNormalize 守住配置边界:0 用默认、过小抬到下限。
func TestNormalize(t *testing.T) {
	if got := normalize(0); got != DefaultMaxBytes {
		t.Fatalf("0 应用默认值 %d,实际 %d", DefaultMaxBytes, got)
	}
	if got := normalize(-1); got != DefaultMaxBytes {
		t.Fatalf("负数应用默认值,实际 %d", got)
	}
	if got := normalize(10); got != minMaxBytes {
		t.Fatalf("过小应抬到下限 %d,实际 %d", minMaxBytes, got)
	}
}
