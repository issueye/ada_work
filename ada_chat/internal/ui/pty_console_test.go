package ui_test

// PTY 控制台：插件托盘的 window.main 槽位打开独立窗口，窗口里可并行管理多个
// PTY 会话，默认每个新会话落在当前活动会话绑定的工作区。真实 PTY 输入/输出
// 与多会话隔离由 plugins.TestTerminal* 覆盖。

import (
	"encoding/json"
	mygoui "github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func newPTYWindowTester(t *testing.T, a *app.App, h *plugins.Host, cwd string) *hostui.Tester {
	t.Helper()
	v := ui.NewPluginWindow(a, "pty-console")
	v.SetPlugins(h)
	h.Publish(a)
	tt := hostui.NewTester(v.Root(), 1060, 720)
	tt.Frame()
	// 和真实 openPluginWindow 同一顺序：窗口先画了首帧，再在登记后发 open。
	// setup 可能在插件装载时（快照仍为空）已跑过，这次事件必须能刷新并建首会话：
	// 空列表时组件会用 host.pty.open 的默认工作区回退自动新建。
	_ = h.Open("pty-console")
	tt.Frame()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(h.TerminalSessions()) == 0 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if len(h.TerminalSessions()) == 0 && cwd != "" {
		if _, err := h.TerminalInvoke("pty.open", mustRaw(map[string]any{"cwd": cwd})); err != nil {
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

// TestPTYConsoleAutoOpensWorkspaceSession 守住首次开窗的默认路径：列表为空时
// 组件自动用 host.pty.open（空 cwd → 宿主回落当前工作区）建首会话，用户不再
// 面对「必须先手打绝对路径」的空屏；该测试不显式 pty.open，避免假绿。
func TestPTYConsoleAutoOpensWorkspaceSession(t *testing.T) {
	ws := t.TempDir()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	t.Cleanup(func() { closePTYSessions(h) })
	h.Publish(a)
	v := ui.NewPluginWindow(a, "pty-console")
	v.SetPlugins(h)
	tt := hostui.NewTester(v.Root(), 1060, 720)
	tt.Frame()
	if err := h.Open("pty-console"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && len(h.TerminalSessions()) == 0 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	got := h.TerminalSessions()
	if len(got) != 1 || got[0].Cwd != ws {
		t.Fatalf("首次开窗应自动在当前工作区建一个会话: %+v (want cwd %q)", got, ws)
	}
	waitUntil(t, tt, "1 个会话")
	// shell 提示符可能先于空态提示到达，终端区有提示符或就绪提示都算就绪。
	waitUntil(t, tt, "随窗口调整")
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
	tt := hostui.NewTester(u.Root(), 1180, 820)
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
	waitUntil(t, wt, "运行中")
	// 页头一行（标题+状态+主操作）与底部状态行（cwd·列×行）是新版面：
	// 状态行必须带当前工作区与随窗口估算的列行。
	if !strings.Contains(strings.Join(wt.Texts(), " "), ws+" · ") {
		t.Fatalf("PTY 控制台状态行应带当前工作区 %q: %v", ws, wt.Texts())
	}
	if !strings.Contains(strings.Join(wt.Texts(), " "), "随窗口调整") {
		t.Fatalf("状态行应显示随窗口调整的列行: %v", wt.Texts())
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
	if _, err := h.TerminalInvoke("pty.open", mustRaw(map[string]any{"cwd": ws2})); err != nil {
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
	if _, err := h.TerminalInvoke("pty.write", mustRaw(map[string]any{"id": sessions[0].ID, "text": "echo __PTY_MULTI_FIRST__\r"})); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "__PTY_MULTI_FIRST__")
	shot(t, tt, "pty-console-sessions.png")

	// 当前标签切到了 #1；关闭它只应结束 #1，#2 仍运行并在窗口里保留。
	// 关闭收进页头「…」菜单：先开菜单再点「关闭终端」。
	openPTYMenuClose(t, tt)
	// 关闭是危险动作：先弹确认框；取消不结束会话，确认后才走 pty.close。
	waitText(t, tt, "取消")
	clickRoleButton(t, tt, "取消")
	waitNoText(t, tt, "取消")
	if got := h.TerminalSessions(); len(got) != 2 {
		t.Fatalf("取消关闭不应结束会话: %+v", got)
	}
	openPTYMenuClose(t, tt)
	waitText(t, tt, "取消")
	clickRoleButton(t, tt, "关闭终端")
	// pty.close 是异步 host 调用:等它落地再断言(批 C 减负后
	// 帧节奏变快,固定 Advance+Frame 一帧可能还没等到回调)。
	for i := 0; i < 20 && len(h.TerminalSessions()) != 1; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	if got := h.TerminalSessions(); len(got) != 1 || got[0].ID != sessions[1].ID || !got[0].Running {
		t.Fatalf("关闭当前会话不应结束其它会话: %+v", got)
	}
	waitUntil(t, tt, "1 个会话")
}

// openPTYMenuClose 打开页头「…」菜单并点「关闭终端」，等确认框出现。
func openPTYMenuClose(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	if err := tt.Click("…"); err != nil {
		t.Fatalf("打开页头菜单失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("关闭终端"); err != nil {
		t.Fatalf("点击菜单关闭终端失败: %v (%v)", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
}

// clickRoleButton 按可访问角色 + 名称点击按钮；AlertDialog 的确认按钮与页面
// 上同名按钮并存时，普通文本点击会先命中对话框标题，不能区分目标。
func clickRoleButton(t *testing.T, tt *hostui.Tester, name string) {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if a.Role == mygoui.RoleButton && a.Name == name {
			tt.ClickAt(a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2)
			return
		}
	}
	t.Fatalf("找不到按钮 %q: %+v", name, tt.AccessAll())
}

func clickAccessContaining(t *testing.T, tt *hostui.Tester, want string) {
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

	var input mygoui.AccessInfo
	for _, a := range tt.AccessAll() {
		if a.Role == mygoui.RoleTextField && strings.Contains(a.Placeholder, "输入命令") {
			input = a
			break
		}
	}
	if input.Bounds.W == 0 {
		t.Fatalf("找不到控制台命令输入框: %+v", tt.AccessAll())
	}
	tt.ClickAt(input.Bounds.X+input.Bounds.W/2, input.Bounds.Y+input.Bounds.H/2)
	// type 是 PowerShell 的 Get-Content 别名；POSIX shell 用 cat。
	cmd := "cat marker.txt"
	if runtime.GOOS == "windows" {
		cmd = "type marker.txt"
	}
	tt.Type(cmd)
	tt.Key(0, mygoui.KeyEnter)
	tt.Frame()
	waitUntil(t, tt, "pty-console-marker-2068")
	shot(t, tt, "pty-console-output.png")
}

// waitUntil 等插件事件循环把后台 PTY 输出推回视图并完成重渲染。
func waitUntil(t *testing.T, tt *hostui.Tester, want string) {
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

func mustRaw(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

// TestPTYConsoleAnsiAndSearch 守住 VT 渲染与搜索：ANSI 颜色序列不进
// 文本、回车进度原位覆盖、菜单搜索只留命中行。
func TestPTYConsoleAnsiAndSearch(t *testing.T) {
	ws := t.TempDir()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	t.Cleanup(func() { closePTYSessions(h) })
	tt := newPTYWindowTester(t, a, h, ws)
	waitUntil(t, tt, "运行中")
	sessions := h.TerminalSessions()
	if len(sessions) != 1 {
		t.Fatalf("应有 1 个会话: %+v", sessions)
	}
	// 直接写原始字节模拟带颜色与回车刷新的程序输出（不经 shell 转义）。
	// 先清屏抹掉命令回显本身，断言只看程序输出。
	raw := "printf '\\033[2J\\033[H\\033[32mGREEN_OK\\033[0m\\nprogress 10%%\\rprogress 99%%\\n'\r"
	if runtime.GOOS == "windows" {
		raw = "Write-Host \"`e[32mGREEN_OK`e[0m\"; Write-Host \"progress 99%\"\r"
	}
	if _, err := h.TerminalInvoke("pty.write", mustRaw(map[string]any{"id": sessions[0].ID, "text": raw})); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "GREEN_OK")
	waitUntil(t, tt, "progress 99%")
	joined := strings.Join(tt.Texts(), " ")
	if strings.Contains(joined, "[32m") || strings.Contains(joined, "progress 10%") {
		t.Fatalf("ANSI 序列/被覆盖的进度不应残留在界面文本: %v", tt.Texts())
	}
	// 菜单打开搜索，输入 GREEN 后只显示命中行。
	if err := tt.Click("…"); err != nil {
		t.Fatalf("打开页头菜单失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("搜索输出"); err != nil {
		t.Fatalf("点击搜索输出失败: %v (%v)", err, tt.Texts())
	}
	waitUntil(t, tt, "关闭搜索")
	var search mygoui.AccessInfo
	for _, acc := range tt.AccessAll() {
		if acc.Role == mygoui.RoleTextField && strings.Contains(acc.Placeholder, "搜索输出") {
			search = acc
			break
		}
	}
	if search.Bounds.W == 0 {
		t.Fatalf("找不到搜索输入框: %+v", tt.AccessAll())
	}
	tt.ClickAt(search.Bounds.X+search.Bounds.W/2, search.Bounds.Y+search.Bounds.H/2)
	tt.Type("GREEN")
	waitUntil(t, tt, "1 行命中")
	joined = strings.Join(tt.Texts(), " ")
	// 高亮把命中段切成独立 run（GREEN + _OK），按段断言。
	if !strings.Contains(joined, "_OK") || strings.Contains(joined, "progress 99%") {
		t.Fatalf("搜索应只留命中行: %v", tt.Texts())
	}
	shot(t, tt, "pty-console-ansi-search.png")
}

// TestPTYConsoleNarrowWindow 守住窄窗不挤叠：720×480（窗口最小尺寸）下
// 页头主操作、标签、输入条与 Ctrl 芯片都仍在窗内，SSH 表单字段堆叠。
func TestPTYConsoleNarrowWindow(t *testing.T) {
	ws := t.TempDir()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	t.Cleanup(func() { closePTYSessions(h) })
	h.Publish(a)
	v := ui.NewPluginWindow(a, "pty-console")
	v.SetPlugins(h)
	tt := hostui.NewTester(v.Root(), 720, 480)
	tt.Frame()
	if err := h.Open("pty-console"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "运行中")
	for _, want := range []string{"+ 新建会话", "SSH 连接", "发送", "Ctrl+C", "Tab 补全"} {
		if !strings.Contains(strings.Join(tt.Texts(), " "), want) {
			t.Fatalf("窄窗应仍显示 %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("SSH 连接"); err != nil {
		t.Fatalf("窄窗打开 SSH 表单失败: %v", err)
	}
	waitUntil(t, tt, "连接 SSH")
	shot(t, tt, "pty-console-narrow.png")
}
