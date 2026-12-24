package bridge_test

// team-helper 是 TS 插件:team/info 与 team_memory_* 都经 ada:host.invoke 走宿主。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeTeamHost struct {
	caps rpc.Capabilities
	// isolation 是 team.info / team.create 回报的隔离模式;留空为 copy。
	isolation string
	method    string
	params    map[string]any
	calls     int
}

func (f *fakeTeamHost) isolationOr(fallback string) string {
	if f.isolation == "" {
		return fallback
	}
	return f.isolation
}

func (f *fakeTeamHost) Capabilities() rpc.Capabilities { return f.caps }
func (f *fakeTeamHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (f *fakeTeamHost) WriteTextFile(context.Context, string, string, string) error { return nil }

func (f *fakeTeamHost) Invoke(_ context.Context, _ string, method string, params map[string]any, out any) error {
	f.calls++
	f.method, f.params = method, params
	var payload any
	switch method {
	case "team.info":
		payload = map[string]any{
			"id": 3, "name": "前端组", "workspace": "E:/proj", "leaderId": 1,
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
			"itemCounts": map[string]any{"requirement": 1, "issue": 2},
		}
	case "team.create":
		// 创建成功后返回与 team/info 同形的快照(宿主实现如此)。
		payload = map[string]any{
			"id": 7, "name": params["name"], "description": params["description"],
			"workspace": params["workspace"], "leaderId": 1,
			"isolation": f.isolationOr("copy"), "sharePlugins": true,
			"self": map[string]any{"botId": 1, "name": "小A", "role": "leader"},
			"members": []map[string]any{
				{"botId": 1, "name": "小A", "role": "leader"},
			},
			"taskCounts": map[string]any{},
		}
	case "team.memory.add":
		payload = map[string]any{
			"id": "m-7", "text": params["text"], "tags": params["tags"], "pinned": params["pinned"],
			"botName": "小A",
		}
	case "team.memory.search", "team.memory.list":
		payload = map[string]any{
			"revision": 3, "count": 2,
			"records": []map[string]any{
				{"id": "m-1", "text": "登录页错误码统一用 4xxx", "pinned": true, "tags": []string{"决策"}},
				{"id": "m-2", "text": "接口层先用 mock", "tags": []string{"api"}},
			},
		}
	case "team.memory.forget":
		payload = map[string]any{"removed": true, "id": params["id"]}
	case "team.assign":
		payload = map[string]any{
			"id": 9, "botId": 2, "title": params["title"], "status": "done",
			"sessionId": 5, "result": "已修复 src/login.tsx", "itemId": params["itemId"],
		}
		if reuse, ok := params["reuseSessionId"]; ok {
			payload.(map[string]any)["reuseSessionId"] = reuse
		}
		if branch, ok := params["branchFromSessionId"]; ok {
			payload.(map[string]any)["branchFromSessionId"] = branch
		}
	case "team.progress":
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
	case "team.steer":
		payload = map[string]any{
			"taskId": params["taskId"], "level": params["level"], "injected": true,
		}
	case "team.item.add":
		priority := params["priority"]
		if priority == "" {
			priority = "normal"
		}
		payload = map[string]any{
			"id": 17, "kind": params["kind"], "title": params["title"], "detail": params["detail"],
			"status": "open", "priority": priority, "createdByName": "小A",
		}
	case "team.item.list":
		payload = map[string]any{
			"items": []map[string]any{
				{"id": 17, "kind": "requirement", "title": "支持需求登记", "detail": "先登记再派单",
					"status": "open", "priority": "high", "createdByName": "小A", "taskIds": []int{9}},
			},
			"counts": map[string]any{"requirement": 1, "issue": 2},
		}
	case "team.item.update":
		status := params["status"]
		if status == "" {
			status = "open"
		}
		priority := params["priority"]
		if priority == "" {
			priority = "normal"
		}
		payload = map[string]any{
			"id": params["itemId"], "kind": "requirement", "title": "支持需求登记",
			"status": status, "priority": priority,
		}
	case "team.tasks":
		payload = map[string]any{
			"tasks": []map[string]any{
				{"id": 9, "botId": 2, "title": "修复登录页", "status": "done"},
				{"id": 10, "botId": 2, "title": "补测试", "status": "running"},
			},
			"counts": map[string]any{"done": 1, "running": 1},
		}
	case "team.result":
		payload = map[string]any{
			"taskId": params["taskId"], "status": "done", "text": "已修复 src/login.tsx",
			"nextOffset": 0, "done": true,
		}
	case "team.cancel":
		payload = map[string]any{"id": params["taskId"], "status": "canceled"}
	case "team.stopSession":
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

func mountTeamHelper(t *testing.T, fake *fakeTeamHost) *seamtools.Registry {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p contract.Plugin) {
		t.Helper()
		f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
		if err := f.Ready(context.Background()); err != nil {
			t.Fatalf("%s 未就绪: %v", p.Name(), err)
		}
	}
	mount(seamtools.Plugin())
	mount(rpc.Plugin())
	reg, err := contract.Service[*rpc.Registry](app.Root(), rpc.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.Load("../../plugins/tool/team-helper")
	if err != nil {
		t.Fatalf("读取 team-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 team-helper 失败: %v", err)
	}
	mount(p)
	tools, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func callTeam(t *testing.T, reg *seamtools.Registry, name string, args map[string]any) seamtools.Result {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: name, SessionID: "s1", Args: raw})
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	return res
}

func teamText(res seamtools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func TestTSTeamHelperInfoAndMemory(t *testing.T) {
	fake := &fakeTeamHost{caps: rpc.Capabilities{Extensions: []string{"team"}}}
	reg := mountTeamHelper(t, fake)

	info := callTeam(t, reg, "team_info", map[string]any{})
	if info.Status != seamtools.StatusOK || !strings.Contains(teamText(info), "前端组") ||
		!strings.Contains(teamText(info), "小B") || !strings.Contains(teamText(info), "共享记忆：2 条") ||
		!strings.Contains(teamText(info), "running 1") ||
		!strings.Contains(teamText(info), "需求登记：1 条 · 问题登记：2 条") ||
		!strings.Contains(teamText(info), "可复用会话") || !strings.Contains(teamText(info), "#42 登录页排查") ||
		!strings.Contains(teamText(info), "2. 小B") || !strings.Contains(teamText(info), "数字 botId") {
		t.Fatalf("team_info 结果不符: %+v", info)
	}

	add := callTeam(t, reg, "team_memory_add", map[string]any{
		"text": "登录页错误码统一用 4xxx", "tags": []string{"决策"}, "pinned": true, "key": "k1",
	})
	if add.Status != seamtools.StatusOK || !strings.Contains(teamText(add), "m-7") {
		t.Fatalf("memory add 结果不符: %+v", add)
	}
	if fake.params["text"] != "登录页错误码统一用 4xxx" || fake.params["pinned"] != true ||
		fake.params["key"] != "k1" {
		t.Fatalf("memory add 参数没有透传: %+v", fake.params)
	}

	search := callTeam(t, reg, "team_memory_search", map[string]any{"query": "4xxx", "limit": 5})
	if search.Status != seamtools.StatusOK || !strings.Contains(teamText(search), "4xxx") ||
		!strings.Contains(teamText(search), "[固定]") || !strings.Contains(teamText(search), "m-1") {
		t.Fatalf("memory search 结果不符: %+v", search)
	}
	if fake.params["query"] != "4xxx" || fake.params["limit"] != float64(5) {
		t.Fatalf("search 参数没有透传: %+v", fake.params)
	}

	forget := callTeam(t, reg, "team_memory_forget", map[string]any{"id": "m-1"})
	if forget.Status != seamtools.StatusOK || fake.method != "team.memory.forget" || fake.params["id"] != "m-1" {
		t.Fatalf("memory forget 不符: %+v params=%+v", forget, fake.params)
	}
}

// TestTSTeamHelperCreate 守住 team_create:名字必填、参数透传、返回快照可直接读。
func TestTSTeamHelperCreate(t *testing.T) {
	fake := &fakeTeamHost{caps: rpc.Capabilities{Extensions: []string{"team"}}}
	reg := mountTeamHelper(t, fake)

	created := callTeam(t, reg, "team_create", map[string]any{
		"name": "mcp项目组", "workspace": "E:/codes/go_projects/ada_kaki",
		"description": "MCP 工具组", "isolation": "copy", "createWorkspace": true,
	})
	if created.Status != seamtools.StatusOK {
		t.Fatalf("team_create 失败: %+v", created)
	}
	text := teamText(created)
	for _, want := range []string{"已创建项目组「mcp项目组」", "E:/codes/go_projects/ada_kaki", "隔离方式：copy", "你是 leader"} {
		if !strings.Contains(text, want) {
			t.Fatalf("返回缺少 %q:\n%s", want, text)
		}
	}
	if fake.method != "team.create" || fake.params["name"] != "mcp项目组" ||
		fake.params["workspace"] != "E:/codes/go_projects/ada_kaki" ||
		fake.params["createWorkspace"] != true || fake.params["isolation"] != "copy" {
		t.Fatalf("参数没有透传: %s %+v", fake.method, fake.params)
	}

	// 空名字在插件侧就拒绝,不该发请求到宿主。
	calls := fake.calls
	if res := callTeam(t, reg, "team_create", map[string]any{"name": " "}); res.Status != seamtools.StatusError {
		t.Fatalf("空 name 应 error: %+v", res)
	}
	if fake.calls != calls {
		t.Fatalf("空 name 不该请求宿主: calls %d → %d", calls, fake.calls)
	}

	// worktree 隔离还没实现:枚举里不再提供,选了在参数校验就被挡下,不发请求到宿主。
	calls = fake.calls
	if res := callTeam(t, reg, "team_create", map[string]any{"name": "x", "isolation": "worktree"}); res.Status != seamtools.StatusError {
		t.Fatalf("worktree 应被拒绝: %+v", res)
	}
	if fake.calls != calls {
		t.Fatalf("被拒绝的 isolation 不该请求宿主: calls %d → %d", calls, fake.calls)
	}
	// shared 照常透传。
	shared := callTeam(t, reg, "team_create", map[string]any{"name": "共享组", "isolation": "shared"})
	if shared.Status != seamtools.StatusOK || fake.params["isolation"] != "shared" {
		t.Fatalf("shared 应透传: %+v params=%+v", shared, fake.params)
	}
}

// TestTSTeamHelperIsolationLabels 守住隔离模式的可读说明:copy/shared 各说各的含义,
// 存量的 worktree 组要告诉模型任务派不出去、该怎么处理。
func TestTSTeamHelperIsolationLabels(t *testing.T) {
	for _, tc := range []struct{ isolation, want string }{
		{"copy", "项目副本：每个任务在副本里跑，结束后应用回基准目录"},
		{"shared", "共享工作区：任务直接在成员进程里跑，改动当场生效"},
		{"worktree", "尚未实现，任务不会派发"},
	} {
		fake := &fakeTeamHost{caps: rpc.Capabilities{Extensions: []string{"team"}}, isolation: tc.isolation}
		reg := mountTeamHelper(t, fake)

		info := callTeam(t, reg, "team_info", map[string]any{})
		if info.Status != seamtools.StatusOK || !strings.Contains(teamText(info), "隔离模式："+tc.isolation+"（"+tc.want) {
			t.Fatalf("isolation=%q 的 team_info 不符:\n%s", tc.isolation, teamText(info))
		}
		created := callTeam(t, reg, "team_create", map[string]any{"name": "组"})
		if created.Status != seamtools.StatusOK || !strings.Contains(teamText(created), "隔离方式："+tc.isolation+"（"+tc.want) {
			t.Fatalf("isolation=%q 的 team_create 不符:\n%s", tc.isolation, teamText(created))
		}
	}
}

func TestTSTeamHelperAssignTasksResultCancel(t *testing.T) {
	fake := &fakeTeamHost{caps: rpc.Capabilities{Extensions: []string{"team"}}}
	reg := mountTeamHelper(t, fake)
	if list, err := reg.List(context.Background()); err == nil {
		for _, it := range list {
			if it.Name != "team_assign" || it.Input == nil {
				continue
			}
			props, _ := it.Input.Raw()["properties"].(map[string]any)
			to, _ := props["to"].(map[string]any)
			if to == nil || to["type"] != "integer" {
				t.Fatalf("team_assign.to 的 schema 必须是 integer: %#v", props["to"])
			}
		}
	}

	assign := callTeam(t, reg, "team_assign", map[string]any{
		"itemId": 17, "to": 2, "title": "修复登录页", "brief": "统一错误码", "writeSet": []string{"src/**"},
		"reuseSessionId": 42,
	})
	if assign.Status != seamtools.StatusOK || !strings.Contains(teamText(assign), "任务 #9") ||
		!strings.Contains(teamText(assign), "已修复 src/login.tsx") {
		t.Fatalf("assign 结果不符: %+v", assign)
	}
	if fake.method != "team.assign" || fake.params["to"] != float64(2) ||
		fake.params["wait"] != false || fake.params["writeSet"] == nil || fake.params["itemId"] != float64(17) ||
		fake.params["reuseSessionId"] != float64(42) {
		t.Fatalf("assign 参数不符: %s %+v", fake.method, fake.params)
	}
	branch := callTeam(t, reg, "team_assign", map[string]any{
		"itemId": 17, "to": 2, "title": "分支任务", "brief": "沿用之前分析", "branchFromSessionId": 42,
	})
	if branch.Status != seamtools.StatusOK || fake.method != "team.assign" ||
		fake.params["branchFromSessionId"] != float64(42) ||
		!strings.Contains(teamText(branch), "分支自会话 #42") {
		t.Fatalf("team_assign 应透传 branchFromSessionId 并在结果中说明分支: %+v %s %+v", branch, teamText(branch), fake.params)
	}
	calls := fake.calls
	if both := callTeam(t, reg, "team_assign", map[string]any{
		"itemId": 17, "to": 2, "title": "两个会话选项", "brief": "x", "reuseSessionId": 42, "branchFromSessionId": 42,
	}); both.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("reuseSessionId 与 branchFromSessionId 应互斥并在工具侧拒绝: %+v", both)
	}
	noItem := callTeam(t, reg, "team_assign", map[string]any{
		"to": 2, "title": "没有登记的需求", "brief": "x",
	})
	if noItem.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("缺 itemId 应被工具挡下且不发请求: %+v calls=%d", noItem, fake.calls)
	}
	calls = fake.calls
	byName := callTeam(t, reg, "team_assign", map[string]any{
		"itemId": 17, "to": "小B", "title": "按名字派单", "brief": "x",
	})
	if byName.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("team_assign 使用名字应被拒绝且不发请求: %+v calls=%d", byName, fake.calls)
	}

	tasks := callTeam(t, reg, "team_tasks", map[string]any{"status": "done"})
	if tasks.Status != seamtools.StatusOK || !strings.Contains(teamText(tasks), "修复登录页") ||
		!strings.Contains(teamText(tasks), "done 1") {
		t.Fatalf("tasks 结果不符: %+v", tasks)
	}

	result := callTeam(t, reg, "team_result", map[string]any{"taskId": 9})
	if result.Status != seamtools.StatusOK || !strings.Contains(teamText(result), "src/login.tsx") {
		t.Fatalf("result 结果不符: %+v", result)
	}
	if fake.params["taskId"] != float64(9) {
		t.Fatalf("result taskId 没传: %+v", fake.params)
	}

	cancel := callTeam(t, reg, "team_cancel", map[string]any{"taskId": 9})
	if cancel.Status != seamtools.StatusOK || !strings.Contains(teamText(cancel), "已取消") {
		t.Fatalf("cancel 结果不符: %+v", cancel)
	}
}

// TestTSTeamHelperItemRegistry 守住需求/问题登记工具：字段校验、参数透传与返回文案。
func TestTSTeamHelperItemRegistry(t *testing.T) {
	fake := &fakeTeamHost{caps: rpc.Capabilities{Extensions: []string{"team"}}}
	reg := mountTeamHelper(t, fake)

	add := callTeam(t, reg, "team_item_add", map[string]any{
		"kind": "requirement", "title": "支持需求登记", "detail": "先登记再派单", "priority": "high",
	})
	if add.Status != seamtools.StatusOK || !strings.Contains(teamText(add), "已登记需求 #17") ||
		!strings.Contains(teamText(add), "itemId=17") {
		t.Fatalf("team_item_add 结果不符: %+v", add)
	}
	if fake.method != "team.item.add" || fake.params["kind"] != "requirement" ||
		fake.params["title"] != "支持需求登记" || fake.params["detail"] != "先登记再派单" ||
		fake.params["priority"] != "high" {
		t.Fatalf("team_item_add 参数没透传: %s %+v", fake.method, fake.params)
	}
	calls := fake.calls
	if res := callTeam(t, reg, "team_item_add", map[string]any{
		"kind": "requirement", "title": "空说明", "detail": " ",
	}); res.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("空 detail 应在插件侧拒绝: %+v", res)
	}

	list := callTeam(t, reg, "team_item_list", map[string]any{"kind": "requirement", "status": "open", "query": "登记"})
	if list.Status != seamtools.StatusOK || !strings.Contains(teamText(list), "支持需求登记") ||
		!strings.Contains(teamText(list), "需求 1 / 问题 2") || !strings.Contains(teamText(list), "任务 #9") {
		t.Fatalf("team_item_list 结果不符: %+v", list)
	}
	if fake.method != "team.item.list" || fake.params["kind"] != "requirement" ||
		fake.params["status"] != "open" || fake.params["query"] != "登记" {
		t.Fatalf("team_item_list 过滤参数没透传: %s %+v", fake.method, fake.params)
	}

	update := callTeam(t, reg, "team_item_update", map[string]any{
		"id": 17, "status": "done", "priority": "urgent",
	})
	if update.Status != seamtools.StatusOK || !strings.Contains(teamText(update), "已完成") ||
		!strings.Contains(teamText(update), "紧急") {
		t.Fatalf("team_item_update 结果不符: %+v", update)
	}
	if fake.method != "team.item.update" || fake.params["itemId"] != float64(17) ||
		fake.params["status"] != "done" || fake.params["priority"] != "urgent" {
		t.Fatalf("team_item_update 参数没透传: %s %+v", fake.method, fake.params)
	}
	calls = fake.calls
	if res := callTeam(t, reg, "team_item_update", map[string]any{"id": 17}); res.Status != seamtools.StatusError ||
		fake.calls != calls {
		t.Fatalf("没有任何字段时应在插件侧拒绝: %+v", res)
	}
}

// TestTSTeamHelperLeaderSteering 守住 leader 的监控与纠偏工具：team_progress 展示
// 实时正文/工具/空闲状态，team_steer 把提示或警告送入任务并校验必填字段。
func TestTSTeamHelperLeaderSteering(t *testing.T) {
	fake := &fakeTeamHost{caps: rpc.Capabilities{Extensions: []string{"team"}}}
	reg := mountTeamHelper(t, fake)

	progress := callTeam(t, reg, "team_progress", map[string]any{"taskId": 9})
	text := teamText(progress)
	if progress.Status != seamtools.StatusOK || fake.method != "team.progress" ||
		fake.params["taskId"] != float64(9) || !strings.Contains(text, "任务 #9") ||
		!strings.Contains(text, "正在统一登录页错误码") || !strings.Contains(text, "run_shell [running]") ||
		!strings.Contains(text, "75 秒") || !strings.Contains(text, "leader 已提示/警告 1 次") ||
		!strings.Contains(text, "team_steer(taskId=9") {
		t.Fatalf("team_progress 结果或参数不符: %+v %s", progress, text)
	}

	steer := callTeam(t, reg, "team_steer", map[string]any{
		"taskId": 9, "level": "warning", "message": "你改了任务范围外的路由表；请停手并回到错误码统一。",
	})
	if steer.Status != seamtools.StatusOK || fake.method != "team.steer" ||
		fake.params["taskId"] != float64(9) || fake.params["level"] != "warning" ||
		!strings.Contains(teamText(steer), "注入 leader 警告") || !strings.Contains(teamText(steer), "team_progress") {
		t.Fatalf("team_steer 结果或参数不符: %+v %v %+v", steer, teamText(steer), fake.params)
	}
	hint := callTeam(t, reg, "team_steer", map[string]any{
		"taskId": 9, "message": "先补测试再回复。",
	})
	if hint.Status != seamtools.StatusOK || fake.params["level"] != "hint" ||
		!strings.Contains(teamText(hint), "注入 leader 提示") {
		t.Fatalf("缺省 level 应为 hint: %+v %+v", hint, fake.params)
	}
	calls := fake.calls
	if bad := callTeam(t, reg, "team_steer", map[string]any{"taskId": 9, "message": " "}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("空 message 应在工具侧拒绝: %+v", bad)
	}
	if bad := callTeam(t, reg, "team_steer", map[string]any{"taskId": 9, "level": "fatal", "message": "x"}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("非法 level 应在工具侧拒绝: %+v", bad)
	}
}

// TestTSTeamHelperStopSession 守住 leader 的 team_stop_session：必须给数字 botId，
// 可选 targetSessionId/reason 原样透传，返回结果便于模型确认停了哪条会话。
func TestTSTeamHelperStopSession(t *testing.T) {
	fake := &fakeTeamHost{caps: rpc.Capabilities{Extensions: []string{"team"}}}
	reg := mountTeamHelper(t, fake)

	res := callTeam(t, reg, "team_stop_session", map[string]any{
		"botId": 2, "targetSessionId": 42, "reason": "卡住不动了",
	})
	text := teamText(res)
	if res.Status != seamtools.StatusOK || fake.method != "team.stopSession" ||
		fake.params["botId"] != float64(2) || fake.params["targetSessionId"] != float64(42) ||
		fake.params["reason"] != "卡住不动了" ||
		!strings.Contains(text, "已停止 小B 的会话 #42") || !strings.Contains(text, "登录页排查") {
		t.Fatalf("team_stop_session 结果或参数不符: %+v %s %+v", res, text, fake.params)
	}
	// 省略 targetSessionId 时不发送空字段，由宿主选该成员当前正在生成的会话。
	short := callTeam(t, reg, "team_stop_session", map[string]any{"botId": 2})
	if short.Status != seamtools.StatusOK || fake.method != "team.stopSession" {
		t.Fatalf("省略 targetSessionId 应仍可停止当前会话: %+v %s", short, teamText(short))
	}
	if _, ok := fake.params["targetSessionId"]; ok {
		t.Fatalf("没有传 targetSessionId 时不应发送空字段: %+v", fake.params)
	}
	calls := fake.calls
	if bad := callTeam(t, reg, "team_stop_session", map[string]any{}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("缺少 botId 应在工具侧拒绝: %+v", bad)
	}
	if bad := callTeam(t, reg, "team_stop_session", map[string]any{"botId": 2, "targetSessionId": 0}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("非法 targetSessionId 应在工具侧拒绝: %+v", bad)
	}
	if bad := callTeam(t, reg, "team_stop_session", map[string]any{"botId": "小B"}); bad.Status != seamtools.StatusError || fake.calls != calls {
		t.Fatalf("botId 只能是数字，不能填名字: %+v", bad)
	}
}

func TestTSTeamHelperDeniedAndErrors(t *testing.T) {
	fake := &fakeTeamHost{}
	reg := mountTeamHelper(t, fake)
	if res := callTeam(t, reg, "team_info", map[string]any{}); res.Status != seamtools.StatusDenied || fake.calls != 0 {
		t.Fatalf("未声明 team 扩展应 denied 且不发请求: %+v calls=%d", res, fake.calls)
	}
	fake.caps = rpc.Capabilities{Extensions: []string{"team"}}
	if res := callTeam(t, reg, "team_memory_add", map[string]any{"text": " "}); res.Status != seamtools.StatusError {
		t.Fatalf("空 text 应 error: %+v", res)
	}
	if res := callTeam(t, reg, "team_memory_search", map[string]any{"query": " "}); res.Status != seamtools.StatusError {
		t.Fatalf("空 query 应 error: %+v", res)
	}
}
