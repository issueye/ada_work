package app

// 机器人主轮工具面收窄(C)宿主守卫:展开状态投影可见
// (理由/剩余步数/未填明示/重复声明以后到为准)、契约 preamble
// 与工具纪律同步新工具面与声明展开方式(发送文本纪律与步数闸
// 已下沉 agent 插件 policy/robot-dispatch)。

import (
	"strings"
	"testing"
)

func TestExpandedDirectProjection(t *testing.T) {
	if _, _, ok := ExpandedDirectOf(nil); ok {
		t.Fatal("空消息不应报展开")
	}
	plain := &Message{Tools: []*ToolCall{{Name: "read_file", State: ToolDone}}}
	if _, ok := ExpandedDirectLabel(plain); ok {
		t.Fatal("未声明不应报展开")
	}
	m := &Message{Tools: []*ToolCall{
		{Name: DeclareShortTaskTool, State: ToolDone,
			Args: `{"reason":"改一行配置","remainingSteps":2}`},
		{Name: "write_file", State: ToolDone},
	}}
	reason, steps, ok := ExpandedDirectOf(m)
	if !ok || reason != "改一行配置" || steps != 2 {
		t.Fatalf("展开投影应带理由与剩余步数:%q %d %v", reason, steps, ok)
	}
	label, ok := ExpandedDirectLabel(m)
	if !ok || !strings.Contains(label, "本轮已展开直做") ||
		!strings.Contains(label, "改一行配置") || !strings.Contains(label, "还剩 2 步") {
		t.Fatalf("展开标签应明示状态/理由/步数:%q", label)
	}
	// 理由未填也算展开,标签明示未填不编造。
	bare := &Message{Tools: []*ToolCall{{Name: DeclareShortTaskTool, State: ToolDone, Args: `{}`}}}
	label, ok = ExpandedDirectLabel(bare)
	if !ok || !strings.Contains(label, "本轮已展开直做") ||
		!strings.Contains(label, "理由未填") {
		t.Fatalf("空理由展开应明示未填:%q %v", label, ok)
	}
	// 重复声明以后到为准。
	m.Tools = append(m.Tools, &ToolCall{Name: DeclareShortTaskTool, State: ToolDone,
		Args: `{"reason":"补一步验证","remainingSteps":1}`})
	reason, steps, _ = ExpandedDirectOf(m)
	if reason != "补一步验证" || steps != 1 {
		t.Fatalf("重复声明应以后到为准:%q %d", reason, steps)
	}
}

// 纪律三处同口径:默认工具面构成、声明展开方式、展开只限
// 本轮与界面明示。
func TestRobotDisciplineToolFace(t *testing.T) {
	// 工具纪律文本已下沉 tool-discipline 插件且与 dispatch
	// 去重(不再宣称工具面),此处只守 preamble 口径。
	for name, text := range map[string]string{
		"robotPreamble": robotPreamble,
	} {
		for _, want := range []string{
			"默认工具面只有派发/计划/问答汇报/只读速查",
			"写文件/shell/tool_exec 不在默认面",
			"declare_short_task",
			"展开只限本轮",
			"本轮已展开直做",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s 缺工具面要点 %q", name, want)
			}
		}
	}
}

// TestExpandedDirectIgnoresFailedDeclare 回归(批3):declare 失败或
// 还在运行的卡片不算已展开,状态条不假报;失败后成功声明仍报展开。
func TestExpandedDirectIgnoresFailedDeclare(t *testing.T) {
	failed := &Message{Tools: []*ToolCall{
		{Name: DeclareShortTaskTool, State: ToolFailed, Args: `{"reason":"改一行","remainingSteps":0}`},
	}}
	if _, ok := ExpandedDirectLabel(failed); ok {
		t.Fatal("declare 失败不应报已展开直做")
	}
	running := &Message{Tools: []*ToolCall{
		{Name: DeclareShortTaskTool, State: ToolRunning, Args: `{"reason":"改一行"}`},
	}}
	if _, ok := ExpandedDirectLabel(running); ok {
		t.Fatal("declare 运行中不应报已展开直做")
	}
	recovered := &Message{Tools: []*ToolCall{
		{Name: DeclareShortTaskTool, State: ToolFailed, Args: `{"reason":"第一次"}`},
		{Name: DeclareShortTaskTool, State: ToolDone, Args: `{"reason":"第二次","remainingSteps":"2"}`},
	}}
	reason, steps, ok := ExpandedDirectOf(recovered)
	if !ok || reason != "第二次" || steps != 2 {
		t.Fatalf("失败后成功声明应报展开且步数容错: %q %d %v", reason, steps, ok)
	}
}
