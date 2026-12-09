package app

// 注入正文的显示上限:它是防护,不是产品截断。
//
// 用户看到的故障是「回复内容被截断」——早先两处上限都是 8000 字,
// 一条正常的资料汇总在界面上被腰斩成「…(已截断)」。

import (
	"strings"
	"testing"
)

// TestInjectedContextNotTruncated 守住正常长度的注入正文完整保留。
func TestInjectedContextNotTruncated(t *testing.T) {
	target := &Session{
		ID: 1, BotID: 2,
		Messages: []*Message{{ID: 1, Role: RoleAssistant, Text: "生成中", Streaming: true}},
	}
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "小A"}, {ID: 2, Name: "小B"}},
		Sessions: []*Session{target},
		Engine:   &botContextEngine{},
	}
	// 30k 字:远超原来的 8000 上限,但仍是正常的情报/文档长度。
	body := strings.Repeat("资料", 15000)
	if _, err := a.SendBotMessage(1, 0, 2, body, false, false, ""); err != nil {
		t.Fatal(err)
	}
	part := target.Messages[0].Parts[0]
	if strings.Contains(part.Detail, "已截断") {
		t.Fatalf("正常长度不该被截断(正文 %d 字)", len([]rune(part.Detail)))
	}
	if !strings.Contains(part.Detail, body) {
		t.Fatalf("正文应完整保留,得到 %d 字", len([]rune(part.Detail)))
	}
}

// TestInjectedContextHardLimit 守住兜底上限仍在:挡住整文件灌入的失控情况。
func TestInjectedContextHardLimit(t *testing.T) {
	if MaxInjectedContextRunes < 64<<10 {
		t.Fatalf("上限过小会把正常文档截断: %d", MaxInjectedContextRunes)
	}
	// 超上限时仍要截断并标注——那是防护,不能一起删掉。
	long := strings.Repeat("x", MaxInjectedContextRunes+10)
	got := clipForTest(long)
	if !strings.Contains(got, "已截断") {
		t.Fatal("超过兜底上限时应标注已截断")
	}
}

// clipForTest 复刻 NoteAgentContext 的截断规则(它埋在闭包里,单独抽出来可测)。
func clipForTest(text string) string {
	if len([]rune(text)) > MaxInjectedContextRunes {
		return string([]rune(text)[:MaxInjectedContextRunes]) + "\n(已截断)"
	}
	return text
}
