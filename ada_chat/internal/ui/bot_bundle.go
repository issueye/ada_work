package ui

// 机器人包的导入/导出入口:导出走机器人右键菜单,导入走侧栏顶部图标。
//
// 文件对话框会阻塞,所以选择在 UI 线程之外做;导出只读工作区,整个打包都在
// 后台完成。导入要改 App(新建机器人),文件对话框返回后回到 UI 线程执行。

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"ada_chat/internal/app"
)

// exportBot 让用户选择保存位置,并把机器人的资料/记忆/技能写成 .adabot。
func (u *UI) exportBot(b *app.Bot) {
	if b == nil || u.bundleBusy != "" {
		return
	}
	u.bundleBusy = "export"
	pick := u.pickSaveBundle
	if pick == nil {
		pick = saveBundleFile
	}
	home, info := u.App.BotHome(b.ID), app.BundleInfoOf(b)
	work := func() (string, error) {
		dst, err := pick(b.Name)
		if err != nil || strings.TrimSpace(dst) == "" {
			return "", err
		}
		dst = withBundleExt(dst)
		man, err := app.WriteBotBundle(home, info, dst)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s · %d 个技能", filepath.Base(dst), man.Skills), nil
	}
	if u.dispatch == nil {
		msg, err := work()
		u.applyExportResult(msg, err)
		return
	}
	go func() {
		msg, err := work()
		u.dispatch(func() { u.applyExportResult(msg, err) })
	}()
}

// applyExportResult 处理导出的结果:取消(没有消息也没有错误)只复位状态。
func (u *UI) applyExportResult(msg string, err error) {
	if msg == "" && err == nil {
		u.bundleBusy = ""
		return
	}
	u.finishBundle("export", msg, err)
}

// importBot 选择机器人包与目标文件夹,再在 UI 线程完成导入。
// 选文件夹是为了让导入的机器人直接落在用户的项目目录,而不是只能用配置的根目录。
func (u *UI) importBot() {
	if u.bundleBusy != "" {
		return
	}
	u.bundleBusy = "import"
	pick := u.pickOpenBundle
	if pick == nil {
		pick = openBundleFile
	}
	if u.dispatch == nil {
		src, err := pick()
		u.stageBundleFile(src, err)
		return
	}
	go func() {
		src, err := pick()
		u.dispatch(func() { u.stageBundleFile(src, err) })
	}()
}

// stageBundleFile 收到包后直接导入:家目录按机器人 id 定位,不再问目标文件夹。
func (u *UI) stageBundleFile(src string, err error) {
	if err != nil {
		u.finishBundle("import", "", err)
		return
	}
	u.bundleSrc = strings.TrimSpace(src)
	if u.bundleSrc == "" {
		u.resetBundle()
		return
	}
	u.importBundle()
}

// importBundle 执行真正的导入并复位暂存状态。
func (u *UI) importBundle() {
	src := u.bundleSrc
	u.resetBundle()
	bot, ierr := u.App.ImportBot(src)
	if ierr != nil {
		u.finishBundle("import", "", ierr)
		return
	}
	u.finishBundle("import", fmt.Sprintf("「%s」· 家目录已就位", bot.Name), nil)
}

// resetBundle 取消导入:清掉暂存状态与忙碌标记。
func (u *UI) resetBundle() {
	u.bundleBusy = ""
	u.bundleSrc = ""
}

// finishBundle 复位忙碌状态,并把结果排成下一帧的 toast。
func (u *UI) finishBundle(kind, okMsg string, err error) {
	u.bundleBusy = ""
	if err != nil {
		title := "导出失败"
		if kind == "import" || kind == "team-import" {
			title = "导入失败"
		}
		u.bundleToast = &feedback.ToastProps{Title: title, Description: err.Error(), Type: feedback.ToastError}
		return
	}
	title := "已导出机器人"
	switch kind {
	case "import":
		title = "已导入机器人"
	case "team-export":
		title = "已导出项目组"
	case "team-import":
		title = "已导入项目组"
	}
	u.bundleToast = &feedback.ToastProps{Title: title, Description: okMsg, Type: feedback.ToastSuccess}
}

// flushBundleToast 展示导入/导出结果;每条只弹一次。
func (u *UI) flushBundleToast(c *mui.Context) {
	if u.bundleToast == nil {
		return
	}
	t := *u.bundleToast
	u.bundleToast = nil
	feedback.ShowToast(c, t)
}

// pickBundleFolder 让用户选择导入后的工作文件夹:文件夹必须已存在,
// 对话框里可以新建;取消返回空串,调用方安静复位。
func pickBundleFolder(start string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:             "选择机器人工作文件夹",
		DefaultPath:       start,
		ButtonLabel:       "导入到此处",
		Directory:         true,
		CreateDirectories: true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// withBundleExt 保证保存名带扩展名:对话框默认名合法时用户可能改成无后缀。
func withBundleExt(path string) string {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, app.BundleExt) || strings.HasSuffix(lower, ".zip") {
		return path
	}
	return path + app.BundleExt
}

// bundleFileName 把机器人名折成合法的默认文件名。
func bundleFileName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "机器人"
	}
	var b strings.Builder
	for _, r := range name {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|':
			b.WriteRune('-')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// openBundleFile 是导入时的原生文件选择框。
func openBundleFile() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   "导入机器人",
		Filters: []mygo.FileFilter{{Name: "机器人包", Extensions: []string{"adabot", "zip"}}},
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// saveBundleFile 是导出时的原生保存框。
func saveBundleFile(name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出机器人",
		DefaultPath: bundleFileName(name) + app.BundleExt,
		Filters:     []mygo.FileFilter{{Name: "机器人包", Extensions: []string{"adabot"}}},
	})
}
