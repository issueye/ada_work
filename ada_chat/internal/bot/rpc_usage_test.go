package bot

// 「上下文注入」的行语义:agent 侧的注入策略上报后,宿主只补一行展示,
// 不再二次 session/inject(事件到 app 的映射见 update_map.go)。

import (
	"testing"

	"ada_chat/internal/app"
)

func TestAgentContextRows(t *testing.T) {
	a := &app.App{}
	msg := &app.Message{ID: 5, Role: app.RoleAssistant, Streaming: true}
	a.Bots = []*app.Bot{{ID: 1, Name: "b"}}
	sess := &app.Session{ID: 2, BotID: 1, Messages: []*app.Message{msg}}
	a.Sessions = []*app.Session{sess}

	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "当前时间", Text: "## 当前时间\n2026-12-08"})
	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "工作区上下文", Text: "AGENTS.md 内容"})

	if len(msg.Parts) != 2 {
		t.Fatalf("应记录两条上下文: %+v", msg.Parts)
	}
	if msg.Parts[0].Kind != app.PartContext || msg.Parts[0].Text != "当前时间" ||
		msg.Parts[0].Detail != "## 当前时间\n2026-12-08" || msg.Parts[0].Open {
		t.Fatalf("第一条上下文记录不对（应默认收起）: %+v", msg.Parts[0])
	}

	// 同一来源重复上报(多步循环)只更新时间,不多出一行。
	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "当前时间", Text: "## 当前时间\n2026-12-08 14:00"})
	if len(msg.Parts) != 2 {
		t.Fatalf("同来源不应新增行: %+v", msg.Parts)
	}
	if msg.Parts[0].Detail != "## 当前时间\n2026-12-08 14:00" {
		t.Fatalf("同来源应就地更新正文: %+v", msg.Parts[0])
	}

	// 空来源忽略;结束后的回合不再追加。
	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "  ", Text: "x"})
	if len(msg.Parts) != 2 {
		t.Fatalf("空来源不应记录: %+v", msg.Parts)
	}
	msg.Streaming = false
	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "迟到", Text: "x"})
	if len(msg.Parts) != 2 {
		t.Fatalf("回合结束后不应再追加: %+v", msg.Parts)
	}
}
