package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

func accessNode(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	ai, ok := accessInfo(tt, name)
	if !ok {
		t.Fatalf("找不到可访问控件 %q", name)
	}
	return ai
}

// TestMobileBotSessionsCollapse 守住首页机器人会话的收起/展开：
// 默认展开；点机器人头收起只隐藏该机器人的会话，其它机器人不受影响；
// 搜索时强制展开以显示匹配结果，清空搜索恢复之前的收起状态；再点可重新展开。
func TestMobileBotSessionsCollapse(t *testing.T) {
	s1 := control.JoinClientSessionID(1, "s")
	s2 := control.JoinClientSessionID(2, "s")
	fake := newFakeTransport(
		control.SessionInfo{ID: s1, Title: "小张的会话", UpdatedAt: time.Now(), BotID: 1},
		control.SessionInfo{ID: s2, Title: "小李的会话", UpdatedAt: time.Now().Add(-time.Minute), BotID: 2},
	)
	fake.bots = []control.ClientBotInfo{
		{ID: 1, Name: "小张", Description: "负责代码"},
		{ID: 2, Name: "小李", Description: "负责测试"},
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	waitTextUI(t, tt, "小张的会话")
	waitTextUI(t, tt, "小李的会话")

	// 默认展开：头部是「收起 …」且 Expanded=true，触控区 ≥44。
	collapse := accessNode(t, tt, "收起 小张 的会话")
	if !collapse.Expanded {
		t.Fatal("默认应处于展开状态")
	}
	if collapse.Bounds.W < 44 || collapse.Bounds.H < 44 {
		t.Fatalf("机器人头部触控区不足 44×44: %.0fx%.0f", collapse.Bounds.W, collapse.Bounds.H)
	}

	// 收起小张的会话：只隐藏小张的会话，小李的仍可见。
	if err := tt.Click("收起 小张 的会话"); err != nil {
		t.Fatalf("收起小张会话失败: %v", err)
	}
	waitUntil(t, tt, "小张会话收起", func() bool { return !tt.HasText("小张的会话") })
	if !tt.HasText("小李的会话") || !tt.HasText("小张") || !tt.HasText("1 个会话") {
		t.Fatalf("收起后应保留机器人标题/计数与其它机器人会话: %v", tt.Texts())
	}
	expand := accessNode(t, tt, "展开 小张 的会话")
	if expand.Expanded {
		t.Fatal("收起后 Expanded 应为 false")
	}
	if !tt.HasText("负责代码 · 已收起") {
		t.Fatalf("收起后应显示已收起提示: %v", tt.Texts())
	}
	shotUI(t, tt, "mobile-home-bot-collapsed.png")

	// 搜索时强制展开：收起状态下搜「小张」也能看到它的会话。
	focusField(t, tt, "搜索会话")
	tt.Type("小张")
	tt.Frame()
	waitTextUI(t, tt, "小张的会话")
	if !accessNode(t, tt, "收起 小张 的会话").Expanded {
		t.Fatal("搜索时应强制展开该机器人的会话")
	}
	if tt.HasText("小李的会话") {
		t.Fatalf("搜索应只留匹配会话: %v", tt.Texts())
	}

	// 清空搜索后恢复之前的收起状态。
	focusField(t, tt, "搜索会话")
	tt.Type("")
	a.search.Set("")
	tt.Frame()
	waitUntil(t, tt, "清空搜索恢复收起", func() bool { return !tt.HasText("小张的会话") })
	if !tt.HasText("小李的会话") {
		t.Fatal("清空搜索后其它机器人会话应恢复显示")
	}

	// 再次点击展开。
	if err := tt.Click("展开 小张 的会话"); err != nil {
		t.Fatalf("展开小张会话失败: %v", err)
	}
	waitTextUI(t, tt, "小张的会话")
	if !accessNode(t, tt, "收起 小张 的会话").Expanded {
		t.Fatal("展开后 Expanded 应为 true")
	}
}

// TestMobileChatHeaderShowsBot 守住聊天页头标出当前机器人：多机器人场景下，
// 进入某个会话后页头右侧显示「机器人名 · 在线」，一眼知道在跟谁聊。
func TestMobileChatHeaderShowsBot(t *testing.T) {
	s1 := control.JoinClientSessionID(1, "s")
	s2 := control.JoinClientSessionID(2, "s")
	fake := newFakeTransport(
		control.SessionInfo{ID: s1, Title: "小张的会话", UpdatedAt: time.Now(), BotID: 1},
		control.SessionInfo{ID: s2, Title: "小李的会话", UpdatedAt: time.Now().Add(-time.Minute), BotID: 2},
	)
	fake.bots = []control.ClientBotInfo{
		{ID: 1, Name: "小张", Description: "负责代码"},
		{ID: 2, Name: "小李", Description: "负责测试"},
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	waitTextUI(t, tt, "小李的会话")
	if err := tt.Click("打开会话 小李的会话"); err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	waitTextUI(t, tt, "小李的会话")
	waitTextUI(t, tt, "小李 · 在线")
	if tt.HasText("小张 · 在线") {
		t.Fatal("聊天页头不应显示其它机器人的名字")
	}
}
