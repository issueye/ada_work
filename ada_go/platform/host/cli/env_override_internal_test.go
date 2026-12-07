package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// 宿主注入的团队覆盖只应该动 memory-helper.path 与 disable 标记，
// 不改 preset 里的其它字段。
func TestEnvOverrides(t *testing.T) {
	manifests := []*plugin.Manifest{
		{ID: "memory-helper", Config: map[string]any{"autoRecall": true}},
		{ID: "task-helper"},
		{ID: "text-helper"},
	}
	env := map[string]string{
		"ADA_ACP_MEMORY_FILE":     "/workspace/.ada/team/memory/private-3.json",
		"ADA_ACP_DISABLE_PLUGINS": "task-helper, text-helper",
	}
	if err := envOverrides(manifests, func(k string) string { return env[k] }); err != nil {
		t.Fatal(err)
	}
	if got := manifests[0].Config["path"]; got != env["ADA_ACP_MEMORY_FILE"] {
		t.Fatalf("memory-helper.path 没被覆盖: %#v", manifests[0].Config)
	}
	if manifests[0].Config["autoRecall"] != true {
		t.Fatalf("不应改掉已有配置: %#v", manifests[0].Config)
	}
	if !manifests[1].Disabled || !manifests[2].Disabled {
		t.Fatalf("disable 没生效: %#v %#v", manifests[1], manifests[2])
	}

	if err := envOverrides(manifests, func(k string) string {
		if k == "ADA_ACP_DISABLE_PLUGINS" {
			return "missing-helper"
		}
		return ""
	}); err == nil || !strings.Contains(err.Error(), "不存在的插件") {
		t.Fatalf("未知插件应报错: %v", err)
	}
}

func TestEnvOverridesMCPFile(t *testing.T) {
	m := &plugin.Manifest{ID: "mcp-client"}
	if err := envOverrides([]*plugin.Manifest{m}, func(k string) string {
		if k == "ADA_ACP_MCP_FILE" {
			return "/workspace/.ada/team/mcp.json"
		}
		return ""
	}); err != nil {
		t.Fatal(err)
	}
	if m.Config["file"] != "/workspace/.ada/team/mcp.json" {
		t.Fatalf("mcp-client.file 没覆盖: %#v", m.Config)
	}
}

func TestLoadExtraPlugins(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{
  "id": "team-extra", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts"
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte("export function apply() {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifests := []*plugin.Manifest{{ID: "team-extra"}}
	if err := loadExtraPlugins(&manifests, func(k string) string {
		if k == "ADA_ACP_PLUGIN_DIRS" {
			return dir + string(os.PathListSeparator) + filepath.Join(dir, "missing")
		}
		return ""
	}); err != nil {
		t.Fatal(err)
	}
	if len(manifests) != 1 {
		t.Fatalf("同 id 不应重复追加: %d", len(manifests))
	}

	manifests = []*plugin.Manifest{{ID: "other"}}
	if err := loadExtraPlugins(&manifests, func(k string) string {
		if k == "ADA_ACP_PLUGIN_DIRS" {
			return dir
		}
		return ""
	}); err != nil {
		t.Fatal(err)
	}
	if len(manifests) != 2 || manifests[1].ID != "team-extra" {
		t.Fatalf("额外插件没加载: %#v", manifests)
	}

	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "plugin.json"), []byte(`{
  "id": "bad-extra", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
  "caps": ["fs.list"]
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	manifests = []*plugin.Manifest{{ID: "other"}}
	if err := loadExtraPlugins(&manifests, func(k string) string {
		if k == "ADA_ACP_PLUGIN_DIRS" {
			return bad
		}
		return ""
	}); err != nil {
		t.Fatalf("坏插件目录不应拖垮宿主: %v", err)
	}
	if len(manifests) != 1 {
		t.Fatalf("坏插件不应被加载: %#v", manifests)
	}
}
