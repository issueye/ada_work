package hostcaps

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	seamcontrol "github.com/issueye/ada_go_v2/plugins/seam/control"
)

func TestGroupPluginTools(t *testing.T) {
	details := []seamcontrol.CapTool{
		{Name: "read_file", Source: "text-helper"},
		{Name: "write_file", Source: "text-helper"},
		{Name: "bot_task_list", Source: "bot-task-helper"},
		{Name: "internal", Source: ""},
		{Name: "another", Source: "core/agent-loop"},
	}
	got := groupPluginTools(details)
	want := map[string][]string{
		"text-helper":     {"read_file", "write_file"},
		"bot-task-helper": {"bot_task_list"},
		"core/agent-loop": {"another"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("工具归属应按 source 分组: got=%v want=%v", got, want)
	}
	if _, ok := got[""]; ok {
		t.Fatal("没有 source 的工具不应归到任何插件")
	}
}

func TestReadPluginReadme(t *testing.T) {
	dir := t.TempDir()
	if got := readPluginReadme(dir); got != "" {
		t.Fatalf("没有 README.md 时应返回空串,得到 %q", got)
	}
	want := "# 示例插件\n\n说明内容。\n"
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readPluginReadme(dir); got != strings.TrimSpace(want) {
		t.Fatalf("应读出 README.md 正文: got=%q want=%q", got, strings.TrimSpace(want))
	}
}
