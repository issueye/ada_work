package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestComposerUsageStats 守住输入框下方的用量行:缓存命中率与上下文占比来自
// 会话最近的 Usage;没有用量时整行不出现,不显示假的 0%。
func TestComposerUsageStats(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 100, OutputTokens: 20, CacheRead: 60,
		ContextUsed: 120, ContextWindow: 8192, Model: "deepseek-chat",
	}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	for _, want := range []string{"缓存命中 60%", "上下文 1% (120/8.2k)"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("输入框下方缺少 %q", want)
		}
	}
	shot(t, tt, "composer-usage.png")

	// 没有用量:不显示这一行。
	a.Sessions[0].Usage = nil
	tt.Frame()
	for _, absent := range []string{"缓存命中", "上下文 "} {
		if _, ok := tt.Find(absent); ok {
			t.Fatalf("没有用量时不应显示 %q", absent)
		}
	}
}

// TestComposerUsageZeroCache 守住供应商没报缓存的场景:仍然显示 0% 命中,
// 让人能看出这一轮没有缓存收益,而不是把整段缓存信息藏起来。
func TestComposerUsageZeroCache(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Usage = &app.Usage{InputTokens: 100, OutputTokens: 20, ContextUsed: 120, ContextWindow: 4096}
	a.Sessions[0].Updated = time.Now()
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	if _, ok := tt.Find("缓存命中 0%"); !ok {
		t.Fatal("没报缓存时应显示 0% 命中")
	}
	if _, ok := tt.Find("上下文 2% (120/4.1k)"); !ok {
		t.Fatal("应显示上下文占比")
	}
}

// TestComposerUsagePrefersSettingsWindow 守住 1M 上下文的模型:agent 没拿到模型
// 元数据时会报保守的 8192,UI 应以设置里的 1,000,000 为准,并显示成 1M。
func TestComposerUsagePrefersSettingsWindow(t *testing.T) {
	a := baseApp(t)
	const model = "tokenrouter/deepseek/deepseek-v4.1-flash-1017-free"
	a.Prefs.Providers = []app.Provider{{
		Models: []app.ModelSpec{{ID: model, ContextWindow: 1000000}},
	}}
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 16384, OutputTokens: 128, ContextUsed: 16384,
		ContextWindow: 8192, Model: model,
	}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	for _, want := range []string{"缓存命中 0%", "上下文 1% (16k/1M)"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("输入框下方缺少 %q", want)
		}
	}
	if _, ok := tt.Find("上下文 100%"); ok {
		t.Fatal("不应再按 8k 显示成 100%")
	}
	shot(t, tt, "composer-usage-settings.png")
}
