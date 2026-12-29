package app

// 机器人主轮工具面收窄(C)宿主守卫:展开状态投影可见
// (理由/剩余步数/未填明示/重复声明以后到为准)、纪律
// 三处同步新工具面与声明展开方式、步数闸不数声明工具。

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
	bare := &Message{Tools: []*ToolCall{{Name: DeclareShortTaskTool, Args: `{}`}}}
	label, ok = ExpandedDirectLabel(bare)
	if !ok || !strings.Contains(label, "本轮已展开直做") ||
		!strings.Contains(label, "理由未填") {
		t.Fatalf("空理由展开应明示未填:%q %v", label, ok)
	}
	// 重复声明以后到为准。
	m.Tools = append(m.Tools, &ToolCall{Name: DeclareShortTaskTool,
		Args: `{"reason":"补一步验证","remainingSteps":1}`})
	reason, steps, _ = ExpandedDirectOf(m)
	if reason != "补一步验证" || steps != 1 {
		t.Fatalf("重复声明应以后到为准:%q %d", reason, steps)
	}
}

// 纪律三处同口径:默认工具面构成、声明展开方式、展开只限
// 本轮与界面明示。
func TestRobotDisciplineToolFace(t *testing.T) {
	for name, text := range map[string]string{
		"robotDispatchDiscipline": robotDispatchDiscipline,
		"robotPreamble":           robotPreamble,
		"toolDiscipline":          toolDiscipline,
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

// 步数软闸不数声明展开(期望动作与派发同口径)。
func TestStepGateIgnoresDeclareShortTask(t *testing.T) {
	m := &Message{Tools: []*ToolCall{
		{Name: "read_file"}, {Name: "read_file"},
		{Name: DeclareShortTaskTool}, {Name: "subagent"},
	}}
	if got := nonSubagentToolCount(m); got != 2 {
		t.Fatalf("声明与派发不计步数闸,期望 2 实际 %d", got)
	}
}
