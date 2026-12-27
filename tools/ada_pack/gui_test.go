package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestGUIBeta16Bindings 是 mygo v1.0.0-beta.16 retained 改写的回归:
// 切页、胶囊单选/开关、阶段状态与日志都靠 signal 绑定刷新,
// 漏绑会在这里以「点了没反应/文本不更新」暴露。
func TestGUIBeta16Bindings(t *testing.T) {
	g := newGUIState()
	tt := ui.NewTester(g.view, 980, 720)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("运行流水线") || !tt.HasText("桌面五件套") {
		t.Fatalf("流水线页应有运行按钮与目标胶囊: %v", tt.Texts())
	}
	if err := tt.Click("Windows ARM"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if g.platform.Peek() != "windows/arm64" {
		t.Fatalf("平台胶囊应切到 windows/arm64,实际 %s", g.platform.Peek())
	}
	if err := tt.Click("Relay"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !g.relay.Peek() {
		t.Fatal("Relay 开关应打开")
	}
	// 阶段/日志/状态经 post 写 signal 后界面应跟随。
	g.onStage(StageEvent{ID: StageCompile, State: StageRunning})
	g.appendLog("编译日志行")
	tt.Frame()
	if !tt.HasText("编译中…") || !tt.HasText("编译日志行") {
		t.Fatalf("状态与日志应刷新: %v", tt.Texts())
	}
	if err := tt.Click("产物"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if g.nav.Peek() != "artifacts" || !tt.HasText("已有五件核对") {
		t.Fatalf("应切到产物页: nav=%s texts=%v", g.nav.Peek(), tt.Texts())
	}
	if err := tt.Click("关于"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("关于 Ada Pack") {
		t.Fatalf("应切到关于页: %v", tt.Texts())
	}
	// 窄窗侧栏收窄后短标签仍可点回流水线。
	tt.Resize(480, 720)
	tt.Frame()
	if err := tt.Click("流水"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if g.nav.Peek() != "pipeline" {
		t.Fatalf("窄窗应能切回流水线,实际 %s", g.nav.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("有 signal 在绑定外被读一次: %v", u)
	}
}
