package ui

// 项目组包的导出入口:导出走项目组右键菜单。
//
// 与机器人包共用同一套忙碌标记与 toast 队列(bundleBusy/bundleToast),避免同时开两个
// 文件对话框;文件选择仍放在 UI 线程之外。侧栏的「导入项目组」入口已移除。

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"ada_chat/internal/app"
)

// exportTeam 让用户选择保存位置,把项目组的资料与家目录写成 .adateam。
func (u *UI) exportTeam(t *app.Team) {
	if t == nil || u.bundleBusy != "" {
		return
	}
	u.bundleBusy = "team-export"
	pick := u.pickSaveBundle
	if pick == nil {
		pick = saveTeamBundleFile
	}
	team := *t
	work := func() (string, error) {
		dst, err := pick(team.Name)
		if err != nil || strings.TrimSpace(dst) == "" {
			return "", err
		}
		dst = withTeamBundleExt(dst)
		man, err := u.App.ExportTeam(team.ID, dst)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s · %d 个技能", filepath.Base(dst), man.Skills), nil
	}
	if u.dispatch == nil {
		msg, err := work()
		u.applyTeamExportResult(msg, err)
		return
	}
	go func() {
		msg, err := work()
		u.dispatch(func() { u.applyTeamExportResult(msg, err) })
	}()
}

// applyTeamExportResult 处理导出的结果:取消(没有消息也没有错误)只复位状态。
func (u *UI) applyTeamExportResult(msg string, err error) {
	if msg == "" && err == nil {
		u.bundleBusy = ""
		return
	}
	u.finishBundle("team-export", msg, err)
}

// withTeamBundleExt 保证保存名带 .adateam。
func withTeamBundleExt(path string) string {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, app.TeamBundleExt) || strings.HasSuffix(lower, ".zip") {
		return path
	}
	return path + app.TeamBundleExt
}

// saveTeamBundleFile 是导出时的原生保存框。
func saveTeamBundleFile(name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出项目组",
		DefaultPath: bundleFileName(name) + app.TeamBundleExt,
		Filters:     []mygo.FileFilter{{Name: "项目组包", Extensions: []string{"adateam"}}},
	})
}
