package ui_test

// 用量行由内置 UI 插件(chat-usage)渲染:宿主只提供 host.usage.get,
// 缓存比、上下文比和点击后的 Popover 都在插件里。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestComposerUsagePlugin 守住输入框下方的用量行:缓存命中率和上下文占比
// 来自会话 Usage;上下文上限优先用供应商设置。
func TestComposerUsagePlugin(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Providers = []app.Provider{{
		Models: []app.ModelSpec{{ID: "deepseek-chat", ContextWindow: 8192}},
	}}
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 100, OutputTokens: 20, CacheRead: 60,
		LastInputTokens: 40, LastCacheRead: 10,
		ContextUsed: 120, ContextWindow: 8192, Model: "deepseek-chat",
	}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	waitText(t, tt, "本轮累计缓存命中 60%")
	waitText(t, tt, "上下文 1% (120/8.2K)")

	// 点用量行打开原生 Popover:面板里应该能看到上下文明细。
	if err := tt.Click("本轮累计缓存命中 60%"); err != nil {
		t.Fatalf("点用量行失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"上下文已用 1%", "缓存读取", "本轮输入", "剩余上下文", "最近一次调用命中"} {
		waitText(t, tt, want)
	}
	waitText(t, tt, "25% (~10/~40)")
	shot(t, tt, "composer-usage-plugin.png")

	// Esc 关闭弹层,用量行仍在。
	tt.Key(0, mui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitNoText(t, tt, "上下文已用 1%")
	if _, ok := tt.Find("本轮累计缓存命中 60%"); !ok {
		t.Fatal("关闭弹层后用量行应保留")
	}
}

// TestComposerUsageLargeWindow 守住 1M 上下文的显示:agent 没拿到模型
// 元数据时会报保守的 8192,插件应以设置里的 1,000,000 为准。
func TestComposerUsageLargeWindow(t *testing.T) {
	a := baseApp(t)
	const model = "tokenrouter/deepseek/deepseek-v4.1-flash-1017-free"
	a.Prefs.Providers = []app.Provider{{
		Models: []app.ModelSpec{{ID: model, ContextWindow: 1000000}},
	}}
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 16384, OutputTokens: 128, ContextUsed: 16384,
		ContextWindow: 8192, Model: model,
	}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	waitText(t, tt, "上下文 2% (16K/1M)")
	if _, ok := tt.Find("上下文 100%"); ok {
		t.Fatal("不应再按 8k 显示成 100%")
	}
}

// TestComposerUsageHidden 守住没有用量时不显示用量行。
func TestComposerUsageHidden(t *testing.T) {
	a := baseApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	for _, absent := range []string{"本轮累计缓存命中", "上下文 "} {
		if _, ok := tt.Find(absent); ok {
			t.Fatalf("没有用量时不应显示 %q", absent)
		}
	}
}

// TestComposerUsageUpdatesLive 守住生成过程中的实时刷新:会话用量变化后,
// 输入框下方的用量行跟着变,不用等这一轮结束。
func TestComposerUsageUpdatesLive(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Providers = []app.Provider{{
		Models: []app.ModelSpec{{ID: "m1", ContextWindow: 100000}},
	}}
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 100, OutputTokens: 20, CacheRead: 60, LastInputTokens: 100, LastCacheRead: 60,
		ContextUsed: 120, ContextWindow: 100000, Model: "m1",
	}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	waitText(t, tt, "本轮累计缓存命中 60%")

	// 模拟生成过程里的一次模型调用:累计输入/缓存与上下文占用都变了。
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 200, OutputTokens: 40, CacheRead: 180, LastInputTokens: 100, LastCacheRead: 90,
		ContextUsed: 40000, ContextWindow: 100000, Model: "m1",
	}
	waitText(t, tt, "本轮累计缓存命中 90%")
	waitText(t, tt, "上下文 40% (40K/100K)")
}

// TestComposerUsageLatestHiddenWithoutField 守住旧 agent 兼容：没有最近一次调用
// 的原始数字时，明细里不显示会误导成「0%」的最近一次命中行。
func TestComposerUsageLatestHiddenWithoutField(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 100, OutputTokens: 20, CacheRead: 60,
		ContextUsed: 120, ContextWindow: 8192, Model: "m1",
	}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	waitText(t, tt, "本轮累计缓存命中 60%")
	if err := tt.Click("本轮累计缓存命中 60%"); err != nil {
		t.Fatalf("点用量行失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "本轮累计缓存命中")
	if tt.HasText("最近一次调用命中") {
		t.Fatal("旧 agent 没报最近一次原始数字时不应显示会误导成 0% 的行")
	}
}

// TestComposerUsageCacheDropWarning 守住单次命中骤降明示:大上下文只命中
// 一小段时用量行直接标「缓存骤降」,不被本轮累计摊平藏起来。
func TestComposerUsageCacheDropWarning(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 1000000, OutputTokens: 2000, CacheRead: 900000,
		LastInputTokens: 505025, LastCacheRead: 6144,
		ContextUsed: 505752, ContextWindow: 1000000, Model: "deepseek-v4.1-flash-eco",
	}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	waitText(t, tt, "· 最近一次仅 1%(缓存骤降)")
}
