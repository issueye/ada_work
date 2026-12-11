package ui

// 机器人包的 UI 入口:导出/导入在不弹原生对话框的前提下走完,
// 结果以 toast 排队;取消不产生提示。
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

// TestBundleExportImportThroughUI 守住导出→导入的界面路径与提示文案。
func TestBundleExportImportThroughUI(t *testing.T) {
	u, a, bot := bundleUI(t)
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

	u.pickOpenBundle = func() (string, error) { return dst, nil }
	u.importBot()
	if len(a.Bots) != 2 {
		t.Fatalf("导入后应有 2 个机器人,实际 %d", len(a.Bots))
	}
	imported := a.Bots[0]
	if imported.Name != "小助手 2" {
		t.Fatalf("重名导入应加序号,得到 %q", imported.Name)
	}
	if imported.Workspace == bot.Workspace {
		t.Fatal("导入的项目目录不能复用原目录")
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(imported.ID), "alpha", "SKILL.md")); err != nil {
		t.Fatalf("技能应写进新家目录: %v", err)
	}
	if u.bundleToast == nil || u.bundleToast.Title != "已导入机器人" {
		t.Fatalf("导入结果没有排队 toast: %+v", u.bundleToast)
	}
	if !strings.Contains(u.bundleToast.Description, "小助手 2") {
		t.Fatalf("提示应带机器人名: %+v", u.bundleToast)
	}
	if u.bundleBusy != "" {
		t.Fatalf("导入结束后应复位忙碌状态")
	}
}

// TestBundlePickerCancelIsQuiet 取消文件对话框:复位状态,不弹提示。
func TestBundlePickerCancelIsQuiet(t *testing.T) {
	u, a, bot := bundleUI(t)
	u.pickSaveBundle = func(string) (string, error) { return "", nil }
	u.exportBot(bot)
	if u.bundleBusy != "" || u.bundleToast != nil {
		t.Fatalf("取消导出应安静复位: busy=%q toast=%+v", u.bundleBusy, u.bundleToast)
	}
	u.pickOpenBundle = func() (string, error) { return "", nil }
	u.importBot()
	if u.bundleBusy != "" || u.bundleToast != nil {
		t.Fatalf("取消导入应安静复位: busy=%q toast=%+v", u.bundleBusy, u.bundleToast)
	}
	if len(a.Bots) != 1 {
		t.Fatalf("取消导入不应新增机器人")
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

// TestBundleErrorBecomesToast 导入坏包:错误进 toast,不新增机器人。
func TestBundleErrorBecomesToast(t *testing.T) {
	u, a, _ := bundleUI(t)
	bad := filepath.Join(t.TempDir(), "bad.adabot")
	if err := os.WriteFile(bad, []byte("not a zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	u.pickOpenBundle = func() (string, error) { return bad, nil }
	u.importBot()
	if len(a.Bots) != 1 {
		t.Fatalf("坏包不应新增机器人")
	}
	if u.bundleToast == nil || u.bundleToast.Title != "导入失败" {
		t.Fatalf("坏包应提示导入失败: %+v", u.bundleToast)
	}
	if u.bundleBusy != "" {
		t.Fatal("失败后应复位忙碌状态")
	}
}
