package cli

// plugin_scaffold 落点注入:四层目录进 plugin-helper config,
// 并并入 fs-local 白名单(不覆盖技能作用域已写入的根)。

import (
	"os"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

func TestApplyPluginScaffoldDirs(t *testing.T) {
	helper := &plugin.Manifest{ID: "plugin-helper"}
	fsl := &plugin.Manifest{ID: "fs-local", Config: map[string]any{
		"readRoots":  []string{"/skills"},
		"writeRoots": []string{"/skills"},
	}}
	dirs := strings.Join([]string{
		"global=/cfg/.ada/plugins",
		"shared=/home/bots/1/orchestration/plugins",
		"workspace=/proj/.ada/plugins",
		"private=/home/bots/2/plugins",
		"private=/home/bots/2/plugins-dup",
	}, string(os.PathListSeparator))
	applyPluginScaffoldDirs([]*plugin.Manifest{helper, fsl}, func(k string) string {
		if k == "ADA_RPC_PLUGIN_DIRS" {
			return dirs
		}
		return ""
	}, nil)

	scaffold, ok := helper.Config["scaffoldDirs"].(map[string]any)
	if !ok || len(scaffold) != 4 {
		t.Fatalf("scaffoldDirs 应有四层: %+v", helper.Config["scaffoldDirs"])
	}
	if scaffold["private"] != "/home/bots/2/plugins" {
		t.Fatalf("同等级先到者胜: %v", scaffold["private"])
	}
	for _, key := range []string{"readRoots", "writeRoots"} {
		roots, ok := fsl.Config[key].([]string)
		if !ok || len(roots) != 5 || roots[0] != "/skills" {
			t.Fatalf("%s 应保留原有根并追加四层: %+v", key, fsl.Config[key])
		}
	}
}

func TestApplyPluginScaffoldDirsNoEnv(t *testing.T) {
	helper := &plugin.Manifest{ID: "plugin-helper"}
	applyPluginScaffoldDirs([]*plugin.Manifest{helper}, func(string) string { return "" }, nil)
	if helper.Config != nil {
		t.Fatalf("无注入时不应写 config: %+v", helper.Config)
	}
}
