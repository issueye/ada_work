package agentloop

// 机器人主轮工具面收窄(C)归类守卫:默认面含派发/计划/
// 问答/只读速查,不含写/shell/tool_exec;插件工具按语义
// 声明归类,无只读声明默认只进展开面。

import (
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
		// 派发/计划/问答:非只读也进默认面(主轮本职)。
		{faceTool("subagent", false), true},
		{faceTool("bot_task_assign", false), true},
		{faceTool("plan_set", false), true},
		{faceTool("plan_update", false), true},
		{faceTool("brief_amend", false), true},
		{faceTool("ask_user", false), true},
		{faceTool("confirm", false), true},
		{faceTool("notify_user", false), true},
		// 只读速查:声明只读进默认面。
		{faceTool("read_file", true), true},
		{faceTool("list_dir", true), true},
		{faceTool("search_files", true), true},
		{faceTool("search_code", true), true},
		{faceTool("tool_find", true), true},
		{faceTool("memory_search", true), true},
		{faceTool("plugin_readonly_lookup", true), true},
		// 写/shell/借道入口:不进默认面。
		{faceTool("write_file", false, tools.TagWrite), false},
		{faceTool("edit_file", false, tools.TagWrite), false},
		{faceTool("run_shell", false), false},
		{faceTool("tool_exec", false), false},
		{faceTool("background_run", false), false},
		{faceTool("background_wait", true), false},
		// 插件工具按声明归类:语义类 tag 进面,副作用 tag
		// 与无声明不进面;矛盾声明保守不进面。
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

func TestRobotFaceForModes(t *testing.T) {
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
		if got := robotFaceFor(&fakeSession{meta: c.meta}).narrowed; got != c.want {
			t.Errorf("meta %+v 收窄=%v,期望 %v", c.meta, got, c.want)
		}
	}
}

func TestDeclareShortTaskAlwaysExpands(t *testing.T) {
	face := robotToolFace{narrowed: true}
	res := face.declare([]byte(`{"reason":"改一行配置,还剩 2 步","remainingSteps":2}`))
	if !face.expanded || face.reason != "改一行配置,还剩 2 步" {
		t.Fatalf("声明后应展开并记理由:%+v", face)
	}
	if res.Status != tools.StatusOK || !strings.Contains(res.Content[0].Text, "已展开本轮工具面") {
		t.Fatalf("声明结果应明示展开:%+v", res)
	}
	// 理由为空/参数坏形状也展开(宿主不拒绝),只明示未填。
	face2 := robotToolFace{narrowed: true}
	res2 := face2.declare([]byte(`not-json`))
	if !face2.expanded || !strings.Contains(res2.Content[0].Text, "理由未填") {
		t.Fatalf("空理由也应展开并明示:%+v %+v", face2, res2)
	}
}
