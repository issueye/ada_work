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
	"github.com/lobehub/lobe-mygo/pkg/theme"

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
	ws, info := b.Workspace, app.BundleInfoOf(b)
	work := func() (string, error) {
		dst, err := pick(b.Name)
		if err != nil || strings.TrimSpace(dst) == "" {
			return "", err
		}
		dst = withBundleExt(dst)
		man, err := app.WriteBotBundle(ws, info, dst)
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

// stageBundleFile 收到包后弹文件夹选择;取消文件或文件夹都安静复位。
func (u *UI) stageBundleFile(src string, err error) {
	if err != nil {
		u.finishBundle("import", "", err)
		return
	}
	if strings.TrimSpace(src) == "" {
		u.resetBundle()
		return
	}
	u.bundleSrc = src
	pickDir := u.pickBundleDir
	if pickDir == nil {
		pickDir = pickBundleFolder
	}
	start := u.importFolderStart()
	if u.dispatch == nil {
		dir, derr := pickDir(start)
		u.stageBundleDir(dir, derr)
		return
	}
	go func() {
		dir, derr := pickDir(start)
		u.dispatch(func() { u.stageBundleDir(dir, derr) })
	}()
}

// importFolderStart 是文件夹选择框的起始位置:配置的机器人根目录优先,
// 其次最近使用的机器人工作目录。
func (u *UI) importFolderStart() string {
	for _, p := range []string{u.App.Prefs.BotRoot, u.App.Workspace} {
		p = strings.TrimSpace(p)
		if p != "" && filepath.IsAbs(p) {
			return p
		}
	}
	return ""
}

// stageBundleDir 拿到目标文件夹:有同名文件先确认,没有就直接导入。
func (u *UI) stageBundleDir(dir string, err error) {
	if err != nil {
		u.finishBundle("import", "", err)
		return
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		u.resetBundle()
		return
	}
	conflicts, cerr := app.CheckBotBundleConflicts(u.bundleSrc, dir)
	if cerr != nil {
		u.finishBundle("import", "", cerr)
		return
	}
	u.bundleDir = dir
	if len(conflicts) > 0 {
		u.bundleConflicts = conflicts
		u.bundleConfirmUp = true
		return
	}
	u.importBundle()
}

// importBundle 执行真正的导入并复位暂存状态。
func (u *UI) importBundle() {
	src, dir := u.bundleSrc, u.bundleDir
	u.bundleSrc, u.bundleDir, u.bundleConflicts = "", "", nil
	bot, ierr := u.App.ImportBotTo(src, dir)
	if ierr != nil {
		u.finishBundle("import", "", ierr)
		return
	}
	u.finishBundle("import", fmt.Sprintf("「%s」· %s", bot.Name, bot.Workspace), nil)
}

// resetBundle 取消导入:清掉暂存状态与忙碌标记。
func (u *UI) resetBundle() {
	u.bundleBusy = ""
	u.bundleSrc, u.bundleDir, u.bundleConflicts = "", "", nil
	u.bundleConfirmUp = false
}

// bundleConfirmDialog 在目标文件夹已有同名文件时确认覆盖;取消则放弃导入。
func (u *UI) bundleConfirmDialog(c *mui.Context) {
	if !u.bundleConfirmUp {
		return
	}
	tk := theme.TokensOf(c)
	ok := feedback.Modal(c, &u.bundleConfirmUp, feedback.ModalProps{
		Title: "覆盖导入机器人?", Width: 520, OkText: "覆盖导入", CancelText: "取消",
	}, func() {
		mui.Column(c).Gap(8).Children(func() {
			mui.Text(c, "目标文件夹里已有下列文件,继续会覆盖它们:").
				FontSize(13).TextColor(tk.Text)
			for i, rel := range u.bundleConflicts {
				if i >= 6 {
					break
				}
				mui.Text(c, "· "+rel).FontSize(12).TextColor(tk.TextSecondary).SingleLine()
			}
			if n := len(u.bundleConflicts); n > 6 {
				mui.Text(c, fmt.Sprintf("… 其余 %d 个", n-6)).FontSize(12).TextColor(tk.TextSecondary)
			}
			mui.Text(c, "文件夹:"+u.bundleDir).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		})
	})
	if ok {
		u.bundleConfirmUp = false
		u.importBundle()
		return
	}
	if !u.bundleConfirmUp {
		u.resetBundle()
	}
}

// finishBundle 复位忙碌状态,并把结果排成下一帧的 toast。
func (u *UI) finishBundle(kind, okMsg string, err error) {
	u.bundleBusy = ""
	if err != nil {
		title := "导出失败"
		if kind == "import" {
			title = "导入失败"
		}
		u.bundleToast = &feedback.ToastProps{Title: title, Description: err.Error(), Type: feedback.ToastError}
		return
	}
	title := "已导出机器人"
	if kind == "import" {
		title = "已导入机器人"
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
