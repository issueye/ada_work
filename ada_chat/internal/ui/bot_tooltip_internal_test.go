package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
	"ada_chat/internal/bus"
)

// TestBotTooltipShowsBus 守住总线订阅/队列在机器人悬停里可见。
func TestBotTooltipShowsBus(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()
	b := &app.Bot{ID: 1, Name: "小助手", State: app.BotRunning}
	a := &app.App{
		Bots:     []*app.Bot{b, {ID: 2, Name: "另一个", State: app.BotRunning}},
		Sessions: []*app.Session{{ID: 5, BotID: 1}},
	}
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if _, err := a.BusPublish(2, 6, bus.PublishRequest{Topic: "topic/x", Text: "事件"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	got := botTooltip(a, b, nil, "")
	if !strings.Contains(got, "总线订阅 1") || !strings.Contains(got, "总线队列 1") {
		t.Fatalf("tooltip 应显示总线订阅与队列: %q", got)
	}
}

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
