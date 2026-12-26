package app

import (
	"strings"
	"testing"
)

type fakeSubagentEngine struct {
	child string
	text  string
}

func (f *fakeSubagentEngine) Start(*Bot) error { return nil }
func (f *fakeSubagentEngine) Stop(int) error   { return nil }
func (f *fakeSubagentEngine) Send(*Bot, int, string, int) error {
	return nil
}
func (f *fakeSubagentEngine) Cancel(int, int) error { return nil }
func (f *fakeSubagentEngine) Approve(int, string, bool, string) error {
	return nil
}
func (f *fakeSubagentEngine) Close() error { return nil }
func (f *fakeSubagentEngine) ContinueSubagent(_ *Bot, child, text string, done func(string, error)) error {
	f.child, f.text = child, text
	done("续聊结论:已确认", nil)
	return nil
}

// 抽屉续聊:直发同一子会话,发送与回复回写工具卡片 transcript。
func TestContinueSubagentWritesBackCard(t *testing.T) {
	eng := &fakeSubagentEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "程序员"}}}
	card := &ToolCall{ID: "tool-1", Name: "subagent", State: ToolFailed,
		Result:  "[error] explore 阶段结论",
		Details: `{"subagent":{"childSessionId":"child-9","agent":"explore","status":"error","transcript":[{"kind":"user","text":"第一问"}]}}`}
	a.Sessions = []*Session{{ID: 7, BotID: 1, Messages: []*Message{{ID: 3, Tools: []*ToolCall{card}}}}}
	if err := a.ContinueSubagent(7, 3, "tool-1", "继续查 healthz"); err != nil {
		t.Fatal(err)
	}
	if eng.child != "child-9" || eng.text != "继续查 healthz" {
		t.Fatalf("应直发同一子会话: %+v", eng)
	}
	if card.State != ToolDone || !strings.Contains(card.Details, "继续查 healthz") ||
		!strings.Contains(card.Details, "续聊结论") || !strings.Contains(card.Result, "【续聊】") {
		t.Fatalf("卡片应回写续聊记录: state=%v details=%s result=%s", card.State, card.Details, card.Result)
	}
}
