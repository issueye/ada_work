package ui

// 机器人包的 UI 导出入口:不弹原生保存对话框走完打包,
// 结果以 toast 排队;取消不产生提示。导入入口已从界面移除。
//
// 解绑工作区之后,机器人包 = 家目录;导入不再问「写到哪个文件夹」——
// 家目录按新机器人 id 定位,项目目录在「机器人根目录」下自动新建。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// bundleUI 造一个最小界面:一个机器人、一个临时项目目录。
func bundleUI(t *testing.T) (*UI, *app.App, *app.Bot) {
	t.Helper()
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "cfg", "state.json"))
	t.Cleanup(restore)
	ws := t.TempDir()
	a := &app.App{ActiveID: 1}
	bot, err := a.AddBot(app.Bot{ID: 1, Name: "小助手", Workspace: ws, Icon: "bot", Color: "#123456"})
	if err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	// 家目录里的技能与记忆才是包的内容。
	skill := filepath.Join(a.BotSkillDir(bot.ID), "alpha")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: Alpha\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.BotMemoryFile(bot.ID), []byte(`{"records":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.Bots[0].ID = 1
	a.Bots[0].Name = "小助手"
	return New(a), a, a.Bots[0]
}

// TestBundleExportThroughUI 守住导出的界面路径与提示文案。
func TestBundleExportThroughUI(t *testing.T) {
	u, _, bot := bundleUI(t)
	dst := filepath.Join(t.TempDir(), "小助手.adabot")
	u.pickSaveBundle = func(string) (string, error) { return dst, nil }

	u.exportBot(bot)
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("导出没有落盘: %v", err)
	}
	if u.bundleBusy != "" {
		t.Fatalf("导出结束后应复位忙碌状态: %q", u.bundleBusy)
	}
	if u.bundleToast == nil || u.bundleToast.Title != "已导出机器人" {
		t.Fatalf("导出结果没有排队 toast: %+v", u.bundleToast)
	}
	if !strings.Contains(u.bundleToast.Description, "1 个技能") {
		t.Fatalf("提示应带上技能数: %+v", u.bundleToast)
	}
}

// TestBundlePickerCancelIsQuiet 取消保存对话框:复位状态,不弹提示。
func TestBundlePickerCancelIsQuiet(t *testing.T) {
	u, _, bot := bundleUI(t)
	u.pickSaveBundle = func(string) (string, error) { return "", nil }
	u.exportBot(bot)
	if u.bundleBusy != "" || u.bundleToast != nil {
		t.Fatalf("取消导出应安静复位: busy=%q toast=%+v", u.bundleBusy, u.bundleToast)
	}
}

// TestBundleToastRenders 导出结果确实画成 toast(下一帧消费队列)。
func TestBundleToastRenders(t *testing.T) {
	u, _, bot := bundleUI(t)
	u.pickSaveBundle = func(string) (string, error) { return filepath.Join(t.TempDir(), "b.adabot"), nil }
	u.exportBot(bot)
	tt := mui.NewTester(u.Root, 900, 700)
	tt.Frame()
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("已导出机器人"); !ok {
		t.Fatalf("导出结果应显示为 toast: %v", tt.Texts())
	}
}
