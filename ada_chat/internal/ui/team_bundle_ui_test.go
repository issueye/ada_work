package ui

// 项目组包的界面入口:导出走右键菜单,导入走「项目组」标题右侧的图标;
// 结果同样以 toast 排队,取消不产生提示。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// teamBundleUI 造一个最小界面:一个项目组(带一个组技能与一条团队记忆)。
func teamBundleUI(t *testing.T) (*UI, *app.App, *app.Team) {
	t.Helper()
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "cfg", "state.json"))
	t.Cleanup(restore)
	bot, err := (&app.App{}).AddBot(app.Bot{Name: "临时", Workspace: t.TempDir()})
	if err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	a := &app.App{ActiveID: 1}
	a.Bots = []*app.Bot{bot}
	team, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: bot.ID, Members: []int{bot.ID},
	})
	if err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	skill := filepath.Join(a.TeamSkillDir(team.ID), "team-one")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: 组技能\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.TeamMemoryFile(team.ID), []byte(`{"version":1,"records":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return New(a), a, team
}

// TestTeamBundleExportImportThroughUI 守住导出→导入的界面路径与提示文案。
func TestTeamBundleExportImportThroughUI(t *testing.T) {
	u, a, team := teamBundleUI(t)
	dst := filepath.Join(t.TempDir(), "前端组.adateam")
	u.pickSaveBundle = func(string) (string, error) { return dst, nil }

	u.exportTeam(team)
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("导出没有落盘: %v", err)
	}
	if u.bundleBusy != "" {
		t.Fatalf("导出结束后应复位忙碌状态: %q", u.bundleBusy)
	}
	if u.bundleToast == nil || u.bundleToast.Title != "已导出项目组" {
		t.Fatalf("导出结果没有排队 toast: %+v", u.bundleToast)
	}
	if !strings.Contains(u.bundleToast.Description, "1 个技能") {
		t.Fatalf("提示应带上技能数: %+v", u.bundleToast)
	}

	u.pickOpenBundle = func() (string, error) { return dst, nil }
	u.importTeam()
	if len(a.Teams) != 2 {
		t.Fatalf("导入后应有 2 个项目组,实际 %d", len(a.Teams))
	}
	imported := a.Teams[len(a.Teams)-1]
	if imported.Name != "前端组 2" {
		t.Fatalf("重名导入应加序号,得到 %q", imported.Name)
	}
	if u.bundleToast == nil || u.bundleToast.Title != "已导入项目组" {
		t.Fatalf("导入结果没有排队 toast: %+v", u.bundleToast)
	}
	if u.bundleBusy != "" {
		t.Fatalf("导入结束后应复位忙碌状态")
	}
}

// TestTeamBundlePickerCancelIsQuiet 取消文件对话框:复位状态,不弹提示。
func TestTeamBundlePickerCancelIsQuiet(t *testing.T) {
	u, a, team := teamBundleUI(t)
	u.pickSaveBundle = func(string) (string, error) { return "", nil }
	u.exportTeam(team)
	if u.bundleBusy != "" || u.bundleToast != nil {
		t.Fatalf("取消导出应安静复位: busy=%q toast=%+v", u.bundleBusy, u.bundleToast)
	}
	u.pickOpenBundle = func() (string, error) { return "", nil }
	u.importTeam()
	if u.bundleBusy != "" || u.bundleToast != nil {
		t.Fatalf("取消导入应安静复位: busy=%q toast=%+v", u.bundleBusy, u.bundleToast)
	}
	if len(a.Teams) != 1 {
		t.Fatalf("取消导入不应新增项目组")
	}
}

// TestTeamBundleErrorBecomesToast 导入坏包:错误进 toast,不新增项目组。
func TestTeamBundleErrorBecomesToast(t *testing.T) {
	u, a, _ := teamBundleUI(t)
	bad := filepath.Join(t.TempDir(), "bad.adateam")
	if err := os.WriteFile(bad, []byte("not a zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	u.pickOpenBundle = func() (string, error) { return bad, nil }
	u.importTeam()
	if len(a.Teams) != 1 {
		t.Fatalf("坏包不应新增项目组")
	}
	if u.bundleToast == nil || u.bundleToast.Title != "导入失败" {
		t.Fatalf("坏包应提示导入失败: %+v", u.bundleToast)
	}
	if u.bundleBusy != "" {
		t.Fatal("失败后应复位忙碌状态")
	}
}
