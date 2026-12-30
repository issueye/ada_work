package ui_test

// 插件列表页:独立整页(不是弹窗)、桌面与机器人合并成一张表、带启用/停用开关。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// pluginPageApp 造一个「桌面有 todo-panel、机器人也报告 todo-panel」的工作台,
// 用来验证合并:同一个 id 只应该出现一行,来源标「桌面+机器人」。
func pluginPageApp(t *testing.T) (*app.App, *hostui.Tester) {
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
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()

	openPluginListPage(t, tt)
	return a, tt
}

// clickPluginList 点插件列表里的按钮:行高含控制区,目标可能在折叠
// 下方,先滚动再点(整页内容区可滚动)。
func clickPluginList(t *testing.T, tt *hostui.Tester, label string) {
	t.Helper()
	for i := 0; i < 12; i++ {
		if err := tt.Click(label); err == nil {
			return
		}
		tt.Scroll(700, 450, 0, 320)
		tt.Advance(60 * time.Millisecond)
		tt.Frame()
	}
	t.Fatalf("点 %q 失败(滚动后仍不可达)\n文本: %v", label, tt.Texts())
}

// openPluginListPage 从侧栏底部的插件面板进「插件列表」整页。
func openPluginListPage(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	openPluginTray(t, tt)
	if err := tt.Click("插件列表"); err != nil {
		t.Fatalf("点插件列表入口失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
}

// TestPluginListIsPage 守住「列表是整页,不是弹窗」。
//
// 判据:整页保留侧栏(能继续切机器人/会话),并且有「← 返回会话」的返回入口;
// 弹窗会盖住侧栏、并以遮罩关掉。
func TestPluginListIsPage(t *testing.T) {
	_, tt := pluginPageApp(t)

	if _, ok := tt.Find("返回会话"); !ok {
		t.Fatalf("整页应有返回入口\n文本: %v", tt.Texts())
	}
	// 侧栏还在:机器人名应可见。
	if !tt.HasText("小张") {
		t.Fatalf("整页应保留侧栏(机器人名不可见)\n文本: %v", tt.Texts())
	}
	// 对话输入框不该出现:主区已被列表接管。
	if hasSendButton(tt) {
		t.Fatal("整页应接管主区,不该同时画对话输入框")
	}
	shot(t, tt, "plugin-list-page.png")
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

	// 默认全部启用,不该有「全局已停用」标签。
	if countText(tt, "全局已停用") != 0 {
		t.Fatalf("默认不该有全局已停用标签\n文本: %v", tt.Texts())
	}
	// 第一个「全局停用」按钮对应按 id 排序后的第一个插件。
	if err := tt.Click("全局停用"); err != nil {
		t.Fatalf("点停用失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	if len(a.DisabledPluginIDs()) != 1 {
		t.Fatalf("停用应写进配置,实际 %v", a.DisabledPluginIDs())
	}
	if countText(tt, "全局已停用") != 1 {
		t.Fatalf("停用后应出现「全局已停用」标签\n文本: %v", tt.Texts())
	}
}

// TestPluginListSlotToggleUI 守住桌面插件展开详情后可单独停用某个槽位。
func TestPluginListSlotToggleUI(t *testing.T) {
	a, tt := pluginPageApp(t)
	oldSlots := append([]app.DisabledPluginSlot(nil), a.Prefs.DisabledPluginSlots...)
	t.Cleanup(func() {
		a.Prefs.DisabledPluginSlots = oldSlots
		_ = a.SavePrefs()
	})
	for i := 0; i < 30 && !tt.HasText("window.pet"); i++ {
		if err := tt.Click("技术详情"); err != nil {
			break
		}
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("window.pet") {
		t.Fatalf("展开详情后应显示 pet-buddy 的 window.pet 槽位\n文本: %v", tt.Texts())
	}
	if !tt.HasText("桌面槽位（可单独停用，不影响该插件的其它槽位）") {
		t.Fatal("应显示桌面槽位说明")
	}
	if countText(tt, "停用插槽") == 0 {
		t.Fatal("槽位行应提供「停用插槽」按钮")
	}
	if err := tt.Click("停用插槽"); err != nil {
		t.Fatalf("点停用插槽失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if len(a.Prefs.DisabledPluginSlots) == 0 {
		t.Fatal("点击停用插槽后未写入 DisabledPluginSlots")
	}
	if !tt.HasText("启用插槽") {
		t.Fatal("停用后对应槽位应显示「启用插槽」")
	}
}

// TestPluginListToggleIsIdempotent 守住幂等:重复设置为同一个值不写盘、不报错。
func TestPluginListToggleIsIdempotent(t *testing.T) {
	a := baseApp(t)
	if changed, err := a.SetPluginEnabled("review-panel", false); err != nil || !changed {
		t.Fatalf("首次停用应生效: changed=%v err=%v", changed, err)
	}
	if changed, err := a.SetPluginEnabled("review-panel", false); err != nil || changed {
		t.Fatalf("重复停用应无变化: changed=%v err=%v", changed, err)
	}
	if a.PluginEnabled("review-panel") {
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
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	openPluginListPage(t, tt)

	if !tt.HasText("#ghost-plugin") {
		t.Fatalf("停用但未装载的插件仍应列出(否则用户无法再启用它)\n文本: %v", tt.Texts())
	}
	if countText(tt, "全局已停用") == 0 {
		t.Fatal("它应显示为已停用")
	}
}

// TestPluginListLevelsAndOverride 守住批 B3 界面:等级标签按四层目录
// 扫描标注、等级筛选收窄列表、机器人覆盖三态行内切换并落盘,且与
// 全局开关分开标注生效范围。
func TestPluginListLevelsAndOverride(t *testing.T) {
	a := baseApp(t)
	ws := t.TempDir()
	// 项目层插件与机器人层插件各一个,都进 caps(已装配)。
	for _, spec := range []struct{ root, id string }{
		{filepath.Join(ws, ".ada", "plugins"), "proj-plugin"},
		{a.BotPluginsDir(1), "priv-plugin"},
	} {
		dir := filepath.Join(spec.root, spec.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"),
			[]byte(`{"id":"`+spec.id+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小张", State: app.BotRunning, Workspace: ws,
		Caps: &app.Capabilities{Plugins: []string{"agent-loop", "proj-plugin", "priv-plugin"}},
	}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	openPluginListPage(t, tt)

	for _, want := range []string{"等级·项目", "等级·机器人", "等级·内置", "全局默认（所有机器人）：开"} {
		if !tt.HasText(want) {
			t.Fatalf("缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	// 等级筛选:只看项目层,机器人层行消失;切回全部恢复。
	if err := tt.Click("项目 1"); err != nil {
		t.Fatalf("点项目筛选失败: %v\n文本: %v", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("#proj-plugin") || tt.HasText("#priv-plugin") {
		t.Fatalf("项目筛选后应只剩项目层行\n文本: %v", tt.Texts())
	}
	if err := tt.Click("全部等级 3"); err != nil {
		// 桌面内置插件也会进表,全部计数不止 3;按前缀找按钮文本。
		clicked := false
		for _, text := range tt.Texts() {
			if len(text) > len("全部等级 ") && text[:len("全部等级 ")] == "全部等级 " {
				if err := tt.Click(text); err == nil {
					clicked = true
				}
				break
			}
		}
		if !clicked {
			t.Fatalf("点全部等级失败: %v\n文本: %v", err, tt.Texts())
		}
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("#priv-plugin") {
		t.Fatalf("切回全部后机器人层行应恢复\n文本: %v", tt.Texts())
	}

	// 覆盖三态:给第一个可覆盖行点「仅此机器人关」,落盘且全局不变。
	clickPluginList(t, tt, "仅此机器人关")
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	off := 0
	for _, id := range []string{"agent-loop", "proj-plugin", "priv-plugin"} {
		if a.BotPluginOverride(1, id) == app.OverrideOff {
			off++
		}
		if !a.PluginEnabled(id) {
			t.Fatalf("覆盖不应改全局默认: %s", id)
		}
	}
	if off != 1 {
		t.Fatalf("应恰好一个插件被设为仅此机器人关,实际 %d", off)
	}
	if !tt.HasText("此机器人已关") {
		t.Fatalf("应出现此机器人已关徽标\n文本: %v", tt.Texts())
	}
	shot(t, tt, "plugin-list-levels.png")

	// 窄窗:筛选胶囊与行头标签换行不挤叠,关键文本仍在。
	narrow := hostui.NewTester(u.Root(), 640, 820)
	narrow.Frame()
	for _, want := range []string{"等级·项目", "全部等级", "全局默认（所有机器人）"} {
		found := false
		for _, text := range narrow.Texts() {
			if len(text) >= len(want) && text[:len(want)] == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("窄窗缺少 %q\n文本: %v", want, narrow.Texts())
		}
	}
	shot(t, narrow, "plugin-list-levels-narrow.png")
}

// TestPluginListNoBotOverrideHint 守住无当前机器人时健康区明示空态,
// 且不画覆盖三态胶囊。
func TestPluginListNoBotOverrideHint(t *testing.T) {
	a := baseApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 980, 720)
	tt.Frame()
	openPluginListPage(t, tt)
	if !tt.HasText("运行健康") || !tt.HasText("当前对话还没有绑定机器人：选一个机器人并启动它，这里显示其 agent 进程的插件运行状态。") {
		t.Fatalf("无机器人时健康区应明示空态\n文本: %v", tt.Texts())
	}
	if tt.HasText("仅此机器人关") {
		t.Fatal("无机器人时不应画覆盖三态胶囊")
	}
}
