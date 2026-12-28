package ui_test

// 输入区去重后:上下文只在框内右下出现一处,框下整行用量与
// 缓存行已整删(缓存命中看汇报用量行);host.usage.get 数据面
// 仍保留给插件,由 plugins 包测试守。

import (
	"strings"
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestComposerContextOnlyInside 守住上下文唯一展示处:框内右下
// 与 Enter 发送同行,界面上没有第二处上下文/缓存行。
func TestComposerContextOnlyInside(t *testing.T) {
	a := baseApp(t)
	a.Prefs.EnterToSend = true
	a.Prefs.Providers = []app.Provider{{
		Models: []app.ModelSpec{{ID: "deepseek-chat", ContextWindow: 8192}},
	}}
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 100, OutputTokens: 20, CacheRead: 60,
		ContextUsed: 120, ContextWindow: 8192, Model: "deepseek-chat",
	}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()

	ctxCount := 0
	for _, s := range tt.Texts() {
		if strings.Contains(s, "上下文") {
			ctxCount++
			if !strings.Contains(s, "上下文 1%") || !strings.Contains(s, "Enter 发送") {
				t.Fatalf("上下文应只在框内右下与发送提示同行: %q", s)
			}
		}
		if strings.Contains(s, "缓存命中") || strings.Contains(s, "本轮累计") {
			t.Fatalf("框下整行用量应已删除,仍有 %q", s)
		}
	}
	if ctxCount != 1 {
		t.Fatalf("上下文只应出现一次,实际 %d: %v", ctxCount, tt.Texts())
	}
	shot(t, tt, "composer-context-inside.png")
}

// TestComposerContextLargeWindow 守住 1M 上下文的显示:agent 没拿到
// 模型元数据时会报保守的 8192,框内百分比应以设置里的 1,000,000 为准。
func TestComposerContextLargeWindow(t *testing.T) {
	a := baseApp(t)
	a.Prefs.EnterToSend = true
	const model = "tokenrouter/deepseek/deepseek-v4.1-flash-1017-free"
	a.Prefs.Providers = []app.Provider{{
		Models: []app.ModelSpec{{ID: model, ContextWindow: 1000000}},
	}}
	a.Sessions[0].Usage = &app.Usage{
		InputTokens: 16384, OutputTokens: 128, ContextUsed: 16384,
		ContextWindow: 8192, Model: model,
	}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	if !tt.HasText("上下文 1%") {
		t.Fatalf("框内上下文应按 1M 上限显示 1%%: %v", tt.Texts())
	}
	for _, s := range tt.Texts() {
		if strings.Contains(s, "上下文 100%") || strings.Contains(s, "上下文 200%") {
			t.Fatalf("不应再按 8k 显示成满格: %q", s)
		}
	}
}
