package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// 宿主注入的家目录清单只影响 schedule 插件的路径配置与 disable 标记,
// 不改 preset 里的其它字段。记忆已改为宿主能力(host.memory.*),不再有文件路径。
func TestEnvOverrides(t *testing.T) {
	manifests := []*plugin.Manifest{
		{ID: "schedule-helper"},
		{ID: "text-helper"},
	}
	home := t.TempDir()
	schedulesFile := filepath.Join(home, "schedules.json")
	env := map[string]string{
		"ADA_RPC_SCHEDULES_FILE":  schedulesFile,
		"ADA_RPC_DISABLE_PLUGINS": "text-helper",
	}
	readDirs, writeDirs, err := envOverrides(manifests, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if len(readDirs) != 1 || len(writeDirs) != 1 {
		t.Fatalf("家目录清单应回报读写目录: read=%+v write=%+v", readDirs, writeDirs)
	}
	if got := manifests[0].Config["file"]; got != schedulesFile {
		t.Fatalf("schedule-helper.file 没被覆盖: %#v", manifests[0].Config)
	}
	if !manifests[1].Disabled {
		t.Fatalf("disable 没生效: %#v", manifests[1])
	}

	if _, _, err := envOverrides(manifests, func(k string) string {
		if k == "ADA_RPC_DISABLE_PLUGINS" {
			return "missing-helper"
		}
		return ""
	}); err == nil || !strings.Contains(err.Error(), "不存在的插件") {
		t.Fatalf("未知插件应报错: %v", err)
	}

	// 桌面对真实模型的「打开 preset 默认关闭的插件」:enable 改回 enabled,
	// 但用户在插件列表里的 disable 仍然优先(两者同时给时谁赢要说清楚)。
	reopened := []*plugin.Manifest{{ID: "retrospect", Disabled: true}}
	if _, _, err := envOverrides(reopened, func(k string) string {
		switch k {
		case "ADA_RPC_ENABLE_PLUGINS":
			return "retrospect"
		}
		return ""
	}); err != nil {
		t.Fatal(err)
	}
	if reopened[0].Disabled {
		t.Fatalf("enable 没生效: %#v", reopened[0])
	}
	if _, _, err := envOverrides(reopened, func(k string) string {
		switch k {
		case "ADA_RPC_ENABLE_PLUGINS", "ADA_RPC_DISABLE_PLUGINS":
			return "retrospect"
		}
		return ""
	}); err != nil {
		t.Fatal(err)
	}
	if !reopened[0].Disabled {
		t.Fatalf("disable 应覆盖 enable: %#v", reopened[0])
	}
}

func TestEnvOverridesMCPFile(t *testing.T) {
	m := &plugin.Manifest{ID: "mcp-client"}
	mcpFile := filepath.Join(t.TempDir(), "mcp.json")
	readDirs, writeDirs, err := envOverrides([]*plugin.Manifest{m}, func(k string) string {
		if k == "ADA_RPC_MCP_FILE" {
			return mcpFile
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(writeDirs) != 0 || len(readDirs) != 1 || readDirs[0] != mcpFile {
		t.Fatalf("MCP 配置只应把文件本身放进只读白名单: read=%+v write=%+v", readDirs, writeDirs)
	}
	if m.Config["file"] != mcpFile {
		t.Fatalf("mcp-client.file 没覆盖: %#v", m.Config)
	}
}

func TestLoadExtraPlugins(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{
  "id": "extra-plugin", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts"
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte("export function apply() {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifests := []*plugin.Manifest{{ID: "extra-plugin"}}
	if err := loadExtraPlugins(&manifests, func(k string) string {
		if k == "ADA_RPC_PLUGIN_DIRS" {
			return "workspace=" + dir + string(os.PathListSeparator) + "private=" + filepath.Join(dir, "missing")
		}
		return ""
	}); err != nil {
		t.Fatal(err)
	}
	if len(manifests) != 1 {
		t.Fatalf("影子内置同 id 应被拒: %d", len(manifests))
	}
	if got := LastPluginConflicts(); len(got) != 1 || got[0].ID != "extra-plugin" || got[0].KeptScope != plugin.ScopeBuiltin {
		t.Fatalf("冲突应可查询: %+v", got)
	}
	// 旧的无等级前缀格式不兼容:直接报错,不猜默认等级。
	if err := loadExtraPlugins(&manifests, func(k string) string {
		if k == "ADA_RPC_PLUGIN_DIRS" {
			return dir
		}
		return ""
	}); err == nil {
		t.Fatal("无等级前缀的旧格式应报错")
	}

	manifests = []*plugin.Manifest{{ID: "other"}}
	if err := loadExtraPlugins(&manifests, func(k string) string {
		if k == "ADA_RPC_PLUGIN_DIRS" {
			return "private=" + dir
		}
		return ""
	}); err != nil {
		t.Fatal(err)
	}
	if len(manifests) != 2 || manifests[1].ID != "extra-plugin" {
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
		if k == "ADA_RPC_PLUGIN_DIRS" {
			return "workspace=" + bad
		}
		return ""
	}); err != nil {
		t.Fatalf("坏插件目录不应拖垮宿主: %v", err)
	}
	if len(manifests) != 1 {
		t.Fatalf("坏插件不应被加载: %#v", manifests)
	}
}
