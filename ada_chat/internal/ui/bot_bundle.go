package ui

// 机器人包的导出入口:导出走机器人右键菜单。
//
// 文件对话框会阻塞,所以选择在 UI 线程之外做;导出只读家目录,整个打包都在
// 后台完成。侧栏的「导入机器人」入口已按产品要求移除。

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

// finishBundle 复位忙碌状态,并把结果排成下一帧的 toast。
func (u *UI) finishBundle(kind, okMsg string, err error) {
	u.bundleBusy = ""
	if err != nil {
		title := "导出失败"
		u.bundleToast = &feedback.ToastProps{Title: title, Description: err.Error(), Type: feedback.ToastError}
		return
	}
	title := "已导出机器人"
	switch kind {
	case "team-export":
		title = "已导出项目组"
	}
	u.bundleToast = &feedback.ToastProps{Title: title, Description: okMsg, Type: feedback.ToastSuccess}
}

// flushBundleToast 展示导出结果;每条只弹一次。
func (u *UI) flushBundleToast(c *mui.Context) {
	if u.bundleToast == nil {
		return
	}
	t := *u.bundleToast
	u.bundleToast = nil
	feedback.ShowToast(c, t)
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

// saveBundleFile 是导出时的原生保存框。
func saveBundleFile(name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出机器人",
		DefaultPath: bundleFileName(name) + app.BundleExt,
		Filters:     []mygo.FileFilter{{Name: "机器人包", Extensions: []string{"adabot"}}},
	})
}
