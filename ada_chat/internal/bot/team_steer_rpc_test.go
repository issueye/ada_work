package bot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

type steeringEngine struct {
	recordingEngine
	injectedSession int
	injectedText    string
}

func (e *steeringEngine) InjectContext(sessionID int, text string) error {
	e.injectedSession, e.injectedText = sessionID, text
	return nil
}

// TestRPCTeamProgressAndSteer 守住 leader 的监控/纠偏 RPC 链路：
// team.progress 读执行中的最新正文，team.steer 只允许 leader 注入并进入任务会话。
func TestRPCTeamProgressAndSteer(t *testing.T) {
	a, s, r := teamRPCFixture(t)
	eng := &steeringEngine{}
	a.Engine = eng

	add, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "kind": "requirement", "title": "修复登录页",
		"detail": "错误码统一并覆盖测试。",
	})
	raw, err := s.rpcTeamItemAdd(r, add)
	if err != nil {
		t.Fatal(err)
	}
	item := raw.(*app.TeamItem)
	assign, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "itemId": item.ID, "to": "小B", "title": "修复登录错误码",
		"brief": "按需求执行，先跑测试",
	})
	raw, err = s.rpcTeamAssign(r, context.Background(), assign)
	if err != nil {
		t.Fatal(err)
	}
	task := raw.(app.TeamTask)
	a.BotDelta(task.BotID, task.Turn, "正在统一错误码；下一步补测试。")

	progress, _ := json.Marshal(map[string]any{"sessionId": "s1", "taskId": task.ID})
	raw, err = s.rpcTeamProgress(r, progress)
	if err != nil {
		t.Fatalf("team/progress 失败: %v", err)
	}
	p, ok := raw.(app.TeamTaskProgress)
	if !ok || p.TaskID != task.ID || p.Status != app.TeamTaskRunning ||
		!strings.Contains(p.Progress, "正在统一错误码") {
		t.Fatalf("progress 结果不符: %#v", raw)
	}

	steer, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "taskId": task.ID, "level": "warning",
		"message": "不要改路由表；立即回到错误码统一。",
	})
	raw, err = s.rpcTeamSteer(r, steer)
	if err != nil {
		t.Fatalf("team/steer 失败: %v", err)
	}
	ack, ok := raw.(map[string]any)
	if !ok || ack["taskId"] != task.ID || ack["level"] != app.TeamSteerWarning || ack["injected"] != true {
		t.Fatalf("steer ack 不符: %#v", raw)
	}
	if eng.injectedSession != task.SessionID || !strings.Contains(eng.injectedText, "不要改路由表") {
		t.Fatalf("警告没有注入任务会话: session=%d text=%q", eng.injectedSession, eng.injectedText)
	}
	if got := a.TeamTaskByID(task.ID); got.SteerCount != 1 || got.LastSteerAt.IsZero() {
		t.Fatalf("steer 计数未记录: %+v", got)
	}
	raw, err = s.rpcTeamProgress(r, progress)
	if err != nil || raw.(app.TeamTaskProgress).SteerCount != 1 {
		t.Fatalf("progress 应反映纠偏计数: %#v %v", raw, err)
	}

	// 非 leader 调 team.steer 应被拒绝。
	r2 := &instance{rpcBindings: map[string]rpcBinding{"s2": {BotID: 2}}}
	steer2, _ := json.Marshal(map[string]any{
		"sessionId": "s2", "taskId": task.ID, "level": "hint", "message": "越权",
	})
	if _, err := s.rpcTeamSteer(r2, steer2); err == nil {
		t.Fatal("非 leader 不能 team.steer")
	}
}
