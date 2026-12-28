package ui

// 赵云评审低 13:图标轨搜索状态跨宽度不残留——窄窗开搜索
// 浮层后拉宽再收窄,浮层不突然弹回。

import (
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestRailSearchNotResidualAcrossWidth(t *testing.T) {
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", State: app.BotRunning}},
		Sessions: []*app.Session{{ID: 1, BotID: 1, Title: "主会话"}},
		ActiveID: 1,
	}
	u := New(a)
	narrow := hostui.NewTester(u.Root(), 760, 900)
	narrow.Frame()
	u.railSearch = true
	u.query = "主"
	narrow.Frame()
	if !u.railSearch {
		t.Fatal("窄窗搜索浮层应保持打开")
	}
	wide := hostui.NewTester(u.Root(), 1280, 900)
	wide.Frame()
	if u.railSearch {
		t.Fatal("拉宽后图标轨搜索状态应清掉")
	}
	if u.query != "主" {
		t.Fatal("搜索词应保留在宽侧栏搜索框,不静默丢")
	}
	narrow2 := hostui.NewTester(u.Root(), 760, 900)
	narrow2.Frame()
	if u.railSearch {
		t.Fatal("再收窄不应弹回搜索浮层")
	}
}
