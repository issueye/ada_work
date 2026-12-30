package ui_test

// 进程管理是内置 page.main 插件：只展示 ada_chat 进程钩子给它的受管进程，
// 不扫系统进程表；结束操作走 host.processes.stop，并由行内武装确认二次确认(批2)。

import (
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func TestProcessManagerListsManagedProcessesAndStops(t *testing.T) {
	a := baseApp(t)
	h := todoHost(t, a)
	stopped := ""
	rows := []plugins.ProcessInfo{
		{ID: "self", Kind: "self", Name: "ada_chat 桌面宿主", PID: 100, State: "运行中", Detail: "主进程 · 窗口与插件宿主"},
		{ID: "agent:key-1", Kind: "agent", Name: "Agent 工作区进程 · demo", PID: 200, State: "运行中", Workspace: "E:/demo", Detail: "2 个机器人", Stoppable: true},
		{ID: "pty-worker", Kind: "pty-worker", Name: "PTY 服务进程 · ada_pty", PID: 300, State: "运行中", Detail: "独立进程 · stdin/stdout control-rpc · host.pty.*"},
		{ID: "pty:3", Kind: "pty-shell", Name: "PTY 终端 #3", PID: 400, State: "运行中", Workspace: "E:/demo", Detail: "powershell.exe"},
	}
	h.SetProcessHooks(func() []plugins.ProcessInfo { return rows },
		func(id string) error { stopped = id; return nil })

	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1000, 800)
	tt.Frame()
	if !h.OpenPage("process-manager") {
		t.Fatal("进程管理应能占用 page.main")
	}
	tt.Frame()
	for _, want := range []string{"进程管理", "ada_chat 管理的所有进程", "ada_chat 桌面宿主",
		"Agent 工作区进程 · demo", "PTY 服务进程 · ada_pty", "PTY 终端 #3", "host.pty.*", "4 个进程"} {
		waitUntil(t, tt, want)
	}
	if !tt.HasText("结束此进程") {
		t.Fatal("可管理的受管进程应提供结束按钮")
	}
	if err := tt.Click("结束此进程"); err != nil {
		t.Fatalf("点结束此进程失败: %v", err)
	}
	tt.Frame()
	waitText(t, tt, "确认结束")
	if err := tt.Click("确认结束"); err != nil {
		t.Fatalf("确认结束进程失败: %v", err)
	}
	tt.Frame()
	if stopped != "agent:key-1" {
		t.Fatalf("确认后应调用 host.processes.stop 且传入该行 id，实际 %q", stopped)
	}
	shot(t, tt, "process-manager.png")
	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("返回对话失败: %v", err)
	}
	tt.Frame()
	if h.PageOwner() != "" {
		t.Fatalf("返回后 page.main 应空闲，实际 %q", h.PageOwner())
	}
}
