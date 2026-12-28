package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestGUIBindings 是 retained 界面的回归:顶栏页签、胶囊单选/开关、
// 步骤条阶段状态与日志展开都靠 signal 绑定刷新,漏绑会在这里以
// 「点了没反应/文本不更新」暴露。
func TestGUIBindings(t *testing.T) {
	g := newGUIState()
	g.customControls = true // 预览 Windows 三键,无窗口点击应无害
	tt := ui.NewTester(g.view, 1100, 780)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("运行流水线") || !tt.HasText("桌面五件套") || !tt.HasText("Ada Pack") {
		t.Fatalf("流水线页应有顶栏/运行按钮与目标胶囊: %v", tt.Texts())
	}
	for _, label := range []string{"拉取", "更新", "版本", "编译", "打包", "待运行"} {
		if !tt.HasText(label) {
			t.Fatalf("步骤条应有 %q: %v", label, tt.Texts())
		}
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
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
	// 阶段/日志/状态经 post 写 signal 后界面应跟随;日志默认
	// 一行预览,点开才见全文。
	g.onStage(StageEvent{ID: StageCompile, State: StageRunning})
	g.appendLog("编译日志行")
	tt.Frame()
	if !tt.HasText("编译中…") || !tt.HasText("运行中") {
		t.Fatalf("状态与步骤条应刷新: %v", tt.Texts())
	}
	if err := tt.Click("日志"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !g.logOpen.Peek() || !tt.HasText("编译日志行") {
		t.Fatalf("日志点开应见全文: %v", tt.Texts())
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
	// 窄窗顶栏页签仍可点回流水线。
	tt.Resize(480, 720)
	tt.Frame()
	if err := tt.Click("流水线"); err != nil {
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

// TestStageProgress 守总进度口径:完成整步、运行半步、失败停步首。
func TestStageProgress(t *testing.T) {
	mk := func(states ...StageState) map[StageID]StageEvent {
		m := map[StageID]StageEvent{}
		for i, id := range stageOrder {
			m[id] = StageEvent{ID: id, State: states[i]}
		}
		return m
	}
	cases := []struct {
		states []StageState
		want   float32
	}{
		{[]StageState{StagePending, StagePending, StagePending, StagePending, StagePending}, 0},
		{[]StageState{StageOK, StageOK, StageOK, StageRunning, StagePending}, 0.7},
		{[]StageState{StageOK, StageSkipped, StageFailed, StagePending, StagePending}, 0.4},
		{[]StageState{StageOK, StageOK, StageOK, StageOK, StageOK}, 1},
	}
	for _, c := range cases {
		if got := stageProgress(mk(c.states...)); got != c.want {
			t.Errorf("stageProgress(%v) = %v, want %v", c.states, got, c.want)
		}
	}
}
