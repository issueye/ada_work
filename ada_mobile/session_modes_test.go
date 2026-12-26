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
