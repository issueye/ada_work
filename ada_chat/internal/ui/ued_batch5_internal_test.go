package ui

// UED 批5 重建/语义守卫:队列/产出行级复用等值、
// 留言行不随逐秒 meta 重建、任务筛选已中断单列。

import (
	"fmt"
	"testing"
	"time"

	"ada_chat/internal/app"
)

func TestUEDQueueAndOutputRowReuseIdentity(t *testing.T) {
	if !(queueRowItem{ID: "a"}).Equal(queueRowItem{ID: "a"}) {
		t.Fatal("同 id 队列行应复用")
	}
	if (queueRowItem{ID: "a"}).Equal(queueRowItem{ID: "b"}) {
		t.Fatal("异 id 队列行不应复用")
	}
	base := outputRowItem{Key: "turn:/x.md", File: outputFileSnap{
		Path: "/x.md", Exists: true, Size: 10, ModTime: time.Unix(1, 0)}}
	same := base
	if !base.Equal(same) {
		t.Fatal("未变产出行应复用")
	}
	grown := base
	grown.File.Size = 11
	if base.Equal(grown) {
		t.Fatal("文件大小变化应只重建本行刷新说明")
	}
	gone := base
	gone.File.Exists = false
	if base.Equal(gone) {
		t.Fatal("文件消失应只重建本行刷新禁用态")
	}
}

func TestUEDTaskFilterInterruptedSeparate(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	sub := func(child, status string) string {
		return fmt.Sprintf(`{"subagent":{"childSessionId":%q,"agent":"execute",`+
			`"description":%q,"status":%q,"startedAt":%q,"endedAt":%q}}`,
			child, child, status,
			now.Add(-time.Hour).Format(time.RFC3339), now.Format(time.RFC3339))
	}
	mk := func(id, status string) *app.ToolCall {
		return &app.ToolCall{ID: id, Name: "subagent", State: app.ToolDone,
			Details: sub(id, status)}
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir()}},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "主会话",
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{{ID: 11, Role: app.RoleAssistant, At: now,
				Tools: []*app.ToolCall{
					mk("c-fail", "error"), mk("c-stop", "stopped"),
					mk("c-timeout", "timeout"),
				}}}}},
	}
	u := New(a)
	rows := u.collectTaskRows(now)
	byFilter := map[int]int{}
	for _, r := range rows {
		byFilter[r.Filter]++
	}
	if byFilter[taskFilterFailed] != 1 || byFilter[taskFilterInterrupted] != 2 {
		t.Fatalf("失败应 1、已中断(停止+超时)应 2,实际 %+v rows=%+v",
			byFilter, rows)
	}
	if taskFilterLabels[taskFilterInterrupted] != "已中断" {
		t.Fatalf("已中断筛选标签不对: %v", taskFilterLabels)
	}
}
