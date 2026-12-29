package toolexposure

// 裁剪规则契约(下沉批D,原 agent-loop tools_compact 测试迁入并
// 扩逃生口补齐):名单内保留、名单外裁剪、find/exec 自动补且
// 被上游删除时补回原位、拼错忽略不回退全暴露、scope 外不补。

import (
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func schemaNames(list []llm.ToolSchema) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.Name)
	}
	return out
}

func schemasOf(names ...string) []llm.ToolSchema {
	out := make([]llm.ToolSchema, 0, len(names))
	for _, n := range names {
		out = append(out, llm.ToolSchema{Name: n, Description: n + " 说明"})
	}
	return out
}

func infosOf(names ...string) []tools.ToolInfo {
	out := make([]tools.ToolInfo, 0, len(names))
	for _, n := range names {
		out = append(out, tools.ToolInfo{Name: n, Summary: n + " 说明"})
	}
	return out
}

func assertNames(t *testing.T, got []llm.ToolSchema, want []string) {
	t.Helper()
	names := schemaNames(got)
	if len(names) != len(want) {
		t.Fatalf("工具面应为 %v,实际 %v", want, names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("工具面应为 %v,实际 %v", want, names)
		}
	}
}

// TestCompactKeepsExposedAndEscapeHatch 守住三条:名单内的保留、
// 名单外的去掉、find/exec 自动补(否则隐藏工具全部不可达),
// 顺序为注册表顺序(与下沉前 compactTools 等价)。
func TestCompactKeepsExposedAndEscapeHatch(t *testing.T) {
	all := []string{"read_file", "http_request", "memory_write", FindToolName, ExecToolName}
	got := compactSchemas(schemasOf(all...), infosOf(all...), []string{"read_file"})
	assertNames(t, got, []string{"read_file", FindToolName, ExecToolName})
}

// TestCompactRestoresDeletedEscapeHatch 逃生口不变量:上游插件
// 把 tool_find/tool_exec 从请求里删掉,裁剪后仍补回注册表原位;
// 名单内普通工具被上游删除不复活(只有逃生口有补齐保证)。
func TestCompactRestoresDeletedEscapeHatch(t *testing.T) {
	all := []string{"read_file", FindToolName, "http_request", ExecToolName}
	req := schemasOf("http_request") // 上游删光,只剩名单外工具
	got := compactSchemas(req, infosOf(all...), []string{"read_file"})
	assertNames(t, got, []string{FindToolName, ExecToolName})
	for _, s := range got {
		if s.Description == "" {
			t.Fatalf("补齐的逃生口 %s 应带注册表说明", s.Name)
		}
	}
}

// TestCompactIgnoresUnknownNames 名单拼错/插件被禁用安静忽略,
// 不退化成全暴露;空名单+无逃生口注册裁到空集(数据错配由
// 装配期发现,不在裁剪里偷偷兜底)。
func TestCompactIgnoresUnknownNames(t *testing.T) {
	all := []string{"read_file", "http_request"}
	got := compactSchemas(schemasOf(all...), infosOf(all...), []string{"read_file", "no_such_tool"})
	assertNames(t, got, []string{"read_file"})
	got = compactSchemas(schemasOf(all...), infosOf(all...), nil)
	assertNames(t, got, nil)
}

// TestCompactRespectsToolScope 裁剪不绕过子代理工具范围:
// registered 已是 List(scope) 结果,scope 外的工具与逃生口
// 即使写进名单也不凭空出现。
func TestCompactRespectsToolScope(t *testing.T) {
	got := compactSchemas(schemasOf("read_file"), infosOf("read_file"),
		[]string{"read_file", "run_shell", FindToolName, ExecToolName})
	assertNames(t, got, []string{"read_file"})
}

// TestCompactKeepsSyntheticExposedSchema 请求里不在注册表的
// 合成 schema 只在名单内保留(其它插件注入面不被裁剪误删,
// 名单外合成面照裁)。
func TestCompactKeepsSyntheticExposedSchema(t *testing.T) {
	req := schemasOf("read_file", "synthetic_tool", "hidden_synthetic")
	got := compactSchemas(req, infosOf("read_file"), []string{"read_file", "synthetic_tool"})
	assertNames(t, got, []string{"read_file", "synthetic_tool"})
}
