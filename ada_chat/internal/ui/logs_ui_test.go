package ui_test

// 「运行日志」面板:入口在左下角用户区,打开后能选宿主/机器人日志并看到内容。
//
// 端到端只守两件事:入口真的能打开;打开后显示的是**已写入磁盘的日志内容**,
// 而不是一条空面板。

import (
	"os"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// logsApp 造一个带日志文件的工作台并打开运行日志面板。
func logsApp(t *testing.T) (*app.App, *hostui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 4, Name: "开发助手", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 4

	// 宿主日志与 #4 的机器人日志各写一段,面板打开后应能读到。
	hostPath, err := app.HostLogPath()
	if err != nil {
		t.Fatalf("宿主日志路径失败: %v", err)
	}
	if err := os.WriteFile(hostPath, []byte("宿主日志第一行\n插件装载失败: 示例\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	botPath, err := app.BotLogPath(4)
	if err != nil {
		t.Fatal(err)
	}
	body := "===== 启动 agent =====\njsrt: JS 异常: Error: 列目录失败\n    at plugin.ts:46:9\n"
	if err := os.WriteFile(botPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 860)
	tt.Frame()

	// 入口在左下角用户区的 Popover 里。
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("运行日志"); err != nil {
		t.Fatalf("点运行日志失败: %v", err)
	}
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	return a, tt
}

// TestLogPanelShowsBotLog 守住面板能打开、能列出文件、能读到内容。
func TestLogPanelShowsBotLog(t *testing.T) {
	_, tt := logsApp(t)

	for _, want := range []string{"运行日志", "打开日志目录", "开发助手"} {
		if !tt.HasText(want) {
			t.Fatalf("日志面板缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	// 默认选中最近写过的文件:机器人日志(mtime 最新)。
	if !tt.HasText("jsrt: JS 异常") {
		t.Fatalf("默认应显示机器人日志内容\n文本: %v", tt.Texts())
	}
	// 两个文件都在列表里。
	if !tt.HasText(app.LogHostName) || !tt.HasText("bot-4.log") {
		t.Fatalf("文件列表应含宿主与 #4 的日志\n文本: %v", tt.Texts())
	}
	shot(t, tt, "log-panel.png")
}

// TestLogPanelSwitchesFile 守住换文件时内容跟着换。
func TestLogPanelSwitchesFile(t *testing.T) {
	a, tt := logsApp(t)

	hostPath, err := app.HostLogPath()
	if err != nil {
		t.Fatal(err)
	}
	// 点宿主日志那一行:无障碍名字是「查看日志 ada_chat.log」。
	if err := tt.Click("查看日志 " + app.LogHostName); err != nil {
		t.Fatalf("点宿主日志失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("插件装载失败: 示例") {
		t.Fatalf("切到宿主日志后应显示其内容\n文本: %v", tt.Texts())
	}
	// 选中项确实是宿主日志:面板顶部显示它的路径。
	if !tt.HasText(hostPath) && !tt.HasText(strings.ReplaceAll(hostPath, "\\", "/")) {
		t.Fatalf("顶部应显示选中的日志路径 %q\n文本: %v", hostPath, tt.Texts())
	}
	_ = a
}
