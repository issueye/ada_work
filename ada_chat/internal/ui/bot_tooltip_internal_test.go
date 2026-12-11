package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestBotTooltipShowsWaiting 守住等待唤醒不再常驻机器人行后,tooltip 仍包含目标。
func TestBotTooltipShowsWaiting(t *testing.T) {
	b := &app.Bot{ID: 2, Name: "小助手", State: app.BotRunning, Workspace: "E:/a"}
	got := botTooltip(&app.App{}, b, []string{"小跑"}, "")
	if !strings.Contains(got, "等待 小跑") {
		t.Fatalf("tooltip 应包含等待目标: %q", got)
	}
}

// TestBotTooltipShowsHome 守住「机器人行悬停能看到家目录」:技能/记忆放在哪,
// 用户不必去翻配置文件。
func TestBotTooltipShowsHome(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()
	a := &app.App{}
	b := &app.Bot{ID: 3, Name: "小助手", State: app.BotRunning}
	got := botTooltip(a, b, nil, "")
	if !strings.Contains(got, "家目录") || !strings.Contains(got, a.BotHome(3)) {
		t.Fatalf("tooltip 应包含家目录: %q", got)
	}
}
