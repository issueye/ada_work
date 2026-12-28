package ui

// 全局 footer + 五件套版本检测:桌面与 ada 运行时版本常驻窗口底部
// (替代侧栏版本行,侧栏不再重复),不一致/缺失/旧版未报告时警告态,
// 点开单层弹窗看五件明细与换新指引。检测在启动后异步跑一次
// (app.ProbeComponents 逐件 --version),连接中的机器人再以 hello
// 报告的运行时提交复核——文件同批但旧进程还在跑同样要明示。
// footer 只留版本+五件同批:上下文在输入框内右下,缓存命中在
// 汇报用量行,不再在框下/footer 重复。

import (
	"strconv"
	"strings"

	mui "ada_chat/internal/mui"
	"ada_chat/internal/lobe/theme"

	"ada_chat/internal/app"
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

// componentDialog 是版本详情单层弹窗壳:明细真保留式(见
// component_versions_retained.go)。弹窗深度 1,不再叠确认框。
func (u *UI) componentDialog(c *mui.Context, tk *theme.Tokens) {
	if u.compDialogUp {
		u.ensureComponentProbe(false)
		u.compDialogContentPush(c, tk)
	}
	u.modalRetained(c, "component-versions", &u.compDialogUp, modalSpec{
		Title: "版本检测", Width: 560, NoFooter: true,
	}, func() {
		br := u.compBridge()
		br.Builds++
		br.dialogView(u)
	}, nil, func() {
		u.compDialogUp = false
		c.Invalidate()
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
