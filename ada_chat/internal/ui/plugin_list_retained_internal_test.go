package ui

// 批 D 真保留式试点守卫:插件列表页视图只建一次、快照等值跳过、
// 筛选只重建受影响行;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"strconv"
	"testing"
	"time"

	mui "ada_chat/internal/mui"

	"ada_chat/internal/app"
)

func retainedPluginListUI(t testing.TB) (*UI, *mui.Tester) {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(app.SetStatePath(dir + "/state.json"))
	t.Cleanup(app.SetConfigPath(dir + "/config.json"))
	a := &app.App{
		ActiveID: 1,
		Bots:     []*app.Bot{{ID: 1, Name: "小张", State: app.BotRunning}},
		Sessions: []*app.Session{{ID: 1, BotID: 1, Title: "会话", Updated: time.Now()}},
	}
	a.Prefs.HomeRoot = t.TempDir()
	a.Bots[0].Caps = &app.Capabilities{
		Plugins: []string{"agent-loop", "fs-local", "git-helper", "todo-panel", "memory-helper"},
		PluginDetails: []app.CapPlugin{
			{ID: "agent-loop", Name: "Agent 循环", Description: "驱动机器人一轮一轮思考与调用工具"},
			{ID: "todo-panel", Name: "任务面板", Description: "在对话旁展示任务清单"},
		},
	}
	u := New(a)
	u.openPluginList()
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	return u, tt
}

func TestPluginListRetainedBuildsOnce(t *testing.T) {
	u, tt := retainedPluginListUI(t)
	br := u.pluginListRetained
	if br == nil {
		t.Fatal("桥未创建")
	}
	if !tt.HasText("插件列表") || !tt.HasText("运行健康") {
		t.Fatalf("保留式页未画出页头/健康区\n文本: %v", tt.Texts())
	}
	builds, rows := br.builds, br.rowBuilds
	if builds != 1 {
		t.Fatalf("视图函数应只运行一次,实际 %d", builds)
	}
	if rows == 0 {
		t.Fatal("行函数未运行")
	}
	// 连跑多帧(mui 每帧仍描述整窗):快照等值跳过,子树零重跑。
	skips := br.pushSkips
	for i := 0; i < 10; i++ {
		tt.Frame()
	}
	if br.builds != builds || br.rowBuilds != rows {
		t.Fatalf("等值帧重跑了 retained 子树: builds %d->%d rows %d->%d",
			builds, br.builds, rows, br.rowBuilds)
	}
	if br.pushSkips <= skips {
		t.Fatalf("等值快照未跳过: pushSkips %d->%d pushes=%d", skips, br.pushSkips, br.pushes)
	}
	t.Logf("量化: builds=%d rowBuilds=%d pushes=%d pushSkips=%d(10 等值帧后)",
		br.builds, br.rowBuilds, br.pushes, br.pushSkips)
	shotInternal(t, tt, "plugin-list-retained-wide.png")

	// 筛选交互:点「内置」胶囊只剩内置行,行重建数远小于整表。
	snap := br.snap.Peek()
	label := "内置 " + strconv.Itoa(snap.FilterCounts[levelFilterBuiltin])
	if err := tt.Click(label); err != nil {
		t.Fatalf("点筛选胶囊 %q 失败: %v\n文本: %v", label, err, tt.Texts())
	}
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if u.pluginLevelFilter != levelFilterBuiltin {
		t.Fatalf("筛选未写回宿主状态: %v", u.pluginLevelFilter)
	}
	if br.builds != 1 {
		t.Fatalf("筛选后视图函数重跑: builds=%d", br.builds)
	}
	t.Logf("筛选后: rowBuilds %d->%d pushes=%d", rows, br.rowBuilds, br.pushes)
	shotInternal(t, tt, "plugin-list-retained-filtered.png")

	// 窄窗:胶囊/行头换行不挤叠(截图人工核对,几何断言守标题可见)。
	tt.Resize(620, 720)
	tt.Frame()
	if !tt.HasText("插件列表") {
		t.Fatalf("窄窗页头不可见\n文本: %v", tt.Texts())
	}
	shotInternal(t, tt, "plugin-list-retained-narrow.png")

	// 深色:令牌信号下发,元素不重建。
	u.App.Prefs.Theme = "dark"
	tt.Resize(1180, 820)
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if br.builds != 1 {
		t.Fatalf("切深色重建了视图: builds=%d", br.builds)
	}
	if !br.tk.Peek().Dark {
		t.Fatal("深色令牌未下发到桥")
	}
	shotInternal(t, tt, "plugin-list-retained-dark.png")
}

// BenchmarkPluginListFrame 量整窗一帧成本(插件列表页打开、无变化):
// mui 仍描述整窗,retained 页只做快照折算+等值比较。基线对比见
// docs/mygo-retained-rewrite-recipe.md 量化节。
func BenchmarkPluginListFrame(b *testing.B) {
	_, tt := retainedPluginListUI(b)
	b.ReportAllocs()
	for b.Loop() {
		tt.Frame()
	}
}
