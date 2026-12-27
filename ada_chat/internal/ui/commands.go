package ui

// commands.go 是输入区「+」指令面板:附件图标旁的加号点开单层浮层,
// 列出可扩展注册的指令。首个指令「摘要(压缩当前会话)」在当前会话
// 里压缩较早历史(见 app/commands.go),不新开旁聊;面板只负责选择
// 与触发,执行状态与结果在当前会话的摘要卡上看,可撤销/查看原文。

import (
	"fmt"
	"strings"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/markdown"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/kit"
	"github.com/Cyenoch/mygoicons/lucide"
)

// composerCommand 是一条可注册指令。内置指令往 composerCommands
// 里加一项即可;插件指令经 command 槽位声明(见 plugins.Host.
// CommandEntries),面板统一画、统一键盘/鼠标/窄窗行为。
type composerCommand struct {
	ID    string
	Label string
	Desc  string
	Icon  *mui.SVG
	Run   func(c *mui.Context)
}

// runSummaryCommand 触发当前会话摘要压缩并 toast 明示结果：指令
// 面板与上下文提示行「摘要压缩」直达共用一份，不各写一份口径。
func (u *UI) runSummaryCommand(c *mui.Context) {
	s := u.App.Current()
	if s == nil {
		feedback.ShowToast(c, feedback.ToastProps{Title: "当前没有会话", Type: feedback.ToastInfo})
		return
	}
	m, err := u.App.RunCompactCommand(s.ID)
	if err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "无法压缩", Description: err.Error(), Type: feedback.ToastError,
		})
		return
	}
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "摘要生成中",
		Description: fmt.Sprintf("将把较早 %d 条替换为摘要，保留最近 %d 条；成功前原文不动。",
			m.Compact.OriginalCount, m.Compact.KeptCount),
		Type: feedback.ToastInfo,
	})
}

func (u *UI) composerCommands() []composerCommand {
	cmds := []composerCommand{
		{
			ID: "summary", Label: "摘要（压缩当前会话）", Desc: "把较早历史压缩成摘要，保留最近消息与 plan",
			Icon: lucide.ScrollText(),
			Run:  func(c *mui.Context) { u.runSummaryCommand(c) },
		},
	}
	// 插件指令追加在内置指令之后：顺序由宿主定（内置在前、插件按
	// order/id），插件不能改序；说明行带来源插件，用户能分辨是谁
	// 的指令。执行状态明示：回调失败报错误 toast，成功报已触发，
	// 后续结果由插件自己的界面/收件箱反馈，不静默。
	if u.Plugins != nil {
		for _, entry := range u.Plugins.CommandEntries() {
			entry := entry
			desc := entry.Desc
			if desc != "" {
				desc += " · "
			}
			desc += "插件 " + entry.PluginID
			cmds = append(cmds, composerCommand{
				ID:    "plugin:" + entry.PluginID + "/" + entry.Component,
				Label: entry.Label, Desc: desc,
				Icon: lucide.Puzzle(),
				Run: func(c *mui.Context) {
					if err := u.Plugins.ActivateCommand(entry); err != nil {
						feedback.ShowToast(c, feedback.ToastProps{
							Title:       "指令「" + entry.Label + "」触发失败",
							Description: err.Error(), Type: feedback.ToastError,
						})
						return
					}
					feedback.ShowToast(c, feedback.ToastProps{
						Title:       "已触发指令「" + entry.Label + "」",
						Description: "已交给插件 " + entry.PluginID + "，执行结果看插件界面或收件箱。",
						Type:        feedback.ToastInfo,
					})
				},
			})
		}
	}
	return cmds
}

// commandButton 是附件图标旁的「+」:点开/收起指令面板。
func (u *UI) commandButton(c *mui.Context) {
	if kit.ActionIcon(c, lucide.Plus(), action.ActionIconProps{Size: theme.Small, Title: "指令"}).Clicked() {
		u.cmdPanelUp = !u.cmdPanelUp
		u.cmdSel = 0
		u.cmdFocusPending = u.cmdPanelUp
		c.Invalidate()
	}
}

// commandPanel 是指令浮层:贴在输入卡片上方左对齐,单层,不弹窗套弹窗。
// 键盘:上下选择、回车执行、Esc 关闭(焦点在选中行上,回车即点它)。
func (u *UI) commandPanel(c *mui.Context, tk *theme.Tokens) {
	cmds := u.composerCommands()
	if u.cmdSel >= len(cmds) {
		u.cmdSel = len(cmds) - 1
	}
	if u.cmdSel < 0 {
		u.cmdSel = 0
	}
	panel := mui.Column(c).Width(300).MaxWidthPercent(92).AlignSelf(mui.Start).
		Padding(spaceSM).Gap(2).Radius(6).
		Background(tk.BgElevated).Border(1, tk.Border)
	// 面板开着时上下/Esc 由面板接管,不落到输入框移光标。
	switch {
	case panel.OverlayShortcut(0, mui.KeyEscape), c.Shortcut(0, mui.KeyEscape):
		u.cmdPanelUp = false
		c.Invalidate()
		return
	case c.Shortcut(0, mui.KeyDown):
		if u.cmdSel < len(cmds)-1 {
			u.cmdSel++
			u.cmdFocusPending = true
			c.Invalidate()
		}
	case c.Shortcut(0, mui.KeyUp):
		if u.cmdSel > 0 {
			u.cmdSel--
			u.cmdFocusPending = true
			c.Invalidate()
		}
	}
	panel.Children(func() {
		mui.Text(c, "指令").FontSize(11).TextColor(tk.TextTertiary).
			Padding(spaceXS, spaceMD, spaceXS, spaceMD)
		for i, cmd := range cmds {
			i, cmd := i, cmd
			row := mui.ButtonBase(c).Label(cmd.Label).Row().AlignItems(mui.Center).
				Gap(spaceMD).Padding(spaceMD, spaceMD).Radius(6).Cursor(mui.CursorPointer)
			if i == u.cmdSel || row.Hovered() {
				row.Background(design.SelectedSurface(tk))
			}
			if i == u.cmdSel && u.cmdFocusPending {
				row.Focus()
				u.cmdFocusPending = false
			}
			row.Children(func() {
				mui.Icon(c, cmd.Icon).FontSize(15).TextColor(tk.TextSecondary).Shrink(0)
				mui.Column(c).Gap(1).Grow(1).Basis(0).MinWidth(0).Children(func() {
					mui.Text(c, cmd.Label).FontSize(13).TextColor(tk.Text).SingleLine()
					mui.Text(c, cmd.Desc).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
				})
			})
			if row.Clicked() {
				u.cmdPanelUp = false
				cmd.Run(c)
				c.Invalidate()
			}
		}
		mui.Text(c, "↑↓ 选择 · Enter 执行 · Esc 关闭").FontSize(11).TextColor(tk.TextQuaternary).
			Padding(spaceXS, spaceMD, spaceXS, spaceMD)
	})
}

// compactCard 画「摘要（压缩当前会话）」的摘要卡：生成中明示将
// 替换多少条、保留什么、成功前原文不动；完成后摘要正文 + 查看
// 原文/撤销压缩；失败明示原文未改动并可原地重试。单层内联展开，
// 不弹窗。
func (u *UI) compactCard(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	info := m.Compact
	if info == nil {
		return
	}
	// 摘要条单行 muted(深色设计稿):面板一档底+发丝边框,标题与
	// 查看原文/撤销同行,摘要正文在条下,不再整卡抬升面抢层级。
	card := mui.Column(c).Gap(spaceMD).Padding(space10, 14).Radius(6).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary)
	card.Children(func() {
		title := ""
		switch info.State {
		case app.CompactRunning:
			title = fmt.Sprintf("摘要（压缩当前会话）生成中：将把较早 %d 条替换为摘要，保留最近 %d 条原文与 plan/契约；生成成功前原文不动",
				info.OriginalCount, info.KeptCount)
		case app.CompactDone:
			title = fmt.Sprintf("已压缩：较早 %d 条 → 摘要 · 保留最近 %d 条原文 · plan/契约未动",
				info.OriginalCount, info.KeptCount)
		default:
			title = "摘要压缩失败，原文未改动"
			if info.Error != "" {
				title += "：" + info.Error
			}
		}
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			mui.Icon(c, lucide.ScrollText()).FontSize(14).TextColor(tk.TextTertiary).Shrink(0)
			mui.Text(c, title).FontSize(12).TextColor(tk.TextSecondary).
				SingleLine().Grow(1).Basis(0).MinWidth(0)
			if info.State == app.CompactDone && len(info.Original) > 0 {
				label := fmt.Sprintf("查看原文（%d 条）", len(info.Original))
				if u.compactOpen[m.ID] {
					label = "收起原文"
				}
				if plainTextButton(c, tk, label).Clicked() {
					if u.compactOpen == nil {
						u.compactOpen = map[int]bool{}
					}
					u.compactOpen[m.ID] = !u.compactOpen[m.ID]
					c.Invalidate()
				}
				if plainTextButton(c, tk, "撤销压缩").Clicked() {
					// 列表构建中改消息：等本帧建完再撤销（同 messageActions）。
					u.pending = func() {
						if err := u.App.UndoCompact(s.ID, m.ID); err != nil {
							feedback.ShowToast(c, feedback.ToastProps{
								Title: "无法撤销压缩", Description: err.Error(), Type: feedback.ToastError,
							})
							return
						}
						feedback.ShowToast(c, feedback.ToastProps{
							Title: "已撤销压缩", Description: "原文已恢复，下一轮按恢复后的记录续接。", Type: feedback.ToastSuccess,
						})
					}
				}
			}
		})
		if strings.TrimSpace(m.Text) != "" {
			markdownView(c, m.Text, markdown.MarkdownProps{Variant: markdown.Chat})
		}
		switch info.State {
		case app.CompactDone:
			if u.compactOpen[m.ID] {
				mui.Column(c).Gap(spaceMD).Padding(spaceMD, spaceLG).Radius(6).
					Background(design.SelectedSurface(tk)).Children(func() {
					for _, orig := range info.Original {
						if orig == nil {
							continue
						}
						role := "助手"
						if orig.Role == app.RoleUser {
							role = "用户"
						}
						text := strings.TrimSpace(orig.Text)
						if orig.Report != nil && strings.TrimSpace(orig.Report.Conclusion) != "" {
							text = strings.TrimSpace(orig.Report.Conclusion)
						}
						if text == "" {
							text = "（无正文）"
						}
						mui.Text(c, role+"："+app.Clip(text, 600)).FontSize(12).TextColor(tk.TextTertiary)
					}
				})
			}
		case app.CompactFailed:
			if plainTextButton(c, tk, "重新压缩").Clicked() {
				u.pending = func() {
					if _, err := u.App.RunCompactCommand(s.ID); err != nil {
						feedback.ShowToast(c, feedback.ToastProps{
							Title: "无法压缩", Description: err.Error(), Type: feedback.ToastError,
						})
					}
				}
			}
		}
	})
}
