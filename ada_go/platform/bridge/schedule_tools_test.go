package bridge_test

// schedule-helper 已迁到 TS:ada:sched 计算 cron 的校验与下次触发,
// 清单仍是 /workspace/.ada/schedules.json(与桌面宿主共享)。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestJSScheduleHelper(t *testing.T) {
	dir := t.TempDir()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(id string, cfg map[string]any) {
		t.Helper()
		mk := builtins.Plugins()[id]
		if mk == nil {
			t.Fatalf("内置插件缺失: %s", id)
		}
		if _, err := mountPlugin(t, app, mk(), contract.NewConfig(cfg)); err != nil {
			t.Fatalf("挂载 %s 失败: %v", id, err)
		}
	}
	mount("seam-fs", nil)
	mount("fs-local", map[string]any{"workspace": dir})
	mount("seam-tools", nil)

	manifest, err := plugin.Load("../../plugins/tool/schedule-helper")
	if err != nil {
		t.Fatalf("读取 schedule-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 schedule-helper 失败: %v", err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 schedule-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("schedule-helper 未就绪: %v", err)
	}
	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	call := func(name, args string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: name, Args: json.RawMessage(args)})
		if err != nil {
			t.Fatalf("调用 %s 失败: %v", name, err)
		}
		return res
	}
	text := func(res seamtools.Result) string {
		if len(res.Content) == 0 {
			return ""
		}
		return res.Content[0].Text
	}
	decode := func(res seamtools.Result) map[string]any {
		t.Helper()
		var out map[string]any
		if err := json.Unmarshal([]byte(text(res)), &out); err != nil {
			t.Fatalf("结果不是 JSON: %v\n%s", err, text(res))
		}
		return out
	}

	// 文件不存在时按空清单处理。
	if got := decode(call("schedule_list", `{}`)); got["count"] != float64(0) {
		t.Fatalf("空清单应返回 count=0: %+v", got)
	}

	// 创建:校验 cron、生成 id、写出清单与下次触发。
	res := call("schedule_create", `{"cron":"0 9 * * *","prompt":"每天早上汇总今天的任务"}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("schedule_create 失败: %+v", res)
	}
	created := decode(res)
	id, _ := created["id"].(string)
	if !strings.HasPrefix(id, "sch-") || len(id) != 12 {
		t.Fatalf("任务 id 不对: %q", id)
	}
	if created["count"] != float64(1) || created["enabled"] != true {
		t.Fatalf("创建结果不对: %+v", created)
	}
	if next, _ := created["next"].(string); !regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$`).MatchString(next) {
		t.Fatalf("下次触发格式不对: %q", next)
	}

	// 清单落盘:与桌面宿主共享的格式(version + tasks)。
	body, err := os.ReadFile(filepath.Join(dir, ".ada", "schedules.json"))
	if err != nil {
		t.Fatalf("没有写出清单: %v", err)
	}
	var doc struct {
		Version int `json:"version"`
		Tasks   []struct {
			ID      string `json:"id"`
			Cron    string `json:"cron"`
			Prompt  string `json:"prompt"`
			Enabled bool   `json:"enabled"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("清单不是合法 JSON: %v", err)
	}
	if doc.Version != 1 || len(doc.Tasks) != 1 || doc.Tasks[0].ID != id ||
		doc.Tasks[0].Cron != "0 9 * * *" || !doc.Tasks[0].Enabled {
		t.Fatalf("清单内容不对: %+v", doc)
	}

	// 列表:启用中的任务带 next。
	listed := decode(call("schedule_list", `{"limit":10}`))
	tasks, _ := listed["tasks"].([]any)
	if listed["count"] != float64(1) || len(tasks) != 1 {
		t.Fatalf("列表内容不对: %+v", listed)
	}
	row := tasks[0].(map[string]any)
	if row["id"] != id || row["next"] == nil || row["next"] == "" {
		t.Fatalf("列表行不对: %+v", row)
	}

	// 停用:不再给 next;显式 enabled 优先于取反。
	toggled := decode(call("schedule_toggle", `{"id":"`+id+`","enabled":false}`))
	if toggled["enabled"] != false || toggled["next"] != nil {
		t.Fatalf("停用结果不对: %+v", toggled)
	}
	toggled = decode(call("schedule_toggle", `{"id":"`+id+`"}`))
	if toggled["enabled"] != true {
		t.Fatalf("省略 enabled 应取反: %+v", toggled)
	}

	// 边界:cron 非法、prompt 为空、id 不存在。
	res = call("schedule_create", `{"cron":"bad","prompt":"x"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "cron 非法") {
		t.Fatalf("非法 cron 应报错: %+v", res)
	}
	res = call("schedule_create", `{"cron":"0 9 * * *","prompt":"   "}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "prompt 不能为空") {
		t.Fatalf("空 prompt 应报错: %+v", res)
	}
	res = call("schedule_delete", `{"id":"sch-none"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "没有这条任务") {
		t.Fatalf("删除不存在任务应报错: %+v", res)
	}

	// 删除后清单为空。
	deleted := decode(call("schedule_delete", `{"id":"`+id+`"}`))
	if deleted["deleted"] != id || deleted["count"] != float64(0) {
		t.Fatalf("删除结果不对: %+v", deleted)
	}
	body, err = os.ReadFile(filepath.Join(dir, ".ada", "schedules.json"))
	if err != nil {
		t.Fatalf("删除后清单不可读: %v", err)
	}
	if err := json.Unmarshal(body, &doc); err != nil || len(doc.Tasks) != 0 {
		t.Fatalf("删除后清单应无任务: %v %+v", err, doc)
	}
}
