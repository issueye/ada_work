package agentloop

// 「只暴露重要工具」的裁剪规则:名单之外的工具不进 schema,但 find/exec 必须
// 始终可达——它们是把隐藏工具放出来的唯一入口。

import (
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func toolInfoNames(list []tools.ToolInfo) []string {
	out := make([]string, 0, len(list))
	for _, t := range list {
		out = append(out, t.Name)
	}
	return out
}

// TestCompactToolsKeepsExposedAndEscapeHatch 守住三条:
// 名单内的保留、名单外的去掉、find/exec 自动补(否则所有隐藏工具都不可达)。
func TestCompactToolsKeepsExposedAndEscapeHatch(t *testing.T) {
	list := []tools.ToolInfo{
		{Name: "read_file", Summary: "读文件"},
		{Name: "http_request", Summary: "发请求"},
		{Name: "memory_write", Summary: "写记忆"},
		{Name: findToolName, Summary: "查工具"},
		{Name: execToolName, Summary: "调工具"},
	}
	got := toolInfoNames(compactTools(list, []string{"read_file"}))
	want := []string{"read_file", findToolName, execToolName}
	if len(got) != len(want) {
		t.Fatalf("暴露集合应为 %v,实际 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("暴露集合应为 %v,实际 %v", want, got)
		}
	}
}

// TestCompactToolsIgnoresUnknownNames 守住「名单拼错/插件被禁用」时安静忽略,
// 不因为自动补入口就把整份清单退化成全暴露。
func TestCompactToolsIgnoresUnknownNames(t *testing.T) {
	list := []tools.ToolInfo{
		{Name: "read_file"},
		{Name: "http_request"},
	}
	if got := toolInfoNames(compactTools(list, []string{"read_file", "no_such_tool"})); len(got) != 1 || got[0] != "read_file" {
		t.Fatalf("未知名字应被忽略,实际 %v", got)
	}
	// 空名单 + 没有 find/exec 注册:结果为空(工具全隐藏),这是数据错配,
	// 由调用方(装配期)负责发现,不在裁剪函数里偷偷兜底。
	if got := toolInfoNames(compactTools(list, nil)); len(got) != 0 {
		t.Fatalf("空名单应裁剪到空集,实际 %v", got)
	}
}

// TestCompactToolsRespectsToolScope 守住裁剪不会绕过子代理的工具范围:
// 输入已经是 List(scope) 的结果,裁剪只做「少给」,不做「多给」。
func TestCompactToolsRespectsToolScope(t *testing.T) {
	// 子代理范围只允许 read_file:即使 expose 名单里写了 run_shell,也不会凭空出现。
	list := []tools.ToolInfo{{Name: "read_file"}}
	if got := toolInfoNames(compactTools(list, []string{"read_file", "run_shell"})); len(got) != 1 || got[0] != "read_file" {
		t.Fatalf("裁剪不该把范围外的工具加回来,实际 %v", got)
	}
}
