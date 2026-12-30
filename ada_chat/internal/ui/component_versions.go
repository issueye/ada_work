package ui

// 全局 footer + 五件套版本检测:桌面与 ada 运行时版本常驻窗口底部
// (替代侧栏版本行,侧栏不再重复),不一致/缺失/旧版未报告时警告态,
// 点开单层弹窗看五件明细与换新指引。检测在启动后异步跑一次
// (app.ProbeComponents 逐件 --version),连接中的机器人再以 hello
// 报告的运行时提交复核——文件同批但旧进程还在跑同样要明示。
// footer 只留版本+五件同批:上下文在输入框内右下,缓存命中在
// 汇报用量行,不再在框下/footer 重复。

import (
	"github.com/egoist/mygo/style"
	"strconv"
	"strings"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"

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

// robotPolicyIssues 是当前机器人三插件降级明细(批2):footer 只核
// 二进制提交核不到 preset/plugins 过期,这里按实际装载/preset
// 预测逐项点名失去什么,进版本弹窗明细与 footer 警告。
func (u *UI) robotPolicyIssues() []string {
	if u.App == nil {
		return nil
	}
	var bot *app.Bot
	if s := u.App.Current(); s != nil {
		bot = u.botForSession(s)
	}
	if bot == nil {
		return nil
	}
	if notice := u.App.RobotPolicyStatusFor(bot).NoticeText(); notice != "" {
		return []string{bot.Name + "：" + notice}
	}
	return nil
}

// footerWarning 是 footer 右侧警告文案;空表示无警告。
// 多类问题同时发生时合并计数逐项点名(UED 批3):旧
// preset+旧运行时同批过期时,降级不再被运行时不一致
// 单槽遮蔽到点开弹窗才看得见。
func (u *UI) footerWarning() string {
	var parts []string
	if issues := u.connectedRuntimeIssues(); len(issues) > 0 {
		parts = append(parts, "已连接运行时不一致")
	}
	if issues := u.robotPolicyIssues(); len(issues) > 0 {
		parts = append(parts, "机器人模式降级")
	}
	if rep := u.compReport; rep != nil {
		if rt := rep.Runtime(); rt != nil && rt.Status.Bad() {
			switch rt.Status {
			case app.ComponentMissing:
				parts = append(parts, "ada 运行时缺失")
			case app.ComponentUnknown:
				parts = append(parts, "ada 运行时未报告提交")
			default:
				parts = append(parts, "ada 运行时与桌面不一致")
			}
		} else if bad := rep.BadComponents(); len(bad) > 0 {
			parts = append(parts,
				"配套件不一致 "+strconv.Itoa(len(bad))+" 件")
		}
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0] + "，点击查看"
	default:
		return strconv.Itoa(len(parts)) + " 项需处理：" +
			strings.Join(parts, " · ") + "，点击查看"
	}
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
func (u *UI) componentDialog(c *hostui.Context, tk *theme.Tokens) {
	if u.compDialogUp {
		u.ensureComponentProbe(false)
		u.compDialogContentPush(c, tk)
	}
	u.modalPush(c, "component-versions", &u.compDialogUp, modalSpec{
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

func componentStatusColor(tk *theme.Tokens, s app.ComponentStatus) style.Color {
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
