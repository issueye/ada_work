package ui

import (
	"fmt"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/form"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// resetEnvPathDraft 把已保存的环境项复制成可编辑草稿。点返回对话应用之前，
// 检测/手动改的都只在这里，不会提前改正在使用的配置；打开下一次设置又从
// Prefs 的已保存值重来。
func (u *UI) resetEnvPathDraft() {
	u.envPathRows = append([]app.EnvPath(nil), u.App.Prefs.EnvPaths...)
	u.envPathNotice = ""
	u.envPathErr = ""
}

// settingsEnvGroups 是「环境」页的 Onevra Settings 定义：自动检测与命令路径编辑
// 分别是一条可搜索的设置项；保存的是"命令名 → 可执行文件"而不是任意环境变量。
func (u *UI) settingsEnvGroups(f *form.Form[app.Prefs]) []components.SettingsGroup {
	return []components.SettingsGroup{{ID: "environment", Items: []components.SettingsItem{
		{
			ID: "env-detect", Title: "自动检测",
			Description: "查找 PowerShell、Node、Python 等常用工具；也可以手动填写或选择可执行文件。",
			Keywords:    []string{"检测环境", "常用工具", "命令名", "绝对路径", "PATH", "PowerShell", "Node", "Python"},
			Build: func(c *mui.Context) {
				if u.standaloneSettings {
					b := kit.Button(c, "检测环境", action.ButtonProps{Size: theme.Small})
					if u.settingsEditing != "" && u.settingsEditing != editEnvPaths {
						b.Disabled(true).Cursor(mui.CursorNotAllowed)
					}
					if b.Clicked() && (u.settingsEditing == "" || u.settingsEditing == editEnvPaths) {
						if u.settingsEditing == "" {
							u.beginSettingsEdit(c, editEnvPaths)
						}
						u.detectAndFillEnvPaths()
						c.Invalidate()
					}
					return
				}
				if kit.Button(c, "检测环境", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.detectAndFillEnvPaths()
				}
			},
		},
		{
			ID: "env-paths", Title: "命令路径",
			Description: "点本项「保存」后，这些文件所在目录会优先加入新建机器人进程的 PATH；命令名须与文件名一致，Windows 可省略 .exe/.cmd/.bat/.com。已在运行的机器人重启进程后生效。",
			Keywords:    []string{"环境", "命令路径", "检测环境", "命令名", "绝对路径", "PATH", "添加环境项", "选择文件"},
			Stacked:     true,
			Build: func(c *mui.Context) {
				tk := theme.TokensOf(c)
				if u.standaloneSettings {
					u.editableSetting(c, tk, editEnvPaths, "命令路径", u.settingSummary(editEnvPaths), func() {
						u.envPathEditor(c, tk)
						if u.envPathNotice != "" {
							mui.Text(c, u.envPathNotice).FontSize(fontCaption).TextColor(tk.TextSecondary)
						}
					})
					return
				}
				mui.Column(c).FillWidth().Gap(spaceSM).Children(func() {
					u.envPathEditor(c, tk)
					if u.envPathNotice != "" {
						mui.Text(c, u.envPathNotice).FontSize(fontCaption).TextColor(tk.TextSecondary)
					}
					if u.envPathErr != "" {
						mui.Text(c, u.envPathErr).FontSize(fontCaption).TextColor(tk.Error)
					}
				})
			},
		},
	}}}
}

// envPathEditor 画环境项列表。每行是命令名 + 绝对路径（输入框带文件选择），
// 删除在列表全部画完后执行，避免在本帧遍历中改切片。
func (u *UI) envPathEditor(c *mui.Context, tk *theme.Tokens) {
	remove := -1
	mui.Column(c).Gap(spaceMD).Children(func() {
		if len(u.envPathRows) == 0 {
			mui.Text(c, "还没有环境项。点「检测环境」自动填入，或点下面的「添加环境项」手动设置。").
				FontSize(fontCaption).TextColor(tk.TextTertiary)
		} else {
			// 输入框的 Label 主要给无障碍与校验用，屏幕上不常驻；行内加一行固定表头，
			// 已填值时也能一眼分清左边是命令名、右边是可执行文件绝对路径。
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Text(c, "命令名").Width(132).Shrink(0).FontSize(fontCaption).TextColor(tk.TextSecondary)
				mui.Text(c, "绝对路径（输入或选择文件）").Grow(1).Basis(0).MinWidth(0).
					FontSize(fontCaption).TextColor(tk.TextSecondary)
			})
		}
		for i := range u.envPathRows {
			i := i
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Column(c).Width(132).Shrink(0).Children(func() {
					kit.Input(c, &u.envPathRows[i].Command, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "node",
					}).Label("命令名")
				})
				mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
						mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
							kit.Input(c, &u.envPathRows[i].Path, field.InputProps{
								Variant: field.InputOutlined, Placeholder: "例如 C:\\Tools\\node.exe",
							}).Label("绝对路径")
						})
						kind := fmt.Sprintf("envpath-%d", i)
						label := "选择文件"
						if u.pathPicking == kind {
							label = "选择中…"
						}
						if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() && u.pathPicking == "" {
							u.pickSettingsFile(kind, &u.envPathRows[i].Path)
						}
					})
				})
				if kit.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{Size: theme.Small, Title: "删除环境项", Danger: true}).Clicked() {
					remove = i
				}
			})
		}
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			if kit.Button(c, "添加环境项", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.envPathRows = append(u.envPathRows, app.EnvPath{})
			}
			hintTip(c, tk, "空行保存时忽略；重名、相对路径、目录或不存在的文件会被拒绝。")
		})
	})
	if remove >= 0 {
		u.envPathRows = append(u.envPathRows[:remove], u.envPathRows[remove+1:]...)
	}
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
