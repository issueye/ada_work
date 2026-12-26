package ui

// 全局 footer + 五件套版本检测:桌面与 ada 运行时版本常驻窗口底部
// (替代侧栏版本行,侧栏不再重复),不一致/缺失/旧版未报告时警告态,
// 点开单层弹窗看五件明细与换新指引。检测在启动后异步跑一次
// (app.ProbeComponents 逐件 --version),连接中的机器人再以 hello
// 报告的运行时提交复核——文件同批但旧进程还在跑同样要明示。
// 用量/缓存行仍是输入框下方的插件槽(composerUsage),与 footer
// 分工:用量归会话,版本归全局,不重复。

import (
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

// ensureComponentProbe 启动时触发一次五件套检测;force 为弹窗/关于页
// 的「重新检测」。没有 dispatch(测试/嵌入)时同步跑,结果当帧可见。
func (u *UI) ensureComponentProbe(force bool) {
	if u.compProbing || (u.compReport != nil && !force) {
		return
	}
	u.compProbing = true
	runtimePath := u.App.Prefs.RuntimePath
	work := func() app.ComponentReport { return app.ProbeComponents(runtimePath) }
	apply := func(rep app.ComponentReport) {
		u.compReport = &rep
		u.compProbing = false
		u.invalidateOwnWindow()
	}
	if u.dispatch == nil {
		apply(work())
		return
	}
	go func() {
		rep := work()
		u.dispatch(func() { apply(rep) })
	}()
}

// connectedRuntimeIssues 复核已连接机器人的 hello 运行时提交:文件
// 探针看的是磁盘上的 ada.exe,hello 看的是真正在跑的进程;旧进程未
// 重启、或连的是远程旧运行时,都在这里暴露。未连接(Caps 为空)的
// 机器人不判定。
func (u *UI) connectedRuntimeIssues() []string {
	if app.Commit == "" {
		return nil // dev 桌面无提交戳,不误报
	}
	var out []string
	for _, b := range u.App.Bots {
		if b.Caps == nil {
			continue
		}
		switch {
		case b.Caps.RuntimeCommit == "":
			out = append(out, b.Name+" 已连接的运行时未报告提交(旧版 ada.exe)")
		case b.Caps.RuntimeCommit != app.Commit:
			out = append(out, b.Name+" 已连接的运行时提交 "+b.Caps.RuntimeCommit+
				" 与桌面 "+app.Commit+" 不一致(旧进程未重启或远程运行时未换新)")
		}
	}
	return out
}

// footerWarning 是 footer 右侧警告文案;空表示无警告。
func (u *UI) footerWarning() string {
	if issues := u.connectedRuntimeIssues(); len(issues) > 0 {
		return "已连接运行时不一致，点击查看"
	}
	rep := u.compReport
	if rep == nil {
		return ""
	}
	if rt := rep.Runtime(); rt != nil && rt.Status.Bad() {
		switch rt.Status {
		case app.ComponentMissing:
			return "ada 运行时缺失，点击查看"
		case app.ComponentUnknown:
			return "ada 运行时未报告提交，点击查看"
		default:
			return "ada 运行时与桌面不一致，点击查看"
		}
	}
	if bad := rep.BadComponents(); len(bad) > 0 {
		return "配套件不一致 " + strconv.Itoa(len(bad)) + " 件，点击查看"
	}
	return ""
}

// footerVersionText 拼一件组件的 footer 短文案:名称 版本 · 提交。
func footerVersionText(name, version, commit string) string {
	if version == "" {
		version = "未知"
	} else if version != "dev" && !strings.HasPrefix(version, "v") {
		version = "v" + version
	}
	s := name + " " + version
	if commit != "" {
		s += " · " + commit
	}
	return s
}

// appFooter 是常驻窗口底部的全局 footer:左桌面版本、ada 运行时
// 版本,右同批状态;整行可点开详情。灰阶发丝边,不抢对话区。
func (u *UI) appFooter(c *mui.Context, tk *theme.Tokens) {
	u.ensureComponentProbe(false)
	warn := u.footerWarning()
	row := mui.ButtonBase(c).Label("版本检测详情").Row().FillWidth().Shrink(0).
		Padding(spaceSM, space2XL).Gap(spaceLG).AlignItems(mui.Center).
		Cursor(mui.CursorPointer).Unselectable()
	if row.Hovered() {
		row.Background(design.HoverSurface(tk))
	}
	row.Children(func() {
		mui.Text(c, footerVersionText("ada_chat", app.Version, app.Commit)).
			FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		mui.Text(c, "·").FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		rtText := "ada 检测中…"
		if rep := u.compReport; rep != nil {
			if rt := rep.Runtime(); rt != nil {
				if rt.Version == "" {
					rtText = "ada 未找到"
				} else {
					rtText = footerVersionText("ada", rt.Version, rt.Commit)
				}
			}
		}
		rtColor := tk.TextTertiary
		if warn != "" {
			rtColor = tk.Error
		}
		mui.Text(c, rtText).FontSize(11).TextColor(rtColor).SingleLine()
		mui.Spacer(c)
		if warn != "" {
			mui.Icon(c, lucide.TriangleAlert()).FontSize(12).TextColor(tk.Error).Shrink(0)
			mui.Text(c, warn).FontSize(11).TextColor(tk.Error).SingleLine()
		} else if u.compReport != nil && app.Commit != "" {
			mui.Icon(c, lucide.Check()).FontSize(12).TextColor(tk.Success).Shrink(0)
			mui.Text(c, "五件同批").FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		}
	})
	if row.Clicked() {
		u.compDialogUp = true
	}
}

// componentDialog 是版本详情单层弹窗:五件明细 + plugins 计数 +
// 已连接运行时复核 + 换新指引。弹窗深度 1,不再叠确认框。
func (u *UI) componentDialog(c *mui.Context, tk *theme.Tokens) {
	if !u.compDialogUp {
		return
	}
	u.ensureComponentProbe(false)
	kit.Modal(c, &u.compDialogUp, feedback.ModalProps{
		Title: "版本检测", Width: 560, NoFooter: true,
	}, func() {
		mui.Column(c).Gap(spaceLG).Children(func() {
			mui.Text(c, "五件套应同批换新:ada_chat / ada / ada_pty / computer_use / ada_index 与 plugins/ 一起替换。"+
				"agent-loop 等 Go 内置插件编译在 ada 运行时里,只换桌面与 plugins 时机器人仍跑旧运行时,修复不生效。").
				FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
			if u.compReport == nil {
				mui.Text(c, "检测中…").FontSize(fontCaption).TextColor(tk.TextSecondary)
			} else {
				for _, comp := range u.compReport.Components {
					componentRow(c, tk, comp)
				}
				mui.Text(c, pluginsCountText(u.compReport)).
					FontSize(fontCaption).TextColor(tk.TextSecondary)
			}
			for _, issue := range u.connectedRuntimeIssues() {
				mui.Row(c).Gap(spaceSM).AlignItems(mui.Start).Children(func() {
					mui.Icon(c, lucide.TriangleAlert()).FontSize(13).TextColor(tk.Error).Shrink(0)
					mui.Text(c, issue+"。换新后需重启机器人进程,已连接的旧进程不会自动切换。").
						FontSize(fontCaption).LineHeight(1.5).TextColor(tk.Error)
				})
			}
			mui.Text(c, "换新指引:退出桌面,把新包的五件 exe 与 plugins/ 覆盖到同一目录(ada 路径若在设置里改过,以设置→Agent 路径为准),再重新启动桌面与机器人。"+
				"若机器人连的是远程运行时,本地 ada 缺失可忽略,以能力抽屉的 hello 核对为准。").
				FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
			mui.Row(c).FillWidth().Justify(mui.End).Gap(spaceLG).Children(func() {
				label := "重新检测"
				if u.compProbing {
					label = "检测中…"
				}
				if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() && !u.compProbing {
					u.ensureComponentProbe(true)
				}
				if kit.Button(c, "关闭", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.compDialogUp = false
				}
			})
		})
	})
}

// componentRow 是详情/关于页共用的一件组件行:名称、版本、提交、
// 构建时间、状态(同批绿、不一致/缺失/未报告红、dev 灰)。
func componentRow(c *mui.Context, tk *theme.Tokens, comp app.ComponentVersion) {
	mui.Column(c).Gap(spaceXS).Children(func() {
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Text(c, comp.Label).FontSize(fontLabel).FontWeight(500).
				TextColor(tk.Text).SingleLine().Grow(1).Basis(0).MinWidth(0)
			mui.Text(c, componentValueText(comp)).FontSize(fontCaption).
				TextColor(tk.TextSecondary).SingleLine()
			mui.Text(c, comp.Status.Label()).FontSize(fontCaption).
				TextColor(componentStatusColor(tk, comp.Status)).SingleLine().Shrink(0)
		})
		if comp.Detail != "" || comp.Path != "" {
			detail := comp.Detail
			if comp.Path != "" {
				if detail != "" {
					detail += " · "
				}
				detail += comp.Path
			}
			mui.Text(c, detail).FontSize(11).TextColor(tk.TextTertiary)
		}
	})
}

// componentValueText 拼「版本 · 提交 · 构建时间」,缺失字段明示。
func componentValueText(comp app.ComponentVersion) string {
	version := comp.Version
	if version == "" {
		version = "未知版本"
	}
	commit := comp.Commit
	if commit == "" {
		commit = "无提交"
	}
	s := version + " · " + commit
	if comp.BuildTime != "" {
		s += " · " + comp.BuildTime
	}
	return s
}

func componentStatusColor(tk *theme.Tokens, s app.ComponentStatus) mui.Color {
	switch {
	case s == app.ComponentOK:
		return tk.Success
	case s.Bad():
		return tk.Error
	default:
		return tk.TextTertiary
	}
}

// pluginsCountText 是 plugins/ 目录计数一行。
func pluginsCountText(rep *app.ComponentReport) string {
	if rep == nil || !rep.PluginsFound {
		return "plugins/ 未找到(需与 exe 同目录配套)"
	}
	return "plugins/ " + strconv.Itoa(rep.Plugins) + " 个插件目录 · " + rep.PluginsDir
}
