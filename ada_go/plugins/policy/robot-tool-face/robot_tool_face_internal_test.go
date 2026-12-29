package robottoolface

// 归类与声明口径单元守卫：从原 agent-loop/robot_tool_face_internal_test.go 迁移，
// 额外守注册用宽松 schema 不因空理由拒绝执行。

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func faceTool(name string, readOnly bool, tags ...string) tools.ToolInfo {
	return tools.ToolInfo{ToolDef: tools.ToolDef{Name: name, ReadOnly: readOnly, Tags: tags}}
}

func TestRobotToolClassDefaultFace(t *testing.T) {
	cases := []struct {
		tool tools.ToolInfo
		want bool
	}{
		{faceTool("subagent", false), true},
		{faceTool("bot_task_assign", false), true},
		{faceTool("plan_set", false), true},
		{faceTool("plan_update", false), true},
		{faceTool("brief_amend", false), true},
		{faceTool("ask_user", false), true},
		{faceTool("confirm", false), true},
		{faceTool("notify_user", false), true},
		{faceTool("read_file", true), true},
		{faceTool("list_dir", true), true},
		{faceTool("search_files", true), true},
		{faceTool("search_code", true), true},
		{faceTool("tool_find", true), true},
		{faceTool("memory_search", true), true},
		{faceTool("plugin_readonly_lookup", true), true},
		{faceTool("write_file", false, tools.TagWrite), false},
		{faceTool("edit_file", false, tools.TagWrite), false},
		{faceTool("run_shell", false), false},
		{faceTool("tool_exec", false), false},
		{faceTool("background_run", false), false},
		{faceTool("background_wait", true), false},
		{faceTool("plugin_dispatch", false, "dispatch"), true},
		{faceTool("plugin_plan", false, "plan"), true},
		{faceTool("plugin_writer", true, tools.TagWrite), false},
		{faceTool("plugin_confirm", true, "confirm"), false},
		{faceTool("plugin_validation", false, tools.TagValidation), false},
		{faceTool("plugin_unknown", false), false},
	}
	for _, c := range cases {
		class, got := robotToolClass(c.tool)
		if got != c.want {
			t.Errorf("%s 归类 %s:进默认面=%v,期望 %v", c.tool.Name, class, got, c.want)
		}
	}
}

func TestNarrowedMetaModes(t *testing.T) {
	cases := []struct {
		meta session.Meta
		want bool
	}{
		{session.Meta{ExecMode: "robot", Kind: "main"}, true},
		{session.Meta{ExecMode: "robot", Kind: "side"}, true},
		{session.Meta{ExecMode: "quiet", Kind: "main"}, true},
		{session.Meta{ExecMode: "robot"}, true},
		{session.Meta{ExecMode: "agent", Kind: "main"}, false},
		{session.Meta{ExecMode: "detail", Kind: "side"}, false},
		{session.Meta{ExecMode: "robot", Kind: "task"}, false},
		{session.Meta{ExecMode: "robot", Kind: "main", Agent: "execute"}, false},
		{session.Meta{ExecMode: "robot", Kind: "main", Parent: "p"}, false},
		{session.Meta{ExecMode: "robot", Kind: "main", Depth: 1}, false},
		{session.Meta{}, false},
	}
	for _, c := range cases {
		if got := narrowedMeta(c.meta); got != c.want {
			t.Errorf("meta %+v 收窄=%v,期望 %v", c.meta, got, c.want)
		}
	}
}

func TestDeclareResultAndPermissiveSchema(t *testing.T) {
	sch := permissiveDeclareSchema()
	if sch == nil {
		t.Fatal("宽松执行 schema 解析失败")
	}
	for _, raw := range []string{`{"reason":"改一行配置,还剩 2 步","remainingSteps":2}`, `{}`, `{"reason":""}`} {
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatal(err)
		}
		if err := sch.Validate(v); err != nil {
			t.Fatalf("宽松 schema 不应拒绝参数 %s: %v", raw, err)
		}
		res := declareResult([]byte(raw))
		if res.Status != tools.StatusOK || !strings.Contains(res.Content[0].Text, "已展开本轮工具面") {
			t.Fatalf("声明应返回展开结果: %+v", res)
		}
		if strings.Contains(raw, "改一行配置") && !strings.Contains(res.Content[0].Text, "声明理由:改一行配置,还剩 2 步。") {
			t.Fatalf("应带声明理由: %s", res.Content[0].Text)
		}
		if !strings.Contains(raw, "改一行配置") && !strings.Contains(res.Content[0].Text, "声明理由未填") {
			t.Fatalf("空理由应明示未填: %s", res.Content[0].Text)
		}
	}
	// 非 JSON 文本也兜底按空理由返回结果(纯函数不崩)。
	if res := declareResult([]byte(`not-json`)); res.Status != tools.StatusOK || !strings.Contains(res.Content[0].Text, "声明理由未填") {
		t.Fatalf("坏形状应仍按空理由展开: %+v", res)
	}
}

// TestFaceStateEvictsOldestNotAll 回归(批3):状态表满时淘汰最旧,
// 不整表清空连带在飞展开轮被重新收窄。
func TestFaceStateEvictsOldestNotAll(t *testing.T) {
	st := &faceState{expanded: map[string]turnFace{}}
	for i := 0; i < maxTrackedSessions; i++ {
		st.mark(sessionIDOf(i), "turn-1")
	}
	st.mark("s-new", "turn-1")
	if st.isExpanded(sessionIDOf(0), "turn-1") {
		t.Fatal("最旧登记应被淘汰")
	}
	if !st.isExpanded(sessionIDOf(maxTrackedSessions-1), "turn-1") || !st.isExpanded("s-new", "turn-1") {
		t.Fatal("在飞展开轮不应被整表清空连带清掉")
	}
	// 重复 mark 刷新顺序:刚展开的会话不因旧登记被淘汰。
	st.mark(sessionIDOf(1), "turn-2")
	st.mark("s-newer", "turn-1")
	if !st.isExpanded(sessionIDOf(1), "turn-2") {
		t.Fatal("重复声明应刷新淘汰顺序")
	}
}

func sessionIDOf(i int) string {
	return "s-" + strconv.Itoa(i)
}
