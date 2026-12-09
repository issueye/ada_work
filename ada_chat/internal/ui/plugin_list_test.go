package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestPluginListDialog 守住用户菜单里的「插件」列表:
// 上半部分是桌面已装载 UI 插件,下半部分是当前机器人 ACP 报告的 agent 插件。
func TestPluginListDialog(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小张", State: app.BotRunning,
		Caps: &app.Capabilities{
			Tools:   []string{"read_file", "git_status"},
			Plugins: []string{"agent-loop", "fs-local", "git-helper"},
		},
	}}
	a.Sessions[0].BotID = 1

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()

	// 左下角用户区 →「插件」。
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("打开用户菜单失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("插件列表"); err != nil {
		t.Fatalf("点插件入口失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	// 桌面插件用**合并后**的 id:界面与后端在同一份 plugin.json 里(见 ada_go/plugins)。
	for _, want := range []string{"桌面插件", "机器人插件", "todo-panel", "task-helper", "schedule-helper", "agent-loop", "git-helper"} {
		if _, ok := tt.Find(want); !ok && !tt.HasText(want) {
			t.Fatalf("插件列表缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "plugin-list.png")
}
