package app

import (
	"strings"
	"testing"
	"time"
)

// 批 U:长轮到限必有小结——plan 证据/工具/草稿拼阶段小结,不零回答。
func TestTurnStageSummary(t *testing.T) {
	a := &App{}
	s := &Session{ID: 1, BotID: 7, Todo: &Todo{Steps: []TodoStep{
		{Content: "定位托盘退出", Status: "completed", Evidence: "tray.go:42"},
		{Content: "落盘修复", Status: "in_progress"},
	}}}
	m := &Message{ID: 3, Role: RoleAssistant, Streaming: true, Tools: []*ToolCall{
		{Name: "run_shell", State: ToolDone},
		{Name: "write_file", Args: `{"path":"draft.md"}`, State: ToolDone},
	}}
	s.Messages = []*Message{m}
	a.Sessions = []*Session{s}
	out := a.TurnStageSummary(7, 3)
	for _, want := range []string{"阶段小结", "1/2", "tray.go:42", "落盘修复", "draft.md", "续发"} {
		if !strings.Contains(out, want) {
			t.Fatalf("小结缺 %q:\n%s", want, out)
		}
	}
	// 无记录也必有明示,不返回空。
	if got := a.TurnStageSummary(99, 99); strings.TrimSpace(got) == "" {
		t.Fatal("无记录小结不应为空")
	}
}

func TestHumanizeTurnError(t *testing.T) {
	if got := HumanizeTurnError("RPC 请求失败: ECANCELED: control-rpc: context deadline exceeded"); !strings.Contains(got, "单轮时长上限") {
		t.Fatalf("应改人话: %q", got)
	}
	if got := HumanizeTurnError("RPC 请求失败: EUNAVAILABLE: 连接断开"); got != "" {
		t.Fatalf("非取消类不改: %q", got)
	}
}

func TestTurnConvergeText(t *testing.T) {
	for _, remain := range []time.Duration{10 * time.Minute, 5 * time.Minute} {
		txt := TurnConvergeText(remain)
		if !strings.Contains(txt, "停止探索") || !strings.Contains(txt, "阶段结论") {
			t.Fatalf("预警文案应要求收敛: %q", txt)
		}
	}
	if !strings.Contains(TurnWrapupPrompt, "plan_update") || !strings.Contains(TurnWrapupPrompt, "不要调用") {
		t.Fatal("收尾轮应只许正文+plan_update")
	}
}
