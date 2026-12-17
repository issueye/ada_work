package bot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestRPCTeamAssignBranchFromSession 守住 team_assign 的 branchFromSessionId 透传：
// RPC 层把来源会话交给 App 后得到独立分支任务，原会话不改；非法来源明确报错。
func TestRPCTeamAssignBranchFromSession(t *testing.T) {
	a, s, r := teamRPCFixture(t)
	source, err := a.NewBotSession(2)
	if err != nil {
		t.Fatal(err)
	}
	source.Title = "登录页分析"
	source.TeamID = a.TeamOfBot(2).ID
	source.Messages = []*app.Message{
		{ID: 990001, Role: app.RoleUser, Text: "先分析登录页"},
		{ID: 990002, Role: app.RoleAssistant, Text: "已定位到 auth.ts 的错误码映射"},
	}
	before := len(source.Messages)

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": 2, "title": "按分析修错误码", "brief": "沿用已有分析",
		"branchFromSessionId": source.ID,
	})
	raw, err := s.rpcTeamAssign(r, context.Background(), params)
	if err != nil {
		t.Fatalf("team/assign branchFromSessionId 失败: %v", err)
	}
	task, ok := raw.(app.TeamTask)
	if !ok || task.ID == 0 || task.Status != app.TeamTaskRunning {
		t.Fatalf("分支任务结果不对: %#v", raw)
	}
	if task.BranchFromSessionID != source.ID || task.SessionID == 0 || task.SessionID == source.ID {
		t.Fatalf("应产生新的分支会话并记下来源: %+v", task)
	}
	branch := a.SessionByID(task.SessionID)
	if branch == nil || branch.BranchFromSessionID != source.ID || branch.TaskID != task.ID {
		t.Fatalf("分支会话状态不对: %+v", branch)
	}
	if len(source.Messages) != before || source.TaskID != 0 {
		t.Fatalf("来源会话不应被任务修改: %+v", source)
	}
	if !strings.Contains(branch.PendingHistory, "已定位到 auth.ts 的错误码映射") {
		t.Fatalf("分支应保留来源上下文: %q", branch.PendingHistory)
	}

	// 用 leader 的会话做分支来源应被拒绝。
	bad, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": 2, "title": "错源", "brief": "x",
		"branchFromSessionId": r.rpcBindings["s1"].SessionID,
	})
	if _, err := s.rpcTeamAssign(r, context.Background(), bad); err == nil ||
		!strings.Contains(err.Error(), "不属于目标成员") {
		t.Fatalf("别人的会话当分支来源应被拒绝: %v", err)
	}
}
