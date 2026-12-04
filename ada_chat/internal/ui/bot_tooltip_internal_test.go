package ui

import (
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestBotTooltipShowsWaiting 守住等待唤醒不再常驻机器人行后,tooltip 仍包含目标。
func TestBotTooltipShowsWaiting(t *testing.T) {
	b := &app.Bot{ID: 2, Name: "小助手", State: app.BotRunning, Workspace: "E:/a"}
	got := botTooltip(b, []string{"小跑"}, "")
	if !strings.Contains(got, "等待 小跑") {
		t.Fatalf("tooltip 应包含等待目标: %q", got)
	}
}
