package ui

// 机器人包的 UI 入口:导出/导入在不弹原生对话框的前提下走完,
// 结果以 toast 排队;取消不产生提示。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// bundleUI 造一个最小界面:一个机器人、一个临时工作区。
func bundleUI(t *testing.T) (*UI, *app.App, *app.Bot) {
	t.Helper()
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "cfg", "state.json"))
	t.Cleanup(restore)
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".ada", "memory.json"), []byte(`{"records":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(ws, "skills", "alpha")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: Alpha\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &app.App{ActiveID: 1, Bots: []*app.Bot{{
		ID: 1, Name: "小助手", Workspace: ws, Icon: "bot", Color: "#123456",
	}}}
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
	target := t.TempDir()
	u.pickBundleDir = func(string) (string, error) { return target, nil }
	u.importBot()
	if len(a.Bots) != 2 {
		t.Fatalf("导入后应有 2 个机器人,实际 %d", len(a.Bots))
	}
	if a.Bots[0].Workspace != target {
		t.Fatalf("应导入到所选文件夹: %s", a.Bots[0].Workspace)
	}
	if a.Bots[0].Name != "小助手 2" {
		t.Fatalf("重名导入应加序号,得到 %q", a.Bots[0].Name)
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

	// 文件选好了、取消目标文件夹:同样安静复位。
	u.pickOpenBundle = func() (string, error) { return "x.adabot", nil }
	u.pickBundleDir = func(string) (string, error) { return "", nil }
	u.importBot()
	if u.bundleBusy != "" || u.bundleToast != nil {
		t.Fatalf("取消文件夹应安静复位: busy=%q toast=%+v", u.bundleBusy, u.bundleToast)
	}
	if len(a.Bots) != 1 {
		t.Fatalf("取消文件夹不应新增机器人")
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
	u.pickBundleDir = func(string) (string, error) { return t.TempDir(), nil }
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

// TestBundleImportFolderConflict 目标文件夹已有同名文件时先确认;取消不导入,
// 确认后覆盖并落在所选文件夹。
func TestBundleImportFolderConflict(t *testing.T) {
	u, a, bot := bundleUI(t)
	dst := filepath.Join(t.TempDir(), "小助手.adabot")
	u.pickSaveBundle = func(string) (string, error) { return dst, nil }
	u.exportBot(bot)

	target := t.TempDir()
	if err := os.MkdirAll(filepath.Join(target, ".ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, ".ada", "memory.json"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	u.pickOpenBundle = func() (string, error) { return dst, nil }
	u.pickBundleDir = func(string) (string, error) { return target, nil }
	u.importBot()
	if !u.bundleConfirmUp || len(u.bundleConflicts) == 0 {
		t.Fatalf("有同名文件时应弹确认: up=%v conflicts=%v", u.bundleConfirmUp, u.bundleConflicts)
	}
	if len(a.Bots) != 1 {
		t.Fatal("确认前不应导入")
	}

	tt := mui.NewTester(u.Root, 900, 700)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("覆盖导入机器人?"); !ok {
		t.Fatalf("应显示覆盖确认: %v", tt.Texts())
	}
	if _, ok := tt.Find("· .ada/memory.json"); !ok {
		t.Fatalf("应列出会被覆盖的文件: %v", tt.Texts())
	}

	// 取消:不新增机器人,原文件保持原样。
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("取消失败: %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if len(a.Bots) != 1 {
		t.Fatal("取消后不应导入")
	}
	if body, err := os.ReadFile(filepath.Join(target, ".ada", "memory.json")); err != nil || string(body) != "old" {
		t.Fatalf("取消后原文件不应被改: %q %v", body, err)
	}

	// 再导入并确认覆盖。
	u.importBot()
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("覆盖导入"); err != nil {
		t.Fatalf("确认覆盖失败: %v", err)
	}
	tt.Frame()
	if len(a.Bots) != 2 || a.Bots[0].Workspace != target {
		t.Fatalf("确认后应导入到所选文件夹: bots=%d ws=%s", len(a.Bots), a.Bots[0].Workspace)
	}
	if body, err := os.ReadFile(filepath.Join(target, ".ada", "memory.json")); err != nil || string(body) == "old" {
		t.Fatalf("确认后应覆盖同名文件: %q %v", body, err)
	}
}
