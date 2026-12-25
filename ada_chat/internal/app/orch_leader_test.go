package app

// OpenLeaderChat 打开 leader 自己的会话;没有编排的机器人打开失败。

import "testing"

func TestOpenLeaderChat(t *testing.T) {
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "通用助手", Workspace: t.TempDir()},
		{ID: 2, Name: "项目经理", Workspace: t.TempDir()},
	}}
	if a.OpenLeaderChat(1) {
		t.Fatal("没有编排时不应打开 leader 会话")
	}
	if _, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}}); err != nil {
		t.Fatalf("建编排失败: %v", err)
	}
	if !a.OpenLeaderChat(1) {
		t.Fatal("有编排时应能打开 leader 会话")
	}
	if s := a.Current(); s == nil || s.BotID != 1 {
		t.Fatalf("leader 会话应属于 bot1: %+v", s)
	}
	// 再次打开复用已有会话,不重复建。
	before := len(a.Sessions)
	if !a.OpenLeaderChat(1) || len(a.Sessions) != before {
		t.Fatal("应复用 leader 已有会话")
	}
}
