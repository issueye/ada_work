package ui

// 项目组包的导入/导出入口:导出走项目组右键菜单,导入走侧栏「项目组」标题右侧的图标。
//
// 与机器人包共用同一套忙碌标记与 toast 队列(bundleBusy/bundleToast),避免同时开两个
// 文件对话框;文件选择仍放在 UI 线程之外。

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

// importTeam 选择项目组包,再在 UI 线程完成导入(要改 App,不能在后台线程做)。
func (u *UI) importTeam() {
	if u.bundleBusy != "" {
		return
	}
	u.bundleBusy = "team-import"
	pick := u.pickOpenBundle
	if pick == nil {
		pick = openTeamBundleFile
	}
	if u.dispatch == nil {
		src, err := pick()
		u.stageTeamBundle(src, err)
		return
	}
	go func() {
		src, err := pick()
		u.dispatch(func() { u.stageTeamBundle(src, err) })
	}()
}

// stageTeamBundle 收到包后直接导入:项目组与家目录都按新 id 生成。
func (u *UI) stageTeamBundle(src string, err error) {
	if err != nil {
		u.finishBundle("team-import", "", err)
		return
	}
	src = strings.TrimSpace(src)
	if src == "" {
		u.bundleBusy = ""
		return
	}
	u.bundleBusy = ""
	team, ierr := u.App.ImportTeam(src)
	if ierr != nil {
		u.finishBundle("team-import", "", ierr)
		return
	}
	u.finishBundle("team-import", fmt.Sprintf("「%s」· 组家目录已就位", team.Name), nil)
}

// withTeamBundleExt 保证保存名带 .adateam。
func withTeamBundleExt(path string) string {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, app.TeamBundleExt) || strings.HasSuffix(lower, ".zip") {
		return path
	}
	return path + app.TeamBundleExt
}

// openTeamBundleFile 是导入时的原生文件选择框。
func openTeamBundleFile() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   "导入项目组",
		Filters: []mygo.FileFilter{{Name: "项目组包", Extensions: []string{"adateam", "zip"}}},
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// saveTeamBundleFile 是导出时的原生保存框。
func saveTeamBundleFile(name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出项目组",
		DefaultPath: bundleFileName(name) + app.TeamBundleExt,
		Filters:     []mygo.FileFilter{{Name: "项目组包", Extensions: []string{"adateam"}}},
	})
}
