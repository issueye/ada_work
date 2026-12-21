package ui_test

// PTY 控制台：从左侧插件面板打开后落在右侧抽屉，默认起始目录是当前会话
// 绑定机器人的有效工作区。真实 PTY 的输入/输出由 plugins.TestTerminal* 覆盖。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestPTYConsoleDrawerInWorkspace 守住抽屉入口、标题、工作区起始目录与运行态。
func TestPTYConsoleDrawerInWorkspace(t *testing.T) {
	ws := t.TempDir()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()

	openPluginTray(t, tt)
	if err := tt.Click("打开插件 PTY 控制台"); err != nil {
		t.Fatalf("从插件抽屉打开 PTY 控制台失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "起始目录")
	waitUntil(t, tt, "运行中")
	waitNoText(t, tt, "正在连接 PTY…")
	if !tt.HasText(ws) {
		t.Fatalf("PTY 控制台默认起始目录应是当前工作区 %q: %v", ws, tt.Texts())
	}
	if h.DrawerOwner() != "pty-console" {
		t.Fatalf("PTY 控制台应占用右侧抽屉，实际 %q", h.DrawerOwner())
	}
	shot(t, tt, "pty-console.png")

	// 关抽屉时宿主收掉 PTY；再点托盘应重新启动到同一个工作区。
	if err := tt.Click("关闭插件抽屉"); err != nil {
		t.Fatalf("关闭 PTY 抽屉失败: %v", err)
	}
	tt.Frame()
	if h.DrawerOwner() != "" {
		t.Fatalf("关闭后侧抽屉应空闲，实际 %q", h.DrawerOwner())
	}
	openPluginTray(t, tt)
	if err := tt.Click("打开插件 PTY 控制台"); err != nil {
		t.Fatalf("重新打开 PTY 控制台失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitUntil(t, tt, "运行中")
	if !tt.HasText(ws) {
		t.Fatalf("重开后应仍在当前工作区 %q: %v", ws, tt.Texts())
	}
	h.CloseDrawer()
}

// TestPTYConsoleRunsCommand 守住界面输入走 host.terminal.write 并回显到控制台。
// 用 echo 是最小可移植命令；输出去 ANSI 后应能看到标记。
func TestPTYConsoleRunsCommand(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "marker.txt"), []byte("pty-console-marker-2068\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	openPluginTray(t, tt)
	if err := tt.Click("打开插件 PTY 控制台"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitUntil(t, tt, "运行中")

	var input mui.AccessInfo
	for _, a := range tt.AccessAll() {
		if a.Role == mui.RoleTextField && strings.Contains(a.Placeholder, "输入命令") {
			input = a
			break
		}
	}
	if input.Bounds.W == 0 {
		t.Fatalf("找不到控制台命令输入框: %+v", tt.AccessAll())
	}
	tt.ClickAt(input.Bounds.X+input.Bounds.W/2, input.Bounds.Y+input.Bounds.H/2)
	tt.Type("type marker.txt")
	tt.Key(0, mui.KeyEnter)
	tt.Frame()
	waitUntil(t, tt, "pty-console-marker-2068")
	shot(t, tt, "pty-console-output.png")
	h.CloseDrawer()
}

// TestPTYConsoleFollowsSessionWorkspace 守住「默认 CD 到工作区」在切换会话时
// 也成立：控制台换到新会话绑定机器人的工作区，旧工作区路径不再显示。
func TestPTYConsoleFollowsSessionWorkspace(t *testing.T) {
	ws1, ws2 := t.TempDir(), t.TempDir()
	a := baseApp(t)
	a.Bots = []*app.Bot{
		{ID: 1, Name: "小甲", Workspace: ws1},
		{ID: 2, Name: "小乙", Workspace: ws2},
	}
	a.Sessions = []*app.Session{
		{ID: 1, Title: "第一台", BotID: 1},
		{ID: 2, Title: "第二台", BotID: 2},
	}
	a.ActiveID = 1
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	openPluginTray(t, tt)
	if err := tt.Click("打开插件 PTY 控制台"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitUntil(t, tt, ws1)
	waitUntil(t, tt, "运行中")

	a.ActiveID = 2
	tt.Frame()
	waitNoText(t, tt, ws1)
	if !tt.HasText(ws2) {
		t.Fatalf("切换会话后控制台应显示新工作区 %q: %v", ws2, tt.Texts())
	}
	if !tt.HasText("运行中") {
		t.Fatalf("切换会话后新工作区的控制台应在运行: %v", tt.Texts())
	}
	h.CloseDrawer()
}

// waitUntil 等插件事件循环把后台 PTY 输出推回视图并完成重渲染。
func waitUntil(t *testing.T, tt *mui.Tester, want string) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(strings.Join(tt.Texts(), " "), want) {
			return
		}
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待控制台输出 %q 超时: %v", want, tt.Texts())
}
