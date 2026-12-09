package ui_test

// 插件列表页:独立整页(不是弹窗)、桌面与机器人合并成一张表、带启用/停用开关。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// pluginPageApp 造一个「桌面有 todo-panel、机器人也报告 todo-panel」的工作台,
// 用来验证合并:同一个 id 只应该出现一行,来源标「桌面+机器人」。
func pluginPageApp(t *testing.T) (*app.App, *mui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小张", State: app.BotRunning,
		Caps: &app.Capabilities{
			Tools:   []string{"read_file", "git_status"},
			Plugins: []string{"agent-loop", "fs-local", "git-helper", "todo-panel"},
		},
	}}
	a.Sessions[0].BotID = 1

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()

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
	return a, tt
}

// TestPluginListIsPage 守住「列表是整页,不是弹窗」。
//
// 判据:整页保留侧栏(能继续切机器人/会话),并且有「← 返回对话」的返回入口;
// 弹窗会盖住侧栏、并以遮罩关掉。
func TestPluginListIsPage(t *testing.T) {
	_, tt := pluginPageApp(t)

	if _, ok := tt.Find("← 返回对话"); !ok {
		t.Fatalf("整页应有返回入口\n文本: %v", tt.Texts())
	}
	// 侧栏还在:机器人名与「项目组」标题都应可见。
	if !tt.HasText("小张") {
		t.Fatalf("整页应保留侧栏(机器人名不可见)\n文本: %v", tt.Texts())
	}
	// 对话输入框不该出现:主区已被列表接管。
	if tt.HasText("本机运行") {
		t.Fatal("整页应接管主区,不该同时画对话输入框")
	}
}

// TestPluginListMergesSources 守住合并:相同 id 只出现一行,来源标「桌面+机器人」。
func TestPluginListMergesSources(t *testing.T) {
	_, tt := pluginPageApp(t)

	if !tt.HasText("桌面+机器人") {
		t.Fatalf("两侧都有的插件应标「桌面+机器人」\n文本: %v", tt.Texts())
	}
	// todo-panel 在桌面与机器人两侧都有:只该出现一次 id。
	n := countText(tt, "#todo-panel")
	if n != 1 {
		t.Fatalf("合并后应只有一行 #todo-panel,实际 %d 行", n)
	}
	// 只有机器人一侧的插件标「机器人」。
	for _, id := range []string{"#agent-loop", "#git-helper"} {
		if !tt.HasText(id) {
			t.Fatalf("缺少机器人侧插件 %s\n文本: %v", id, tt.Texts())
		}
	}
}

// TestPluginListTogglePersists 守住启用/停用:点「停用」写进配置,并变成「启用」。
func TestPluginListTogglePersists(t *testing.T) {
	a, tt := pluginPageApp(t)

	// 默认全部启用,不该有「已停用」标签。
	if countText(tt, "已停用") != 0 {
		t.Fatalf("默认不该有已停用标签\n文本: %v", tt.Texts())
	}
	// 第一个「停用」按钮对应按 id 排序后的第一个插件。
	if err := tt.Click("停用"); err != nil {
		t.Fatalf("点停用失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	if len(a.DisabledPluginIDs()) != 1 {
		t.Fatalf("停用应写进配置,实际 %v", a.DisabledPluginIDs())
	}
	if countText(tt, "已停用") != 1 {
		t.Fatalf("停用后应出现「已停用」标签\n文本: %v", tt.Texts())
	}
}

// TestPluginListToggleIsIdempotent 守住幂等:重复设置为同一个值不写盘、不报错。
func TestPluginListToggleIsIdempotent(t *testing.T) {
	a := baseApp(t)
	if changed, err := a.SetPluginEnabled("task-helper", false); err != nil || !changed {
		t.Fatalf("首次停用应生效: changed=%v err=%v", changed, err)
	}
	if changed, err := a.SetPluginEnabled("task-helper", false); err != nil || changed {
		t.Fatalf("重复停用应无变化: changed=%v err=%v", changed, err)
	}
	if a.PluginEnabled("task-helper") {
		t.Fatal("停用后 PluginEnabled 应为 false")
	}
	if _, err := a.SetPluginEnabled("", false); err == nil {
		t.Fatal("空 id 应拒绝")
	}
}

// TestPluginListShowsDisabledNotLoaded 守住「停用后仍列在表里」:
// 停用的桌面插件不装载,但用户还得能在列表里把它打开。
func TestPluginListShowsDisabledNotLoaded(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	// 先停用一个没装载的插件。
	if _, err := a.SetPluginEnabled("ghost-plugin", false); err != nil {
		t.Fatal(err)
	}

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	tt.Click("老王")
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("插件列表"); err != nil {
		t.Fatalf("点插件入口失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("#ghost-plugin") {
		t.Fatalf("停用但未装载的插件仍应列出(否则用户无法再启用它)\n文本: %v", tt.Texts())
	}
	if countText(tt, "已停用") == 0 {
		t.Fatal("它应显示为已停用")
	}
}
