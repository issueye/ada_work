package bot

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// botTaskRPCFixture 造一个能派单的编排:小A 是 leader,s1 是它的 leader 会话。
func botTaskRPCFixture(t *testing.T) (*app.App, *Supervisor, *instance) {
	t.Helper()
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	a.Engine = &recordingEngine{}
	a.Bots[0].State, a.Bots[1].State = app.BotRunning, app.BotRunning
	a.SetDispatch(func(fn func()) { fn() })
	a.OpenLeaderChat(tm.LeaderID)
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1, SessionID: a.Current().ID}}}
	return a, s, r
}

func TestRPCBotTaskAssignTasksResultCancel(t *testing.T) {
	a, s, r := botTaskRPCFixture(t)

	assign, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": 2, "title": "修复登录页", "brief": "统一错误码",
		"wait": false, "key": "k1",
	})
	raw, err := s.rpcBotTaskAssign(r, context.Background(), assign)
	if err != nil {
		t.Fatalf("bot.task/assign 失败: %v", err)
	}
	task, ok := raw.(app.BotTask)
	if !ok || task.ID == 0 || task.Status != app.BotTaskRunning || task.SessionID == 0 {
		t.Fatalf("assign 结果不符: %#v", raw)
	}

	list, _ := json.Marshal(map[string]any{"sessionId": "s1"})
	raw, err = s.rpcBotTaskList(r, list)
	if err != nil {
		t.Fatalf("bot.task/tasks 失败: %v", err)
	}
	payload, ok := raw.(map[string]any)
	if !ok || len(payload["tasks"].([]*app.BotTask)) != 1 {
		t.Fatalf("tasks 结果不符: %#v", raw)
	}

	// 完成这一轮，任务结果可读。
	memberSess := a.SessionByID(task.SessionID)
	a.BotTurnDone(2, lastAssistantTurn(memberSess), "已修复 src/login.tsx")
	resParams, _ := json.Marshal(map[string]any{"sessionId": "s1", "taskId": task.ID, "maxChars": 100})
	raw, err = s.rpcBotTaskResult(r, resParams)
	if err != nil {
		t.Fatalf("bot.task/result 失败: %v", err)
	}
	res, ok := raw.(map[string]any)
	if !ok || !strings.Contains(res["text"].(string), "src/login.tsx") || res["status"] != app.BotTaskDone {
		t.Fatalf("result 不符: %#v", raw)
	}

	// 第二个任务：取消。
	assign2, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": 2, "title": "补测试", "brief": "补充用例", "wait": false,
	})
	raw, err = s.rpcBotTaskAssign(r, context.Background(), assign2)
	if err != nil {
		t.Fatal(err)
	}
	task2 := raw.(app.BotTask)
	cancel, _ := json.Marshal(map[string]any{"sessionId": "s1", "taskId": task2.ID})
	if _, err := s.rpcBotTaskCancel(r, cancel); err != nil {
		t.Fatalf("bot.task/cancel 失败: %v", err)
	}
	if got := a.BotTaskByID(task2.ID); got.Status != app.BotTaskCanceled {
		t.Fatalf("取消状态不对: %+v", got)
	}
}

// TestRPCBotTaskAssignReusesSession 守住 bot_task_assign 的 reuseSessionId 透传:
// leader 可以指定成员的已有会话，而不是每次都新建任务会话。
func TestRPCBotTaskAssignReusesSession(t *testing.T) {
	a, s, r := botTaskRPCFixture(t)
	_ = a.OrchestrationOf(1)
	old, err := a.NewBotSession(2)
	if err != nil {
		t.Fatal(err)
	}
	old.Title = "成员旧会话"
	old.Messages = []*app.Message{{ID: 9001, Role: app.RoleUser, Text: "之前排查到错误码映射"}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": 2, "title": "继续旧会话", "brief": "接着上次的登录页问题",
		"reuseSessionId": old.ID, "wait": false,
	})
	raw, err := s.rpcBotTaskAssign(r, context.Background(), params)
	if err != nil {
		t.Fatalf("复用旧会话的 bot_task_assign 失败: %v", err)
	}
	task, ok := raw.(app.BotTask)
	if !ok || task.SessionID != old.ID || task.ReuseSessionID != old.ID || task.Status != app.BotTaskRunning {
		t.Fatalf("assign 应复用旧会话而不是新建: %#v", raw)
	}
	if got := a.SessionByID(old.ID); got == nil || got.TaskID != task.ID || got.Title != "成员旧会话" {
		t.Fatalf("旧会话应绑定新任务并保留原标题: %+v", got)
	}
}

// TestRPCBotTaskAssignRequiresNumericBotID 守住 bot_task_assign 的 to 只接受成员数字 botId：
// 名字(即使唯一)、数字字符串和空值都要拒绝，不能退回按名字解析。
func TestRPCBotTaskAssignRequiresNumericBotID(t *testing.T) {
	_, s, r := botTaskRPCFixture(t)
	for _, to := range []any{"小B", "2", "", 0, -1} {
		params, _ := json.Marshal(map[string]any{
			"sessionId": "s1", "to": to, "title": "目标校验", "brief": "x", "wait": false,
		})
		if _, err := s.rpcBotTaskAssign(r, context.Background(), params); err == nil {
			t.Fatalf("to=%#v 应被拒绝，bot_task_assign 只能使用数字 botId", to)
		} else if !strings.Contains(err.Error(), "数字") && !strings.Contains(err.Error(), "botId") {
			t.Fatalf("拒绝信息应说明必须使用数字 botId: %v", err)
		}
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

// 任务对象归界面线程所有。RPC 结果必须是快照:出了 OnUI 还拿着那个指针读,
// 界面线程同时改状态、追加冲突清单,就是数据竞争。
func TestBotTaskRPCResultsAreSnapshots(t *testing.T) {
	a, s, r := botTaskRPCFixture(t)

	assign, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": 2, "title": "修复登录页", "brief": "统一错误码", "wait": false,
	})
	raw, err := s.rpcBotTaskAssign(r, context.Background(), assign)
	if err != nil {
		t.Fatalf("bot.task/assign 失败: %v", err)
	}
	snap := raw.(app.BotTask)
	live := a.BotTaskByID(snap.ID)
	if live == nil || live.Status != app.BotTaskRunning {
		t.Fatalf("任务应已在跑: %+v", live)
	}
	// 快照取在登记发起方之后,回给模型的内容是完整的。
	if snap.OriginBotID != 1 {
		t.Fatalf("快照应带上发起方: %+v", snap)
	}
	// 之后再改原对象,不影响已经交出去的结果。
	live.Status = app.BotTaskFailed
	if snap.Status != app.BotTaskRunning {
		t.Fatal("assign 的结果不该跟着原对象变")
	}

	list, _ := json.Marshal(map[string]any{"sessionId": "s1"})
	raw, err = s.rpcBotTaskList(r, list)
	if err != nil {
		t.Fatalf("bot.task/tasks 失败: %v", err)
	}
	tasks := raw.(map[string]any)["tasks"].([]*app.BotTask)
	if len(tasks) != 1 || tasks[0] == live || tasks[0].Status != app.BotTaskFailed {
		t.Fatalf("tasks 应是一份当前内容的拷贝: %+v", tasks)
	}

	// 这个任务已经结束了,取消会报错;再派一个能取消的。
	live.Status = app.BotTaskQueued
	a.Bots[1].State = app.BotStopped
	raw, err = s.rpcBotTaskAssign(r, context.Background(), assign)
	if err != nil {
		t.Fatal(err)
	}
	cancel, _ := json.Marshal(map[string]any{"sessionId": "s1", "taskId": raw.(app.BotTask).ID})
	raw, err = s.rpcBotTaskCancel(r, cancel)
	if err != nil {
		t.Fatalf("bot.task/cancel 失败: %v", err)
	}
	got := raw.(*app.BotTask)
	if got == a.BotTaskByID(got.ID) || got.Status != app.BotTaskCanceled {
		t.Fatalf("cancel 应返回一份已取消内容的拷贝: %+v", got)
	}
}

// 快照要拷到每一个切片/映射字段:漏一个,那一块就还和界面线程共享底层数组。
// 按反射遍历字段,以后加了新字段这里会跟着查。
func TestTaskSnapshotCopiesEverySlice(t *testing.T) {
	src := &app.BotTask{ID: 7, Status: app.BotTaskRunning}
	v := reflect.ValueOf(src).Elem()
	typ := v.Type()
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		switch f.Type.Kind() {
		case reflect.Slice:
			v.Field(i).Set(reflect.MakeSlice(f.Type, 2, 8))
		case reflect.Map:
			v.Field(i).Set(reflect.MakeMap(f.Type))
		}
	}

	snap := taskSnapshot(src)
	got := reflect.ValueOf(snap)
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		switch f.Type.Kind() {
		case reflect.Slice:
			if got.Field(i).Len() != 2 || got.Field(i).Pointer() == v.Field(i).Pointer() {
				t.Errorf("%s 没有连底层数组一起拷", f.Name)
			}
		case reflect.Map:
			if got.Field(i).Pointer() == v.Field(i).Pointer() {
				t.Errorf("%s 还是原来那张表", f.Name)
			}
		}
	}
	if snap.ID != 7 || snap.Status != app.BotTaskRunning {
		t.Fatalf("普通字段应原样拷过来: %+v", snap)
	}
	if empty := taskSnapshot(nil); empty.ID != 0 || empty.Status != "" || empty.Conflicts != nil {
		t.Fatalf("nil 应得到零值: %+v", empty)
	}
}

// 批C:RPC bot.task.assign 透传 briefRefs,快照带回;形态不对报错。
func TestRPCBotTaskAssignBriefRefs(t *testing.T) {
	a, s, r := botTaskRPCFixture(t)
	// leader 会话带契约:briefRefs 对照它校验(评审低 12)。
	if cur := a.Current(); cur != nil {
		cur.Messages = append(cur.Messages, &app.Message{ID: 901, Role: app.RoleAssistant,
			Brief: &app.TaskBrief{
				Deliverables: []app.BriefItem{{ID: "D1", Text: "交付"}},
				Acceptance:   []app.BriefItem{{ID: "A1", Text: "验收"}},
			}})
	}
	assign, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": 2, "title": "修复登录页", "brief": "统一错误码",
		"wait": false, "briefRefs": []string{"a1", "D1"},
	})
	raw, err := s.rpcBotTaskAssign(r, context.Background(), assign)
	if err != nil {
		t.Fatal(err)
	}
	task := raw.(app.BotTask)
	if len(task.BriefRefs) != 2 || task.BriefRefs[0] != "A1" {
		t.Fatalf("RPC 应透传 briefRefs: %+v", task.BriefRefs)
	}
	if got := a.BotTaskByID(task.ID); got == nil || len(got.BriefRefs) != 2 {
		t.Fatalf("任务落盘应带 briefRefs: %+v", got)
	}
	bad, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": 2, "title": "坏引用", "brief": "x", "briefRefs": []string{"bogus"},
	})
	if _, err := s.rpcBotTaskAssign(r, context.Background(), bad); err == nil {
		t.Fatal("形态不对的 briefRefs 应经 RPC 报错")
	}
}
