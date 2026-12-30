package ui

// footer + 五件套版本检测的界面守卫:footer 常驻含桌面/ada 版本,
// 不一致警告态、点开详情弹窗;侧栏不再重复版本行。截图经
// ADA_CHAT_SHOT_DIR 落盘供人工核对宽窄两档。

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// mismatchReport 造一份 ada 混批、ada_pty 旧版未报告、其余同批的报告。
func mismatchReport() *app.ComponentReport {
	return &app.ComponentReport{
		DesktopCommit: "abc1234",
		PluginsDir:    `C:\ada\plugins`, Plugins: 83, PluginsFound: true,
		Components: []app.ComponentVersion{
			{Name: "ada_chat", Label: "ada_chat 桌面", Version: "0.4.0", Commit: "abc1234", BuildTime: "2026-12-26T11:00:00Z", Status: app.ComponentOK},
			{Name: "ada", Label: "ada Agent 运行时", Path: `C:\ada\ada.exe`, Version: "0.4.0", Commit: "old0000", BuildTime: "2026-12-20T09:00:00Z", Status: app.ComponentMismatch},
			{Name: "ada_pty", Label: "ada_pty 终端", Path: `C:\ada\ada_pty.exe`, Version: "0.1.0", Detail: "旧版未报告提交,请同批换新", Status: app.ComponentUnknown},
			{Name: "computer_use", Label: "computer_use 屏幕", Path: `C:\ada\computer_use.exe`, Version: "0.3.0", Commit: "abc1234", BuildTime: "2026-12-26T11:00:00Z", Status: app.ComponentOK},
			{Name: "ada_index", Label: "ada_index 索引", Path: `C:\ada\ada_index.exe`, Version: "0.3.0", Commit: "abc1234", BuildTime: "2026-12-26T11:00:00Z", Status: app.ComponentOK},
		},
	}
}

func footerTestUI(t *testing.T) *UI {
	t.Helper()
	oldVersion, oldCommit := app.Version, app.Commit
	app.Version, app.Commit = "0.4.0", "abc1234"
	t.Cleanup(func() { app.Version, app.Commit = oldVersion, oldCommit })
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", Updated: time.Now()}}
	u := New(a)
	u.compReport = mismatchReport()
	return u
}

func shotInternal(t *testing.T, tt *hostui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ADA_CHAT_SHOT_DIR")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestFooterShowsVersionsAndWarning(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{{"wide", 1180, 820}, {"narrow", 620, 720}} {
		u := footerTestUI(t)
		tt := hostui.NewTester(u.Root(), size.w, size.h)
		tt.Frame()
		for _, want := range []string{
			"ada_chat v0.4.0 · abc1234",
			"ada v0.4.0 · old0000",
			"ada 运行时与桌面不一致，点击查看",
		} {
			if !tt.HasText(want) {
				t.Errorf("%s footer 缺 %q;texts=%v", size.name, want, tt.Texts())
			}
		}
		// 侧栏版本行已移除:版本只在 footer 出现一次。
		count := 0
		for _, text := range tt.Texts() {
			if strings.Contains(text, "v0.4.0 · abc1234") {
				count++
			}
		}
		if count != 1 {
			t.Errorf("%s 桌面版本应只出现一次(footer),得 %d 次", size.name, count)
		}
		shotInternal(t, tt, "footer-"+size.name+".png")

		// 点 footer 开详情弹窗:五件明细 + plugins + 换新指引。
		if err := tt.Click("版本检测详情：ada 运行时与桌面不一致，点击查看"); err != nil {
			t.Fatalf("%s 点 footer 失败: %v", size.name, err)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		for _, want := range []string{"版本检测", "ada Agent 运行时", "不一致", "未报告提交", "plugins/ 83 个插件目录"} {
			if !tt.HasText(want) {
				t.Errorf("%s 详情弹窗缺 %q", size.name, want)
			}
		}
		shotInternal(t, tt, "footer-dialog-"+size.name+".png")
	}
}

func TestFooterSameBatchNoWarning(t *testing.T) {
	u := footerTestUI(t)
	rep := mismatchReport()
	for i := range rep.Components {
		rep.Components[i].Commit = "abc1234"
		rep.Components[i].Status = app.ComponentOK
		rep.Components[i].Detail = ""
	}
	u.compReport = rep
	if warn := u.footerWarning(); warn != "" {
		t.Fatalf("同批不应警告: %q", warn)
	}
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	if !tt.HasText("五件同批") {
		t.Errorf("同批 footer 应明示五件同批;texts=%v", tt.Texts())
	}
	shotInternal(t, tt, "footer-ok-wide.png")
}

// 文件同批但已连接的旧进程未重启:hello 复核仍要警告。
func TestFooterWarnsConnectedOldRuntime(t *testing.T) {
	u := footerTestUI(t)
	rep := mismatchReport()
	for i := range rep.Components {
		rep.Components[i].Commit = "abc1234"
		rep.Components[i].Status = app.ComponentOK
		rep.Components[i].Detail = ""
	}
	u.compReport = rep
	u.App.Bots = []*app.Bot{{ID: 1, Name: "小张",
		Caps: &app.Capabilities{RuntimeVersion: "0.4.0", RuntimeCommit: "old0000"}}}
	if warn := u.footerWarning(); !strings.Contains(warn, "已连接运行时不一致") {
		t.Fatalf("已连接旧运行时应警告,得 %q", warn)
	}
	issues := u.connectedRuntimeIssues()
	if len(issues) != 1 || !strings.Contains(issues[0], "old0000") {
		t.Fatalf("hello 复核明细不对: %v", issues)
	}
}

// 关于页五件逐件列:版本·提交·构建时间+状态,plugins 计数在列。
func TestAboutPageListsFiveComponents(t *testing.T) {
	u := footerTestUI(t)
	u.settingsPageOpen = true
	u.settingsTab = settingsTabOther
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	for _, want := range []string{
		"ada_chat 桌面", "ada Agent 运行时", "ada_pty 终端",
		"computer_use 屏幕", "ada_index 索引", "plugins 配套",
	} {
		if !tt.HasText(want) {
			t.Errorf("关于页缺 %q;texts=%v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "about-components-wide.png")
}
