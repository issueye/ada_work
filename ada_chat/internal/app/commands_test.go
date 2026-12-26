package app

import (
	"strings"
	"testing"
	"time"
)

// 摘要指令走旁聊:主会话消息/plan 不动,旁聊带记录生成,切过去看结果。
func TestRunSummaryCommandSideSession(t *testing.T) {
	now := time.Now()
	a := &App{
		nextID:   100,
		Bots:     []*Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir()}},
		ActiveID: 1,
		Sessions: []*Session{{
			ID: 1, BotID: 1, Title: "分析 ada_kaki", Kind: SessionKindMain,
			ExecMode: ExecModeRobot, Updated: now,
			Messages: []*Message{
				{ID: 2, Role: RoleUser, Text: "升级 mygo", At: now},
				{ID: 3, Role: RoleAssistant, Text: "已升级并推送", At: now,
					Report: &ExecReport{Conclusion: "mygo 1.0 迁移完成", Unfinished: []string{"真机验"}}},
			},
		}},
	}
	side, err := a.RunSummaryCommand(1)
	if err != nil {
		t.Fatal(err)
	}
	if !side.IsSideSession() || a.ActiveID != side.ID {
		t.Fatalf("应切到旁聊: kind=%q active=%d side=%d", side.Kind, a.ActiveID, side.ID)
	}
	if !strings.HasPrefix(side.Title, "摘要 · ") {
		t.Fatalf("旁聊标题应明示摘要: %q", side.Title)
	}
	main := a.SessionByID(1)
	if len(main.Messages) != 2 || main.PendingContext != nil {
		t.Fatalf("主会话不应被污染: msgs=%d pending=%v", len(main.Messages), main.PendingContext)
	}
	if len(side.Messages) < 1 || !strings.Contains(side.Messages[0].Text, "摘要") {
		t.Fatalf("旁聊应有摘要请求: %+v", side.Messages)
	}
	joined := strings.Join(side.PendingContext, "\n") + side.PendingPreamble
	for _, want := range []string{"升级 mygo", "mygo 1.0 迁移完成", "真机验", "不要调用工具"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("随附记录应含 %q,实际: %q", want, joined)
		}
	}
	if _, err := a.RunSummaryCommand(999); err == nil {
		t.Fatal("不存在的会话应报错")
	}
	empty := &Session{ID: 9, BotID: 1, Title: "空", Kind: SessionKindSide}
	a.Sessions = append(a.Sessions, empty)
	if _, err := a.RunSummaryCommand(9); err == nil {
		t.Fatal("空会话应报错,不建空旁聊")
	}
}
