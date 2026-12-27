package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// TestMobileClientBotsSessionsHierarchy 守住新的层级：先连客户端，展开客户端
// 上报的机器人，再在每个机器人下列出它自己的会话；新建旁聊按机器人路由。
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

	// 点小李的「新建会话（选模式）」选 AGENT，只能建到机器人 2。
	if err := tt.Click("和 小李 新建会话（选模式）"); err != nil {
		t.Fatalf("打开小李选模式面板失败: %v", err)
	}
	if err := tt.Click("AGENT 模式 · 全展开对话，过程逐步可见"); err != nil {
		t.Fatalf("小李选 AGENT 新建失败: %v", err)
	}
	waitTextUI(t, tt, "新对话")
	fake.mu.Lock()
	gotBot := fake.createBot
	gotMode := fake.createMode
	fake.mu.Unlock()
	if gotMode != "agent" {
		t.Fatalf("新建应带 execMode=agent，实际 %q", gotMode)
	}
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

// TestMobileReceivesDesktopLiveUpdate 守住桌面端原生会话在手机打开后继续
// 运行时能看到实时推送：桌面新发的 user/message 与 assistant 增量都落到当前
// 会话消息里（session.load 快照之后的新增内容以前不会出现）。
func TestMobileReceivesDesktopLiveUpdate(t *testing.T) {
	sid := control.JoinClientSessionID(1, "s")
	fake := newFakeTransport(control.SessionInfo{ID: sid, Title: "实时对话", UpdatedAt: time.Now(), BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "实时对话")
	if err := tt.Click("打开会话 实时对话"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "实时会话历史加载完", func() bool {
		st := a.chats[sid]
		return st != nil && !st.loading.Peek() && a.screen.Peek() == int(screenChat)
	})

	raw, _ := json.Marshal(map[string]any{
		"role": "user", "content": []map[string]any{{"kind": "text", "text": "桌面新提问"}},
	})
	fake.pushUpdate(control.Update{SessionID: sid, Kind: session.TypeUserMessage, Data: raw})
	// 桌面端发起的轮次也要进入生成态：页头「正在回复…」、停止键与首页「生成中」。
	waitUntil(t, tt, "桌面端轮次进入生成态", func() bool {
		st := a.chats[sid]
		return st != nil && st.streaming.Get() && tt.HasText("正在回复…")
	})
	if _, ok := tt.Find("停止"); !ok {
		t.Fatalf("桌面端轮次进行中输入区应显示停止: %v", tt.Texts())
	}
	if !a.sessionBusy(sid) {
		t.Fatal("桌面端轮次进行中首页应把该会话视为生成中")
	}
	fake.pushUpdate(control.Update{
		SessionID: sid, Kind: control.UpdateAssistantReasoning, Data: json.RawMessage(`{"text":"先查一下天气"}`),
	})
	waitTextUI(t, tt, "思考中…")
	fake.pushUpdate(control.Update{
		SessionID: sid, Kind: control.UpdateAssistantDelta, Data: json.RawMessage(`{"text":"桌面实时回复"}`),
	})
	waitTextUI(t, tt, "桌面新提问")
	waitTextUI(t, tt, "桌面实时回复")
	fake.pushUpdate(control.Update{SessionID: sid, Kind: session.TypeTurnEnd})
	waitUntil(t, tt, "桌面实时回复完成态", func() bool {
		st := a.chats[sid]
		return st != nil && st.lastAssistant != nil && st.lastAssistant.done.Get() && !st.streaming.Get()
	})
	waitTextContaining(t, tt, "已完成 · 1 段思考")
	if tt.HasText("思考中…") {
		t.Fatal("轮次结束后不应继续显示思考中")
	}
	if tt.HasText("思考过程") {
		t.Fatal("轮次结束后思考过程应默认收起")
	}
	if err := tt.Click("展开过程"); err != nil {
		t.Fatalf("展开过程失败: %v", err)
	}
	waitTextContaining(t, tt, "已思考")
	if err := tt.Click("展开思考过程"); err != nil {
		t.Fatalf("展开思考过程失败: %v", err)
	}
	waitTextUI(t, tt, "先查一下天气")

	// 这条桌面 user/message 只应生成一个用户气泡，后续可继续按正常会话消息追加。
	count := 0
	for _, m := range a.chats[sid].messages.Peek() {
		if m.mine && m.text.Peek() == "桌面新提问" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("桌面实时用户消息应只出现一次，实际 %d", count)
	}
}

// TestMobileDesktopTurnInterruptedOnDisconnect 守住桌面端驱动的轮次在连接断开时
// 的收尾：不会永远停在「正在回复…/思考中…」，已输出的内容收成「已中断」过程摘要。
func TestMobileDesktopTurnInterruptedOnDisconnect(t *testing.T) {
	sid := control.JoinClientSessionID(1, "s")
	fake := newFakeTransport(control.SessionInfo{ID: sid, Title: "断线中的桌面轮次", UpdatedAt: time.Now(), BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "断线中的桌面轮次")
	if err := tt.Click("打开会话 断线中的桌面轮次"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "会话历史加载完", func() bool {
		st := a.chats[sid]
		return st != nil && !st.loading.Peek()
	})

	raw, _ := json.Marshal(map[string]any{
		"role": "user", "content": []map[string]any{{"kind": "text", "text": "桌面发起"}},
	})
	fake.pushUpdate(control.Update{SessionID: sid, Kind: session.TypeUserMessage, Data: raw})
	fake.pushUpdate(control.Update{SessionID: sid, Kind: control.UpdateAssistantReasoning, Data: json.RawMessage(`{"text":"思考一半"}`)})
	fake.pushUpdate(control.Update{SessionID: sid, Kind: control.UpdateAssistantDelta, Data: json.RawMessage(`{"text":"输出一半"}`)})
	waitUntil(t, tt, "桌面轮次运行中", func() bool {
		st := a.chats[sid]
		return st != nil && st.streaming.Get() && st.lastAssistant != nil && !st.lastAssistant.done.Peek()
	})
	waitTextUI(t, tt, "停止")

	// 没有 turn/end 的意外断线（或手动断开）必须把未完成轮次标成已中断。
	a.disconnect()
	tt.Frame()
	st := a.chats[sid]
	if st == nil {
		t.Fatal("断开不应丢掉会话缓存")
	}
	if st.streaming.Get() {
		t.Fatal("断开后会话不应仍处于 streaming")
	}
	var assistant *chatMessage
	for _, m := range st.messages.Peek() {
		if !m.mine {
			assistant = m
		}
	}
	if assistant == nil || !assistant.done.Get() || !assistant.interrupted.Get() {
		t.Fatalf("未完成助手消息应收尾为已中断: %+v", assistant)
	}
	if _, ok := tt.Find("停止"); ok {
		t.Fatal("断开后输入区不应仍显示停止")
	}
	waitTextContaining(t, tt, "已中断")
}
