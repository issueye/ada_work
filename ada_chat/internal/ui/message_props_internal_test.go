package ui

import (
	"testing"

	"ada_chat/internal/app"
)

// TestMessageRendererPropsModeProjection 守住 message.renderer props
// 的模式投影(批 1):机器人轮带 execMode/kind/brief,AGENT 轮无
// brief 键,旧消息无模式快照时回退会话有效模式。
func TestMessageRendererPropsModeProjection(t *testing.T) {
	a := &app.App{ActiveID: 5}
	a.Bots = []*app.Bot{{ID: 1, Name: "bot"}}
	a.Sessions = []*app.Session{{ID: 5, BotID: 1, Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot}}
	u := &UI{App: a}

	robot := &app.Message{ID: 100, Role: app.RoleAssistant, ExecMode: app.ExecModeRobot,
		Brief: &app.TaskBrief{Goal: "修托盘退出", Kind: "change"}}
	props := u.messageRendererProps(robot)
	if props["execMode"] != app.ExecModeRobot || props["kind"] != app.SessionKindMain {
		t.Fatalf("机器人轮 props 投影不符: %+v", props)
	}
	brief, ok := props["brief"].(*app.BriefInfo)
	if !ok || brief.Goal != "修托盘退出" {
		t.Fatalf("机器人轮 props brief 不符: %+v", props["brief"])
	}

	agent := &app.Message{ID: 101, Role: app.RoleAssistant, ExecMode: app.ExecModeAgent}
	props = u.messageRendererProps(agent)
	if props["execMode"] != app.ExecModeAgent {
		t.Fatalf("AGENT 轮 props 模式不符: %+v", props)
	}
	if _, has := props["brief"]; has {
		t.Fatalf("无契约轮次 props 不应带 brief 键: %+v", props)
	}

	legacy := &app.Message{ID: 102, Role: app.RoleAssistant}
	if got := u.messageRendererProps(legacy)["execMode"]; got != app.ExecModeRobot {
		t.Fatalf("旧消息应回退会话有效模式 robot: %v", got)
	}
}
