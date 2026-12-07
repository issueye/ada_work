package bot

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func TestACPTeamAssignTasksResultCancel(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Engine = &recordingEngine{}
	a.Bots[0].State, a.Bots[1].State = app.BotRunning, app.BotRunning
	a.SetDispatch(func(fn func()) { fn() })
	sess := a.OpenTeamChat(tm.ID)
	s := &Supervisor{app: a}
	r := &instance{acpBindings: map[string]acpBinding{"s1": {BotID: 1, SessionID: sess.ID}}}

	assign, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": "小B", "title": "修复登录页", "brief": "统一错误码",
		"wait": false, "key": "k1",
	})
	raw, err := s.acpTeamAssign(r, context.Background(), assign)
	if err != nil {
		t.Fatalf("team/assign 失败: %v", err)
	}
	task, ok := raw.(app.TeamTask)
	if !ok || task.ID == 0 || task.Status != app.TeamTaskRunning || task.SessionID == 0 {
		t.Fatalf("assign 结果不符: %#v", raw)
	}

	list, _ := json.Marshal(map[string]any{"sessionId": "s1"})
	raw, err = s.acpTeamTasks(r, list)
	if err != nil {
		t.Fatalf("team/tasks 失败: %v", err)
	}
	payload, ok := raw.(map[string]any)
	if !ok || len(payload["tasks"].([]*app.TeamTask)) != 1 {
		t.Fatalf("tasks 结果不符: %#v", raw)
	}

	// 完成这一轮，任务结果可读。
	memberSess := a.SessionByID(task.SessionID)
	a.BotTurnDone(2, lastAssistantTurn(memberSess), "已修复 src/login.tsx")
	resParams, _ := json.Marshal(map[string]any{"sessionId": "s1", "taskId": task.ID, "maxChars": 100})
	raw, err = s.acpTeamResult(r, resParams)
	if err != nil {
		t.Fatalf("team/result 失败: %v", err)
	}
	res, ok := raw.(map[string]any)
	if !ok || !strings.Contains(res["text"].(string), "src/login.tsx") || res["status"] != app.TeamTaskDone {
		t.Fatalf("result 不符: %#v", raw)
	}

	// 第二个任务：取消。
	assign2, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": "小B", "title": "补测试", "brief": "补充用例", "wait": false,
	})
	raw, err = s.acpTeamAssign(r, context.Background(), assign2)
	if err != nil {
		t.Fatal(err)
	}
	task2 := raw.(app.TeamTask)
	cancel, _ := json.Marshal(map[string]any{"sessionId": "s1", "taskId": task2.ID})
	if _, err := s.acpTeamCancel(r, cancel); err != nil {
		t.Fatalf("team/cancel 失败: %v", err)
	}
	if got := a.TeamTaskByID(task2.ID); got.Status != app.TeamTaskCanceled {
		t.Fatalf("取消状态不对: %+v", got)
	}
}

func lastAssistantTurn(s *app.Session) int {
	if s == nil {
		return 0
	}
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].Role == app.RoleAssistant {
			return s.Messages[i].ID
		}
	}
	return 0
}
