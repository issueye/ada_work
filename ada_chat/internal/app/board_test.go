package app

import (
	"testing"
	"time"
)

// TestBotBoardAggregates 批 M:看板聚合只收直聊会话,工具健康与监听事件现算。
func TestBotBoardAggregates(t *testing.T) {
	now := time.Now()
	a := &App{Sessions: []*Session{
		{ID: 1, BotID: 7, Updated: now.Add(-time.Hour), Messages: []*Message{
			{Role: RoleAssistant, Tools: []*ToolCall{
				{Name: "read_file", State: ToolDone},
				{Name: "edit_file", State: ToolFailed},
				{Name: "edit_file", State: ToolFailed},
			}},
		}, WatchEvents: []BotWatchEvent{{Level: "hint", Text: "a"}, {Level: "warning", Text: "b"}}},
		{ID: 2, BotID: 7, TaskID: 9, Updated: now},
		{ID: 3, BotID: 8, Updated: now},
		{ID: 4, BotID: 7, Archived: true, Updated: now},
		{ID: 5, BotID: 7, Updated: now.Add(-2 * time.Hour), Messages: []*Message{
			{Role: RoleAssistant, Streaming: true},
		}},
	}}
	board := a.BotBoard(7)
	if len(board) != 2 || board[0].Session.ID != 5 || board[1].Session.ID != 1 {
		t.Fatalf("应只收直聊且运行中在前: %+v", board)
	}
	bs := board[1]
	if bs.ToolTotal != 3 || bs.ToolFailed != 2 || bs.ToolStreak != 2 || bs.LastTool != "edit_file" {
		t.Fatalf("工具健康算错: %+v", bs)
	}
	if len(bs.WatchEvents) != 2 || bs.WatchEvents[0].Text != "b" {
		t.Fatalf("监听事件应新→旧: %+v", bs.WatchEvents)
	}
}
