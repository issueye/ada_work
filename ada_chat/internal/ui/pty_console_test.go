package ui_test

// PTY 控制台：插件托盘的 window.main 槽位打开独立窗口，窗口里可并行管理多个
// PTY 会话，默认每个新会话落在当前活动会话绑定的工作区。真实 PTY 输入/输出
// 与多会话隔离由 plugins.TestTerminal* 覆盖。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func newPTYWindowTester(t *testing.T, a *app.App, h *plugins.Host, cwd string) *mui.Tester {
	t.Helper()
	v := ui.NewPluginWindow(a, "pty-console")
	v.SetPlugins(h)
	h.Publish(a)
	tt := mui.NewTester(v.Root, 1060, 720)
	tt.Frame()
	// 和真实 openPluginWindow 同一顺序：窗口先画了首帧，再在登记后发 open。
	// setup 可能在插件装载时（快照仍为空）已跑过，这次事件必须能刷新并建首会话。
	_ = h.Open("pty-console")
	tt.Frame()
	if cwd != "" {
		if _, err := h.TerminalOpenAt(cwd); err != nil {
			t.Fatalf("显式 cwd 打开本地会话失败: %v", err)
		}
		tt.Frame()
	}
	return tt
}

func closePTYSessions(h *plugins.Host) {
	for _, s := range h.TerminalSessions() {
		_ = h.TerminalClose(s.ID)
	}
}

// TestPTYConsoleWindowSlotInWorkspace 守住：插件托盘进入 window.main 的独立
// 窗口（不占 drawer），打开到当前会话工作区，组件为独立窗口视图。
func TestPTYConsoleWindowSlotInWorkspace(t *testing.T) {
	ws := t.TempDir()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	t.Cleanup(func() { closePTYSessions(h) })
	u := ui.New(a)
	u.SetPlugins(h)
	opened := ""
	u.SetOpenPluginWindow(func(id string) bool { opened = id; return true })
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()

	openPluginTray(t, tt)
	if err := tt.Click("打开插件 PTY 控制台"); err != nil {
		t.Fatalf("从插件抽屉打开 PTY 控制台失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if opened != "pty-console" {
		t.Fatalf("window.main 的插件托盘入口应请求独立窗口，实际 opened=%q", opened)
	}
	if h.DrawerOwner() != "" || h.PageOwner() != "" {
		t.Fatalf("PTY 控制台不应再占用主窗口抽屉/整页: drawer=%q page=%q", h.DrawerOwner(), h.PageOwner())
	}

	wt := newPTYWindowTester(t, a, h, ws)
	waitUntil(t, wt, "起始目录")
	waitUntil(t, wt, "运行中")
	waitNoText(t, wt, "正在连接 PTY…")
	if !wt.HasText(ws) {
		t.Fatalf("PTY 控制台默认起始目录应是当前工作区 %q: %v", ws, wt.Texts())
	}
	if !wt.HasText("1 个会话") {
		t.Fatalf("独立窗口应显示会话计数与标签: %v", wt.Texts())
	}
	shot(t, wt, "pty-console.png")
}

// TestPTYConsoleMultipleSessions 守住“多会话”的用户面：窗口里新建第二个
// 会话（切到另一活动会话后新建时，默认 cwd 跟随新会话的机器人工作区），
// 两个会话同时存活，关闭当前标签不影响另一个。
func TestPTYConsoleMultipleSessions(t *testing.T) {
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
	t.Cleanup(func() { closePTYSessions(h) })
	tt := newPTYWindowTester(t, a, h, ws1)
	waitUntil(t, tt, "运行中")
	waitUntil(t, tt, ws1)

	// 新会话未显式指定 cwd 时必须取当前活动会话的机器人工作区。
	a.ActiveID = 2
	tt.Frame()
	if _, err := h.TerminalOpenAt(ws2); err != nil {
		t.Fatalf("显式 cwd 打开第二个会话失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	waitUntil(t, tt, "2 个会话")
	waitUntil(t, tt, ws2)
	sessions := h.TerminalSessions()
	if len(sessions) != 2 || !sessions[0].Running || !sessions[1].Running {
		t.Fatalf("新建会话后应有两个同时运行的 PTY: %+v", sessions)
	}
	if sessions[0].Cwd != ws1 || sessions[1].Cwd != ws2 {
		t.Fatalf("两个会话应各自在新建时的工作区: %+v", sessions)
	}
	// 点左侧会话 #1 的卡片切回第一个标签，再验证它的输出直接进入该标签。
	clickAccessContaining(t, tt, "终端 #1")
	tt.Frame()
	if err := h.TerminalWrite(sessions[0].ID, "echo __PTY_MULTI_FIRST__\r"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "__PTY_MULTI_FIRST__")
	shot(t, tt, "pty-console-sessions.png")

	// 当前标签切到了 #1；关闭它只应结束 #1，#2 仍运行并在窗口里保留。
	if err := tt.Click("关闭终端"); err != nil {
		t.Fatalf("点击关闭终端失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if got := h.TerminalSessions(); len(got) != 1 || got[0].ID != sessions[1].ID || !got[0].Running {
		t.Fatalf("关闭当前会话不应结束其它会话: %+v", got)
	}
	waitUntil(t, tt, "1 个会话")
}

func clickAccessContaining(t *testing.T, tt *mui.Tester, want string) {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Name, want) {
			tt.ClickAt(a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2)
			return
		}
	}
	t.Fatalf("找不到名称含 %q 的可访问元素: %+v", want, tt.AccessAll())
}

// TestPTYConsoleRunsCommand 守住界面输入走 host.pty.write 并回显到当前标签。
func TestPTYConsoleRunsCommand(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "marker.txt"), []byte("pty-console-marker-2068\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	t.Cleanup(func() { closePTYSessions(h) })
	tt := newPTYWindowTester(t, a, h, ws)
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
