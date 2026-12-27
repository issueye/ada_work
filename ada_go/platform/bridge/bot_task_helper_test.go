package bridge_test

// bot-task-helper 是 TS 插件:bot_task_* 工具经 ada:host.invoke 走 bot.task.* RPC。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeBotTaskHost struct {
	caps rpc.Capabilities
	// isolation 是 bot.task.info / bot.task.create 回报的隔离模式;留空为 copy。
	isolation string
	method    string
	params    map[string]any
	calls     int
}

func (f *fakeBotTaskHost) isolationOr(fallback string) string {
	if f.isolation == "" {
		return fallback
	}
	return f.isolation
}

func (f *fakeBotTaskHost) Capabilities() rpc.Capabilities { return f.caps }
func (f *fakeBotTaskHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (f *fakeBotTaskHost) WriteTextFile(context.Context, string, string, string) error { return nil }

func (f *fakeBotTaskHost) Invoke(_ context.Context, _ string, method string, params map[string]any, out any) error {
	f.calls++
	f.method, f.params = method, params
	var payload any
	switch method {
	case "bot.task.info":
		payload = map[string]any{
			"name": "小A", "workspace": "E:/proj", "leaderId": 1,
			"isolation": f.isolationOr("copy"), "sharePlugins": true, "memoryCount": 2,
			"self": map[string]any{"botId": 1, "name": "小A", "role": "leader"},
			"members": []map[string]any{
				{"botId": 1, "name": "小A", "role": "leader", "state": "运行中", "permission": "workspace-write"},
				{"botId": 2, "name": "小B", "role": "member", "state": "已停止", "permission": "read-only",
					"sessions": []map[string]any{
						{"id": 42, "title": "登录页排查", "preview": "上次聊到错误码", "taskId": 8, "taskStatus": "done"},
					}},
			},
			"taskCounts": map[string]any{"running": 1, "done": 2},
		}
	case "bot.task.create":
		// 创建成功后返回与 bot.task.info 同形的快照(宿主实现如此)。
		payload = map[string]any{
			"name":      "小A",
			"workspace": params["workspace"], "leaderId": 1,
			"isolation": f.isolationOr("copy"), "sharePlugins": true,
			"self": map[string]any{"botId": 1, "name": "小A", "role": "leader"},
			"members": []map[string]any{
				{"botId": 1, "name": "小A", "role": "leader"},
			},
			"taskCounts": map[string]any{},
		}
	case "bot.task.assign":
		payload = map[string]any{
			"id": 9, "botId": 2, "title": params["title"], "status": "done",
			"sessionId": 5, "result": "已修复 src/login.tsx",
		}
		if reuse, ok := params["reuseSessionId"]; ok {
			payload.(map[string]any)["reuseSessionId"] = reuse
		}
		if branch, ok := params["branchFromSessionId"]; ok {
			payload.(map[string]any)["branchFromSessionId"] = branch
		}
		if refs, ok := params["briefRefs"]; ok {
			payload.(map[string]any)["briefRefs"] = refs
		}
	case "bot.task.progress":
		payload = map[string]any{
			"taskId": params["taskId"], "title": "修复登录页", "botId": 2, "botName": "小B",
			"status": "running", "elapsed": int64(125000000), "idleSeconds": 75,
			"progress": "正在统一登录页错误码，下一步补测试。",
			"tools": []map[string]any{
				{"name": "read_file", "state": "done", "detail": "src/login.tsx"},
				{"name": "run_shell", "state": "running", "detail": "go test ./..."},
			},
			"steerCount": 1, "lastSteerAt": "2026-12-15T10:00:00Z",
		}
	case "bot.task.steer":
		payload = map[string]any{
			"taskId": params["taskId"], "level": params["level"], "injected": true,
		}
	case "bot.task.list":
		payload = map[string]any{
			"tasks": []map[string]any{
				{"id": 9, "botId": 2, "title": "修复登录页", "status": "done"},
				{"id": 10, "botId": 2, "title": "补测试", "status": "running"},
			},
			"counts": map[string]any{"done": 1, "running": 1},
		}
	case "bot.task.result":
		payload = map[string]any{
			"taskId": params["taskId"], "status": "done", "text": "已修复 src/login.tsx",
			"nextOffset": 0, "done": true,
		}
	case "bot.task.cancel":
		payload = map[string]any{"id": params["taskId"], "status": "canceled"}
	case "bot.task.resolve":
		payload = map[string]any{"result": map[string]any{"mergeStatus": "applied", "conflicts": []string{}, "outOfScope": []string{}}}
	case "bot.task.stopSession":
		payload = map[string]any{
			"botId": params["botId"], "botName": "小B", "sessionId": 42, "title": "登录页排查",
		}
		if sid, ok := params["targetSessionId"]; ok {
			payload.(map[string]any)["sessionId"] = sid
		}
	default:
		payload = map[string]any{}
	}
	raw, _ := json.Marshal(payload)
	return json.Unmarshal(raw, out)
}

func mountBotTaskHelper(t *testing.T, fake *fakeBotTaskHost) *seamtools.Registry {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountReadyOK(t, app, seamtools.Plugin(), nil)
	mountReadyOK(t, app, rpc.Plugin(), nil)
	reg := kernaltest.Service[*rpc.Registry](t, app, rpc.ServiceName)
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.Load("../../plugins/tool/bot-task-helper")
	if err != nil {
		t.Fatalf("读取 bot-task-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 bot-task-helper 失败: %v", err)
	}
	mountReadyOK(t, app, p, nil)
	tools := kernaltest.Service[*seamtools.Registry](t, app, "tools")
	return tools
}

func callBotTask(t *testing.T, reg *seamtools.Registry, name string, args map[string]any) seamtools.Result {
	t.Helper()
	raw, err := json.Marshal(args)
	kernaltest.NoErr(t, err)
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: name, SessionID: "s1", Args: raw})
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	return res
}

func botTaskText(res seamtools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func TestTSBotTaskHelperInfo(t *testing.T) {
	fake := &fakeBotTaskHost{caps: rpc.Capabilities{Extensions: []string{"bot.task"}}}
	reg := mountBotTaskHelper(t, fake)

	info := callBotTask(t, reg, "bot_task_info", map[string]any{})
	if info.Status != seamtools.StatusOK || !strings.Contains(botTaskText(info), "编排（leader：小A）") ||
		!strings.Contains(botTaskText(info), "小B") || !strings.Contains(botTaskText(info), "共享记忆：2 条") ||
		!strings.Contains(botTaskText(info), "running 1") ||
		!strings.Contains(botTaskText(info), "可复用会话") || !strings.Contains(botTaskText(info), "#42 登录页排查") ||
		!strings.Contains(botTaskText(info), "2. 小B") || !strings.Contains(botTaskText(info), "数字 botId") {
		t.Fatalf("bot_task_info 结果不符: %+v %s", info, botTaskText(info))
	}
	// 工具面只有 10 个 bot_task_*,不留旧别名。
	if list, err := reg.List(context.Background()); err == nil {
		names := map[string]bool{}
		for _, it := range list {
			names[it.Name] = true
		}
		for _, want := range []string{"bot_task_create", "bot_task_info", "bot_task_assign", "bot_task_list",
			"bot_task_progress", "bot_task_steer", "bot_task_result", "bot_task_cancel", "bot_task_resolve", "bot_task_stop_session"} {
			if !names[want] {
				t.Fatalf("缺少工具 %s: %v", want, names)
			}
		}
		for name := range names {
			// legacy 前缀不得出现。
			if strings.HasPrefix(name, "team_") {
				t.Fatalf("旧工具不应保留: %s", name)
			}
		}
	}

}

// TestTSBotTaskHelperCreate 守住 bot_task_create:无名字/描述,参数透传、返回快照可直接读。
func TestTSBotTaskHelperCreate(t *testing.T) {
	fake := &fakeBotTaskHost{caps: rpc.Capabilities{Extensions: []string{"bot.task"}}}
	reg := mountBotTaskHelper(t, fake)

	created := callBotTask(t, reg, "bot_task_create", map[string]any{
		"workspace": "E:/codes/go_projects/ada_kaki",
		"isolation": "copy", "createWorkspace": true,
	})
	if created.Status != seamtools.StatusOK {
		t.Fatalf("bot_task_create 失败: %+v", created)
	}
	text := botTaskText(created)
	for _, want := range []string{"已建编排（leader：小A）", "E:/codes/go_projects/ada_kaki", "隔离方式：copy", "你是 leader"} {
		if !strings.Contains(text, want) {
			t.Fatalf("返回缺少 %q:\n%s", want, text)
		}
	}
	if fake.method != "bot.task.create" ||
		fake.params["workspace"] != "E:/codes/go_projects/ada_kaki" ||
		fake.params["createWorkspace"] != true || fake.params["isolation"] != "copy" {
		t.Fatalf("参数没有透传: %s %+v", fake.method, fake.params)
	}

	// worktree 隔离还没实现:枚举里不再提供,选了在参数校验就被挡下,不发请求到宿主。
	calls := fake.calls
	if res := callBotTask(t, reg, "bot_task_create", map[string]any{"isolation": "worktree"}); res.Status != seamtools.StatusError {
		t.Fatalf("worktree 应被拒绝: %+v", res)
	}
	if fake.calls != calls {
		t.Fatalf("被拒绝的 isolation 不该请求宿主: calls %d → %d", calls, fake.calls)
	}
	// shared 照常透传。
	shared := callBotTask(t, reg, "bot_task_create", map[string]any{"isolation": "shared"})
	if shared.Status != seamtools.StatusOK || fake.params["isolation"] != "shared" {
		t.Fatalf("shared 应透传: %+v params=%+v", shared, fake.params)
	}
}

// TestTSBotTaskHelperIsolationLabels 守住隔离模式的可读说明:copy/shared 各说各的含义,
// 存量的 worktree 组要告诉模型任务派不出去、该怎么处理。
func TestTSBotTaskHelperIsolationLabels(t *testing.T) {
	for _, tc := range []struct{ isolation, want string }{
		{"copy", "项目副本：每个任务在副本里跑，结束后应用回基准目录"},
		{"shared", "共享工作区：任务在独立进程里直接改基准目录，改动当场生效；同成员串行"},
		{"worktree", "尚未实现，任务不会派发"},
	} {
		fake := &fakeBotTaskHost{caps: rpc.Capabilities{Extensions: []string{"bot.task"}}, isolation: tc.isolation}
		reg := mountBotTaskHelper(t, fake)

		info := callBotTask(t, reg, "bot_task_info", map[string]any{})
		if info.Status != seamtools.StatusOK || !strings.Contains(botTaskText(info), "隔离模式："+tc.isolation+"（"+tc.want) {
			t.Fatalf("isolation=%q 的 bot_task_info 不符:\n%s", tc.isolation, botTaskText(info))
		}
		created := callBotTask(t, reg, "bot_task_create", map[string]any{})
		if created.Status != seamtools.StatusOK || !strings.Contains(botTaskText(created), "隔离方式："+tc.isolation+"（"+tc.want) {
			t.Fatalf("isolation=%q 的 bot_task_create 不符:\n%s", tc.isolation, botTaskText(created))
		}
	}
}

func TestTSBotTaskHelperAssignTasksResultCancel(t *testing.T) {
	fake := &fakeBotTaskHost{caps: rpc.Capabilities{Extensions: []string{"bot.task"}}}
	reg := mountBotTaskHelper(t, fake)
	if list, err := reg.List(context.Background()); err == nil {
		for _, it := range list {
			if it.Name != "bot_task_assign" || it.Input == nil {
				continue
			}
			props, _ := it.Input.Raw()["properties"].(map[string]any)
			to, _ := props["to"].(map[string]any)
			if to == nil || to["type"] != "integer" {
				t.Fatalf("bot_task_assign.to 的 schema 必须是 integer: %#v", props["to"])
			}
		}
	}

	assign := callBotTask(t, reg, "bot_task_assign", map[string]any{
		"to": 2, "title": "修复登录页", "brief": "统一错误码", "writeSet": []string{"src/**"},
		"reuseSessionId": 42, "briefRefs": []string{"A1", "D1"},
	})
	if assign.Status != seamtools.StatusOK || !strings.Contains(botTaskText(assign), "任务 #9") ||
		!strings.Contains(botTaskText(assign), "已修复 src/login.tsx") {
		t.Fatalf("assign 结果不符: %+v", assign)
	}
	if fake.method != "bot.task.assign" || fake.params["to"] != float64(2) ||
		fake.params["wait"] != false || fake.params["writeSet"] == nil ||
		fake.params["reuseSessionId"] != float64(42) || fake.params["briefRefs"] == nil ||
		!strings.Contains(botTaskText(assign), "契约 A1,D1") {
		t.Fatalf("assign 参数不符: %s %+v", fake.method, fake.params)
	}
	branch := callBotTask(t, reg, "bot_task_assign", map[string]any{
		"to": 2, "title": "分支任务", "brief": "沿用之前分析", "branchFromSessionId": 42,
	})
	if branch.Status != seamtools.StatusOK || fake.method != "bot.task.assign" ||
		fake.params["branchFromSessionId"] != float64(42) ||
		!strings.Contains(botTaskText(branch), "分支自会话 #42") {
		t.Fatalf("bot_task_assign 应透传 branchFromSessionId 并在结果中说明分支: %+v %s %+v", branch, botTaskText(branch), fake.params)
	}
	calls := fake.calls
	if both := callBotTask(t, reg, "bot_task_assign", map[string]any{
		"to": 2, "title": "两个会话选项", "brief": "x", "reuseSessionId": 42, "branchFromSessionId": 42,
	}); both.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("reuseSessionId 与 branchFromSessionId 应互斥并在工具侧拒绝: %+v", both)
	}
	calls = fake.calls
	byName := callBotTask(t, reg, "bot_task_assign", map[string]any{
		"to": "小B", "title": "按名字派单", "brief": "x",
	})
	if byName.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("bot_task_assign 使用名字应被拒绝且不发请求: %+v calls=%d", byName, fake.calls)
	}

	tasks := callBotTask(t, reg, "bot_task_list", map[string]any{"status": "done"})
	if tasks.Status != seamtools.StatusOK || !strings.Contains(botTaskText(tasks), "修复登录页") ||
		!strings.Contains(botTaskText(tasks), "done 1") {
		t.Fatalf("tasks 结果不符: %+v", tasks)
	}

	result := callBotTask(t, reg, "bot_task_result", map[string]any{"taskId": 9})
	if result.Status != seamtools.StatusOK || !strings.Contains(botTaskText(result), "src/login.tsx") {
		t.Fatalf("result 结果不符: %+v", result)
	}
	if fake.params["taskId"] != float64(9) {
		t.Fatalf("result taskId 没传: %+v", fake.params)
	}

	cancel := callBotTask(t, reg, "bot_task_cancel", map[string]any{"taskId": 9})
	if cancel.Status != seamtools.StatusOK || !strings.Contains(botTaskText(cancel), "已取消") {
		t.Fatalf("cancel 结果不符: %+v", cancel)
	}
}

// TestTSBotTaskHelperResolve 守住冲突裁决工具:参数透传与返回文案,空 decisions 插件侧拒绝。
func TestTSBotTaskHelperResolve(t *testing.T) {
	fake := &fakeBotTaskHost{caps: rpc.Capabilities{Extensions: []string{"bot.task"}}}
	reg := mountBotTaskHelper(t, fake)

	res := callBotTask(t, reg, "bot_task_resolve", map[string]any{
		"taskId": 9, "decisions": map[string]any{"a.txt": "copy"},
	})
	if res.Status != seamtools.StatusOK || !strings.Contains(botTaskText(res), "裁决后状态：applied") ||
		!strings.Contains(botTaskText(res), "已全部裁决") {
		t.Fatalf("bot_task_resolve 结果不符: %+v %s", res, botTaskText(res))
	}
	if fake.method != "bot.task.resolve" || fake.params["taskId"] != float64(9) {
		t.Fatalf("bot_task_resolve 参数没透传: %s %+v", fake.method, fake.params)
	}
	calls := fake.calls
	if bad := callBotTask(t, reg, "bot_task_resolve", map[string]any{"taskId": 9, "decisions": map[string]any{}}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("空 decisions 应在插件侧拒绝: %+v", bad)
	}
}

// TestTSBotTaskHelperLeaderSteering 守住 leader 的监控与纠偏工具：bot_task_progress 展示
// 实时正文/工具/空闲状态，bot_task_steer 把提示或警告送入任务并校验必填字段。
func TestTSBotTaskHelperLeaderSteering(t *testing.T) {
	fake := &fakeBotTaskHost{caps: rpc.Capabilities{Extensions: []string{"bot.task"}}}
	reg := mountBotTaskHelper(t, fake)

	progress := callBotTask(t, reg, "bot_task_progress", map[string]any{"taskId": 9})
	text := botTaskText(progress)
	if progress.Status != seamtools.StatusOK || fake.method != "bot.task.progress" ||
		fake.params["taskId"] != float64(9) || !strings.Contains(text, "任务 #9") ||
		!strings.Contains(text, "正在统一登录页错误码") || !strings.Contains(text, "run_shell [running]") ||
		!strings.Contains(text, "75 秒") || !strings.Contains(text, "leader 已提示/警告 1 次") ||
		!strings.Contains(text, "bot_task_steer(taskId=9") {
		t.Fatalf("bot_task_progress 结果或参数不符: %+v %s", progress, text)
	}

	steer := callBotTask(t, reg, "bot_task_steer", map[string]any{
		"taskId": 9, "level": "warning", "message": "你改了任务范围外的路由表；请停手并回到错误码统一。",
	})
	if steer.Status != seamtools.StatusOK || fake.method != "bot.task.steer" ||
		fake.params["taskId"] != float64(9) || fake.params["level"] != "warning" ||
		!strings.Contains(botTaskText(steer), "注入 leader 警告") || !strings.Contains(botTaskText(steer), "bot_task_progress") {
		t.Fatalf("bot_task_steer 结果或参数不符: %+v %v %+v", steer, botTaskText(steer), fake.params)
	}
	hint := callBotTask(t, reg, "bot_task_steer", map[string]any{
		"taskId": 9, "message": "先补测试再回复。",
	})
	if hint.Status != seamtools.StatusOK || fake.params["level"] != "hint" ||
		!strings.Contains(botTaskText(hint), "注入 leader 提示") {
		t.Fatalf("缺省 level 应为 hint: %+v %+v", hint, fake.params)
	}
	calls := fake.calls
	if bad := callBotTask(t, reg, "bot_task_steer", map[string]any{"taskId": 9, "message": " "}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("空 message 应在工具侧拒绝: %+v", bad)
	}
	if bad := callBotTask(t, reg, "bot_task_steer", map[string]any{"taskId": 9, "level": "fatal", "message": "x"}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("非法 level 应在工具侧拒绝: %+v", bad)
	}
}

// TestTSBotTaskHelperStopSession 守住 leader 的 bot_task_stop_session：必须给数字 botId，
// 可选 targetSessionId/reason 原样透传，返回结果便于模型确认停了哪条会话。
func TestTSBotTaskHelperStopSession(t *testing.T) {
	fake := &fakeBotTaskHost{caps: rpc.Capabilities{Extensions: []string{"bot.task"}}}
	reg := mountBotTaskHelper(t, fake)

	res := callBotTask(t, reg, "bot_task_stop_session", map[string]any{
		"botId": 2, "targetSessionId": 42, "reason": "卡住不动了",
	})
	text := botTaskText(res)
	if res.Status != seamtools.StatusOK || fake.method != "bot.task.stopSession" ||
		fake.params["botId"] != float64(2) || fake.params["targetSessionId"] != float64(42) ||
		fake.params["reason"] != "卡住不动了" ||
		!strings.Contains(text, "已停止 小B 的会话 #42") || !strings.Contains(text, "登录页排查") {
		t.Fatalf("bot_task_stop_session 结果或参数不符: %+v %s %+v", res, text, fake.params)
	}
	// 省略 targetSessionId 时不发送空字段，由宿主选该成员当前正在生成的会话。
	short := callBotTask(t, reg, "bot_task_stop_session", map[string]any{"botId": 2})
	if short.Status != seamtools.StatusOK || fake.method != "bot.task.stopSession" {
		t.Fatalf("省略 targetSessionId 应仍可停止当前会话: %+v %s", short, botTaskText(short))
	}
	if _, ok := fake.params["targetSessionId"]; ok {
		t.Fatalf("没有传 targetSessionId 时不应发送空字段: %+v", fake.params)
	}
	calls := fake.calls
	if bad := callBotTask(t, reg, "bot_task_stop_session", map[string]any{}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("缺少 botId 应在工具侧拒绝: %+v", bad)
	}
	if bad := callBotTask(t, reg, "bot_task_stop_session", map[string]any{"botId": 2, "targetSessionId": 0}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("非法 targetSessionId 应在工具侧拒绝: %+v", bad)
	}
	if bad := callBotTask(t, reg, "bot_task_stop_session", map[string]any{"botId": "小B"}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("botId 只能是数字，不能填名字: %+v", bad)
	}
}

func TestTSBotTaskHelperDeniedAndErrors(t *testing.T) {
	fake := &fakeBotTaskHost{}
	reg := mountBotTaskHelper(t, fake)
	if res := callBotTask(t, reg, "bot_task_info", map[string]any{}); res.Status != seamtools.StatusDenied || fake.calls != 0 {
		t.Fatalf("未声明 bot.task 扩展应 denied 且不发请求: %+v calls=%d", res, fake.calls)
	}
	fake.caps = rpc.Capabilities{Extensions: []string{"bot.task"}}
	if res := callBotTask(t, reg, "bot_task_assign", map[string]any{"to": 2, "title": " ", "brief": "x"}); res.Status != seamtools.StatusError {
		t.Fatalf("空 title 应 error: %+v", res)
	}
	if res := callBotTask(t, reg, "bot_task_result", map[string]any{}); res.Status != seamtools.StatusError {
		t.Fatalf("缺 taskId 应 error: %+v", res)
	}
}
