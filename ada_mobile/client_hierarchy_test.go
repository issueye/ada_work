package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// TestMobileClientBotsSessionsHierarchy 守住新的层级：先连客户端，展开客户端
// 上报的机器人，再在每个机器人下列出它自己的会话；新建对话按机器人路由。
func TestMobileClientBotsSessionsHierarchy(t *testing.T) {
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
		t.Fatalf("连接客户端失败: %v", err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "客户端 · 2 个机器人 · 2 个会话")
	waitTextUI(t, tt, "小张")
	waitTextUI(t, tt, "小李")
	waitTextUI(t, tt, "小张的会话")
	waitTextUI(t, tt, "小李的会话")

	// 机器人的顺序在客户端下面，每个机器人后面跟着自己的会话。
	texts := tt.Texts()
	index := func(want string) int {
		for i, text := range texts {
			if text == want {
				return i
			}
		}
		return -1
	}
	iZhang, iZhangSession, iLi, iLiSession := index("小张"), index("小张的会话"), index("小李"), index("小李的会话")
	// 首页上位置：小张 → 小张的会话 → 小李 → 小李的会话。
	if iZhang < 0 || iZhangSession < 0 || iLi < 0 || iLiSession < 0 ||
		!(iZhang < iZhangSession && iZhangSession < iLi && iLi < iLiSession) {
		t.Fatalf("会话没有按机器人分组排序: 小张=%d 会话=%d 小李=%d 会话=%d texts=%v",
			iZhang, iZhangSession, iLi, iLiSession, texts)
	}

	// 点小李的「新建对话」只能建到机器人 2。
	if err := tt.Click("和 小李 新建对话"); err != nil {
		t.Fatalf("小李的新建对话失败: %v", err)
	}
	waitTextUI(t, tt, "新对话")
	fake.mu.Lock()
	gotBot := fake.createBot
	fake.mu.Unlock()
	if gotBot != 2 {
		t.Fatalf("新建会话应路由到小李(bot=2)，实际 %d", gotBot)
	}
	if len(a.sessions.Peek()) != 3 || a.sessions.Peek()[0].BotID != 2 {
		t.Fatalf("新会话应归属机器人 2: %+v", a.sessions.Peek())
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "客户端 · 2 个机器人 · 3 个会话")
	waitTextUI(t, tt, "新对话")

	// 两个机器人下同源原始 id 的会话互不覆盖，点小张的会话打开对应一条。
	if err := tt.Click("打开会话 小张的会话"); err != nil {
		t.Fatalf("打开机器人 1 的会话失败: %v", err)
	}
	waitUntil(t, tt, "打开小张的会话", func() bool {
		return a.screen.Peek() == int(screenChat) && a.activeSession.Peek() == s1
	})
	if a.activeSession.Peek() == s2 {
		t.Fatal("不应打开机器人 2 的同名原始会话 id")
	}
}
