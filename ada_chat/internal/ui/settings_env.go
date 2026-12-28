package ui

import (
	"fmt"
	"strings"

	"ada_chat/internal/app"
)

// resetEnvPathDraft 把已保存的环境项复制成可编辑草稿。点返回对话应用之前，
// 检测/手动改的都只在这里，不会提前改正在使用的配置；打开下一次设置又从
// Prefs 的已保存值重来。
func (u *UI) resetEnvPathDraft() {
	u.envPathRows = append([]app.EnvPath(nil), u.App.Prefs.EnvPaths...)
	u.envPathNotice = ""
	u.envPathErr = ""
}

// settingsEnvGroupsMeta 是「环境」页目录元数据:自动检测与命令
// 路径编辑分别是一条可搜索的设置项;保存的是"命令名 → 可执行
// 文件"而不是任意环境变量。控件见 settings_controls_retained.go。
func (u *UI) settingsEnvGroupsMeta() []settingsGroupMeta {
	return []settingsGroupMeta{{ID: "environment", Items: []settingsItemMeta{
		{ID: "env-detect", Title: "自动检测",
			Description: "查找 PowerShell、Node、Python 等常用工具；也可以手动填写或选择可执行文件。",
			Keywords:    []string{"检测环境", "常用工具", "命令名", "绝对路径", "PATH", "PowerShell", "Node", "Python"}},
		{ID: "env-paths", Title: "命令路径",
			Description: "点本项「保存」后，这些文件所在目录会优先加入新建机器人进程的 PATH；命令名须与文件名一致，Windows 可省略 .exe/.cmd/.bat/.com。已在运行的机器人重启进程后生效。",
			Keywords:    []string{"环境", "命令路径", "检测环境", "命令名", "绝对路径", "PATH", "添加环境项", "选择文件"},
			Stacked:     true, ErrName: "envpaths"},
	}}}
}

// detectAndFillEnvPaths 用检测结果补齐草稿：已有相同命令的只填空路径，绝不覆盖
// 用户填过或之前保存的路径；新检测到的命令追加到末尾。
func (u *UI) detectAndFillEnvPaths() {
	detect := u.detectEnvPaths
	if detect == nil {
		detect = app.DetectEnvPaths
	}
	found := detect()
	added, filled := 0, 0
	for _, item := range found {
		key := app.EnvCommandKey(item.Command)
		idx := -1
		for i := range u.envPathRows {
			if app.EnvCommandKey(u.envPathRows[i].Command) == key {
				idx = i
				break
			}
		}
		if idx < 0 {
			u.envPathRows = append(u.envPathRows, item)
			added++
			continue
		}
		if strings.TrimSpace(u.envPathRows[idx].Path) == "" {
			u.envPathRows[idx].Path = item.Path
			filled++
		}
	}
	u.envPathErr = ""
	if len(found) == 0 {
		u.envPathNotice = "没有在当前 PATH 检测到常用命令；可以手动填写绝对路径，或配置系统 PATH 后重启应用再检测。"
		return
	}
	u.envPathNotice = fmt.Sprintf("检测到 %d 项：填入 %d 个空白路径，新增 %d 项；已有路径保持不变。", len(found), filled, added)
}
