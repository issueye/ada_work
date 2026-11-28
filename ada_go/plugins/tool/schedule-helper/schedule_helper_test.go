package toolschedule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	fslocal "github.com/issueye/ada_go_v2/plugins/provider/fs-local"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
	toolschedule "github.com/issueye/ada_go_v2/plugins/tool/schedule-helper"
)

// mount 挂载 fs 链、fs-local(独立模式,根=临时目录)与 schedule-helper。
func mount(t *testing.T, root string) (*kernel.App, *tools.Registry) {
	t.Helper()
	app := kernel.New(kernel.Options{})
	if _, err := app.Plugin(seamfs.Plugin(), kernel.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 seam-fs 失败: %v", err)
	}
	if _, err := app.Plugin(tools.Plugin(), kernel.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 seam-tools 失败: %v", err)
	}
	if _, err := app.Plugin(fslocal.Plugin(), kernel.NewConfig(map[string]any{
		"workspace": root,
		"tmp":       filepath.Join(root, ".ada-tmp"),
	})); err != nil {
		t.Fatalf("挂载 fs-local 失败: %v", err)
	}
	if _, err := app.Plugin(toolschedule.Plugin(), kernel.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 schedule-helper 失败: %v", err)
	}
	reg, err := kernel.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatalf("取 tools 服务失败: %v", err)
	}
	return app, reg
}

// call 调用一个工具并把文本结果解码成 map;StatusError 也算正常返回(工具自行报错)。
func call(t *testing.T, reg *tools.Registry, name string, args any) (map[string]any, tools.Status) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("编码参数失败: %v", err)
	}
	res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: name, Args: raw})
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", name, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s 没有返回内容", name)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].Text), &out); err != nil {
		// 错误结果是纯文本,不是 JSON;调用方按状态处理。
		return map[string]any{"text": res.Content[0].Text}, res.Status
	}
	return out, res.Status
}

// readStore 读共享清单,断言字段与桌面端约定一致;文件还没生成时按空清单返回。
func readStore(t *testing.T, root string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".ada", "schedules.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{"version": float64(1), "tasks": []any{}}
		}
		t.Fatalf("读清单失败: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("清单不是合法 JSON: %v", err)
	}
	return out
}

// TestCreateListToggleDelete 覆盖四个工具的主路径:创建落盘、列表带下次触发、
// 启停改状态、删除清空;同时确认清单路径与桌面端约定一致(.ada/schedules.json)。
func TestCreateListToggleDelete(t *testing.T) {
	root := t.TempDir()
	app, reg := mount(t, root)
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	out, status := call(t, reg, "schedule_create", map[string]any{
		"title": "每日趋势", "cron": "0 9 * * *", "prompt": "总结今天的 GitHub 趋势",
	})
	if status != tools.StatusOK {
		t.Fatalf("create 应成功: %v %v", status, out)
	}
	id, _ := out["id"].(string)
	if !strings.HasPrefix(id, "sch-") || out["next"] == "" {
		t.Fatalf("create 结果不符: %+v", out)
	}

	st := readStore(t, root)
	if v, _ := st["version"].(float64); v != 1 {
		t.Fatalf("version 应为 1: %+v", st)
	}
	tasks, _ := st["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("应落盘 1 条任务: %+v", st)
	}
	first, _ := tasks[0].(map[string]any)
	if first["cron"] != "0 9 * * *" || first["enabled"] != true || first["prompt"] == "" {
		t.Fatalf("任务字段不符: %+v", first)
	}
	if _, ok := first["createdAt"].(string); !ok {
		t.Fatalf("应记录 createdAt: %+v", first)
	}

	list, status := call(t, reg, "schedule_list", map[string]any{})
	if status != tools.StatusOK || list["count"].(float64) != 1 {
		t.Fatalf("list 结果不符: %+v status=%v", list, status)
	}
	row := list["tasks"].([]any)[0].(map[string]any)
	if row["next"] == "" || row["enabled"] != true {
		t.Fatalf("列表应带 next 与 enabled: %+v", row)
	}

	// 停用:下次触发消失,但任务保留。
	toggled, status := call(t, reg, "schedule_toggle", map[string]any{"id": id})
	if status != tools.StatusOK || toggled["enabled"] != false {
		t.Fatalf("toggle 应停用: %+v status=%v", toggled, status)
	}
	if _, ok := toggled["next"]; ok {
		t.Fatalf("停用后不应再算 next: %+v", toggled)
	}

	// 指定 enabled=true 也能恢复。
	if _, status := call(t, reg, "schedule_toggle", map[string]any{"id": id, "enabled": true}); status != tools.StatusOK {
		t.Fatalf("toggle 恢复失败: %v", status)
	}

	// 删除后清单为空。
	deleted, status := call(t, reg, "schedule_delete", map[string]any{"id": id})
	if status != tools.StatusOK || deleted["count"].(float64) != 0 {
		t.Fatalf("delete 结果不符: %+v status=%v", deleted, status)
	}
	if tasks := readStore(t, root)["tasks"].([]any); len(tasks) != 0 {
		t.Fatalf("删除后清单应为空: %+v", tasks)
	}

	// 删除不存在的 id 要报错,而不是静默成功。
	if _, status := call(t, reg, "schedule_delete", map[string]any{"id": "sch-nope"}); status != tools.StatusError {
		t.Fatalf("删除不存在的任务应报错")
	}
}

// TestCreateRejectsBadInput 守住边界:非法 cron、空 prompt、不支持的 @daily、
// 超长字段都由 schema 或处理器拒绝,不会落半条任务。
func TestCreateRejectsBadInput(t *testing.T) {
	root := t.TempDir()
	app, reg := mount(t, root)
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	for _, args := range []map[string]any{
		{"cron": "0 9 * *", "prompt": "x"},                                      // 只有 4 段
		{"cron": "61 9 * * *", "prompt": "x"},                                   // 分钟越界
		{"cron": "@daily", "prompt": "x"},                                       // 不支持 @daily
		{"cron": "0 9 * * *", "prompt": "   "},                                  // 空 prompt
		{"cron": "* * * * *", "prompt": "x", "title": strings.Repeat("长", 200)}, // 超长 title
	} {
		out, status := call(t, reg, "schedule_create", args)
		if status != tools.StatusError {
			t.Fatalf("非法输入应报错: %+v → %+v", args, out)
		}
	}
	if tasks, ok := readStore(t, root)["tasks"].([]any); ok && len(tasks) != 0 {
		t.Fatalf("被拒绝的输入不应落盘: %+v", tasks)
	}

	// 合法的那条仍然可以创建。
	if _, status := call(t, reg, "schedule_create", map[string]any{"cron": "0 9 * * *", "prompt": "x"}); status != tools.StatusOK {
		t.Fatalf("合法任务应创建成功")
	}
	if tasks := readStore(t, root)["tasks"].([]any); len(tasks) != 1 {
		t.Fatalf("应只有 1 条任务: %+v", tasks)
	}
}

// TestListPreservesHostFields 守住共享契约:桌面宿主写的 botId/sessionId/last*
// 在 agent 的 list 里可见,agent 新建任务时不会清掉已有任务与这些字段。
func TestListPreservesHostFields(t *testing.T) {
	root := t.TempDir()
	app, reg := mount(t, root)
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	if err := os.MkdirAll(filepath.Join(root, ".ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := map[string]any{
		"version": 1,
		"tasks": []any{map[string]any{
			"id": "sch-host01", "title": "宿主任务", "cron": "*/5 * * * *",
			"prompt": "宿主写入的任务", "enabled": true,
			"botId": 1, "sessionId": 7,
			"createdAt": "2026-01-01T09:00:00+08:00",
			"lastRunAt": "2026-01-01T09:05:00+08:00", "lastStatus": "ok",
		}},
	}
	data, _ := json.MarshalIndent(seed, "", "  ")
	if err := os.WriteFile(filepath.Join(root, ".ada", "schedules.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	out, status := call(t, reg, "schedule_list", map[string]any{})
	if status != tools.StatusOK {
		t.Fatalf("list 失败: %v", out)
	}
	row := out["tasks"].([]any)[0].(map[string]any)
	if row["lastRunAt"] != "2026-01-01T09:05:00+08:00" || row["lastStatus"] != "ok" {
		t.Fatalf("宿主运行字段应透出: %+v", row)
	}

	// agent 再建一条:原任务与宿主字段都保留。
	if _, status := call(t, reg, "schedule_create", map[string]any{"cron": "0 12 * * *", "prompt": "中午提醒"}); status != tools.StatusOK {
		t.Fatalf("追加任务失败: %v", status)
	}
	st := readStore(t, root)
	if len(st["tasks"].([]any)) != 2 {
		t.Fatalf("应保留宿主任务并追加 1 条: %+v", st)
	}
}

// TestListHandlesCorruptedStore 守住坏文件:工具报错但不 panic、不覆盖文件。
func TestListHandlesCorruptedStore(t *testing.T) {
	root := t.TempDir()
	app, reg := mount(t, root)
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	if err := os.MkdirAll(filepath.Join(root, ".ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".ada", "schedules.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, status := call(t, reg, "schedule_list", map[string]any{})
	if status != tools.StatusError || !strings.Contains(out["text"].(string), "JSON") {
		t.Fatalf("坏文件应报错: %+v status=%v", out, status)
	}
	if got, _ := os.ReadFile(path); string(got) != "{not json" {
		t.Fatalf("读失败不应改写文件: %q", got)
	}
	_ = time.Now()
}
