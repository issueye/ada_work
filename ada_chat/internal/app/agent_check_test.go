package app

// 批 D AGENT 轻核对：只在异常时出一条（有写入无验证/验证
// 失败/plan 未完/子任务失败），正常静默，机器人轮次不重复。

import (
	"strings"
	"testing"
	"time"
)

func agentMsg(tools ...*ToolCall) *Message {
	return &Message{ID: 3, Role: RoleAssistant, ExecMode: ExecModeAgent,
		At: time.Now(), Text: "做完了。", Tools: tools}
}

func writeCard(path string) *ToolCall {
	return &ToolCall{Name: "edit_file", State: ToolDone,
		Args: `{"path":"` + path + `","old":"x","new":"y"}`}
}

func shellCard(cmd string, state ToolState) *ToolCall {
	return &ToolCall{Name: "run_shell", State: state,
		Args: `{"command":"` + cmd + `"}`, Result: "out"}
}

func TestAgentTurnCheckSilentWhenNormal(t *testing.T) {
	a := &App{}
	// 纯问答/只读：静默。
	if got := a.AgentTurnCheck(nil, agentMsg(
		&ToolCall{Name: "read_file", State: ToolDone, Args: `{"path":"a.go"}`})); got != nil {
		t.Fatalf("只读轮次应静默: %+v", got)
	}
	// 有写入且宿主验证通过：静默。
	if got := a.AgentTurnCheck(nil, agentMsg(
		writeCard("a.go"), shellCard("go test ./...", ToolDone))); got != nil {
		t.Fatalf("写入+验证通过应静默: %+v", got)
	}
	// 验证失败后同模块重跑通过：结局清掉，静默。
	if got := a.AgentTurnCheck(nil, agentMsg(
		writeCard("a.go"),
		shellCard("go test ./...", ToolFailed),
		shellCard("go test ./...", ToolDone))); got != nil {
		t.Fatalf("同模块重跑通过应静默: %+v", got)
	}
	// 机器人轮次走汇报，不出轻核对。
	m := agentMsg(writeCard("a.go"))
	m.ExecMode = ExecModeRobot
	if got := a.AgentTurnCheck(nil, m); got != nil {
		t.Fatalf("机器人轮次不应出轻核对: %+v", got)
	}
	// 生成中不出。
	m = agentMsg(writeCard("a.go"))
	m.Streaming = true
	if got := a.AgentTurnCheck(nil, m); got != nil {
		t.Fatalf("生成中不应出轻核对: %+v", got)
	}
}

func TestAgentTurnCheckAnomalies(t *testing.T) {
	a := &App{}
	// 有写入无验证。
	got := a.AgentTurnCheck(nil, agentMsg(writeCard("a.go"), writeCard("b.go")))
	if got == nil || got.Summary != "有写入无验证" || got.Failed ||
		!strings.Contains(strings.Join(got.Lines, "\n"), "改动 2 个文件（a.go、b.go）无验证记录") {
		t.Fatalf("有写入无验证应出核对行: %+v", got)
	}
	// 仅插件自报验证：不算宿主验证，仍报有写入无验证并明示自报。
	got = a.AgentTurnCheck(nil, agentMsg(writeCard("a.go"),
		&ToolCall{Name: "my_check", State: ToolDone, Tags: []string{"validation"},
			Source: "my-plugin", Result: "ok"}))
	if got == nil || got.Summary != "有写入无验证" ||
		!strings.Contains(strings.Join(got.Lines, "\n"), "仅有插件自报验证") {
		t.Fatalf("自报验证不应抑制核对行: %+v", got)
	}
	// 验证失败（另一模块通过不清本模块失败）。
	got = a.AgentTurnCheck(nil, agentMsg(writeCard("ada_go/a.go"),
		shellCard("cd ada_go && go test ./...", ToolFailed),
		shellCard("cd ada_chat && go test ./...", ToolDone)))
	if got == nil || !got.Failed || !strings.Contains(got.Summary, "验证失败 1 项") ||
		strings.Contains(got.Summary, "有写入无验证") ||
		!strings.Contains(strings.Join(got.Lines, "\n"), "ada_go") {
		t.Fatalf("验证失败应出核对行且不双报无验证: %+v", got)
	}
	// plan 未完（只认本轮更新过的步）+ 子任务失败合并一条。
	now := time.Now()
	s := &Session{ID: 1, ExecMode: ExecModeAgent, Todo: &Todo{Steps: []TodoStep{
		{Content: "旧步未完", Status: "pending", UpdatedAt: now.Add(-time.Hour)},
		{Content: "写修复", Status: "in_progress", UpdatedAt: now},
		{Content: "真机验", Status: "blocked", UpdatedAt: now},
		{Content: "定位", Status: "completed", UpdatedAt: now},
	}}}
	m := agentMsg(failedSubagentCard("child-1", "安全护栏"))
	m.At = now.Add(-time.Minute)
	got = a.AgentTurnCheck(s, m)
	if got == nil || !got.Failed ||
		got.Summary != "plan 未完 2 步 · 子任务失败 1 个" {
		t.Fatalf("plan未完+子任务失败应合并一条: %+v", got)
	}
	joined := strings.Join(got.Lines, "\n")
	for _, want := range []string{"plan 未完：写修复", "plan 未完：真机验（阻塞）", "子任务失败：安全护栏"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("核对行证据缺 %q: %q", want, joined)
		}
	}
	if strings.Contains(joined, "旧步未完") {
		t.Fatalf("旧步不应重复报: %q", joined)
	}
	// 旧消息无模式快照：认会话定性（AGENT 会话出、机器人会话不出）。
	m2 := agentMsg(writeCard("a.go"))
	m2.ExecMode = ""
	if got := a.AgentTurnCheck(&Session{ExecMode: ExecModeAgent}, m2); got == nil {
		t.Fatal("无快照 AGENT 会话应出核对行")
	}
	if got := a.AgentTurnCheck(&Session{ExecMode: ExecModeRobot, Kind: SessionKindMain}, m2); got != nil {
		t.Fatalf("无快照机器人会话不应出核对行: %+v", got)
	}
}
