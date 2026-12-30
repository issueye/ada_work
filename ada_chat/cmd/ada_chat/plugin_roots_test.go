package main

// 桌面插件搜索根必须含等级目录的用户自建两层:plugin_scaffold
// 生成的 fullstack/ui 面板落在那里,不扫面板永远不出现。
// 项目层(workspace)不扫:仓库代码不自动进桌面 UI。

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func TestPluginRootsIncludeLevelDirs(t *testing.T) {
	home := t.TempDir()
	state := &app.App{
		Prefs: app.Prefs{HomeRoot: home},
		Bots: []*app.Bot{
			{ID: 1},
			{ID: 2},
			{ID: 3},
		},
	}
	roots := pluginRoots(state)
	joined := strings.Join(roots, "\n")
	for _, want := range []string{
		filepath.Join(home, "bots", "1", "plugins"),
		filepath.Join(home, "bots", "2", "plugins"),
		filepath.Join(home, "bots", "3", "plugins"),
		app.GlobalPluginsDir(),
	} {
		if want != "" && !strings.Contains(joined, want) {
			t.Fatalf("搜索根缺 %s:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "orchestration") {
		t.Fatalf("旧编排目录不应进搜索根:\n%s", joined)
	}
	// 顺序:机器人层在全局之前(先到先得)。
	idxPrivate := strings.Index(joined, filepath.Join(home, "bots", "1", "plugins"))
	idxGlobal := -1
	if g := app.GlobalPluginsDir(); g != "" {
		idxGlobal = strings.Index(joined, g)
	}
	if idxPrivate < 0 || (idxGlobal >= 0 && idxPrivate > idxGlobal) {
		t.Fatalf("等级顺序应为机器人>全局:\n%s", joined)
	}
}
