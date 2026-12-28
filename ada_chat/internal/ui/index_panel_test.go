package ui_test

// 项目索引是内置 page.main 插件(index-panel):进程/模型/工作区/试搜
// 都经 host.indexPanel.* 读宿主快照。无头用例走真实装载与宿主服务,
// 只断言与具体机器状态无关的关键文案(进程未配置/未启动、模型未启用、
// 空工作区提示),宽/窄两档都截图供人工核对不挤叠。

import (
	"strings"
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/ui"
)

func TestIndexPanelPageRendersWideAndNarrow(t *testing.T) {
	a := baseApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1000, 800)
	tt.Frame()
	if !h.OpenPage("index-panel") {
		t.Fatal("项目索引应能占用 page.main")
	}
	tt.Frame()
	for _, want := range []string{
		"项目索引", "索引进程", "语义索引模型", "工作区索引", "试搜",
		"hybrid", "bm25", "vector",
		"机器人会话首次 search_code 时会自动打开当前工作区",
	} {
		waitUntil(t, tt, want)
	}
	// 进程状态随机器而异(未配置/未启动/运行中),只要求三者之一明示。
	joined := strings.Join(tt.Texts(), " ")
	if !strings.Contains(joined, "未配置") && !strings.Contains(joined, "未启动") &&
		!strings.Contains(joined, "运行中") && !strings.Contains(joined, "退避中") {
		t.Fatalf("索引进程状态应明示: %v", tt.Texts())
	}
	shot(t, tt, "index-panel.png")

	// 窄窗:同根换一个窄 Tester 重画,纵向堆叠,关键区块仍在。
	tt = hostui.NewTester(u.Root(), 640, 800)
	tt.Frame()
	for _, want := range []string{"项目索引", "索引进程", "语义索引模型", "工作区索引", "试搜"} {
		waitUntil(t, tt, want)
	}
	shot(t, tt, "index-panel-narrow.png")

	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("返回对话失败: %v", err)
	}
	tt.Frame()
	if h.PageOwner() != "" {
		t.Fatalf("返回后 page.main 应空闲，实际 %q", h.PageOwner())
	}
}
