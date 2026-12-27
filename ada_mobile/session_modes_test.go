package main

import (
	"sort"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// 同机器人主会话永远排在旁聊前,其余按更新倒序。
func TestSessionLessMainFirst(t *testing.T) {
	now := time.Now()
	list := []control.SessionInfo{
		{ID: "side-new", BotID: 1, Kind: "side", UpdatedAt: now},
		{ID: "main-old", BotID: 1, Kind: "main", UpdatedAt: now.Add(-time.Hour)},
		{ID: "side-old", BotID: 1, Kind: "side", UpdatedAt: now.Add(-2 * time.Hour)},
	}
	sort.SliceStable(list, sessionLess(list))
	if list[0].ID != "main-old" || list[1].ID != "side-new" {
		t.Fatalf("主会话应优先: %v", list)
	}
}

// 批 F：选模式面板创建前明示落成主会话还是旁聊（按目录 kind）。
func TestCreateKindLabel(t *testing.T) {
	a := newApp()
	if got := a.createKindLabel(1); got != "新建主会话" {
		t.Fatalf("无主会话时应明示新建主会话: %s", got)
	}
	a.sessions.Set([]control.SessionInfo{{ID: "1:1", BotID: 1, Kind: "main"}})
	if got := a.createKindLabel(1); got != "新建旁聊" {
		t.Fatalf("已有主会话时应明示新建旁聊: %s", got)
	}
	if got := a.createKindLabel(2); got != "新建主会话" {
		t.Fatalf("别的机器人无主会话不应串: %s", got)
	}
	if execModeLabel("robot") != "机器人模式" || execModeLabel("agent") != "AGENT 模式" ||
		execModeLabel("") != "" {
		t.Fatal("模式中文名不符")
	}
}
