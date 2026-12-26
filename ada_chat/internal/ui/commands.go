package ui

// commands.go 是输入区「+」指令面板:附件图标旁的加号点开单层浮层,
// 列出可扩展注册的指令。首个指令「摘要」走旁聊口径(见 app/commands.go),
// 不往主会话塞消息、不污染主线;面板只负责选择与触发,执行状态与
// 结果在切过去的旁聊里看,认可后可带回主会话。

import (
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// composerCommand 是一条可注册指令。新指令往 composerCommands 里加
// 一项即可,面板的键盘/鼠标/窄窗行为自动跟随。
type composerCommand struct {
	ID    string
	Label string
	Desc  string
	Icon  *mui.SVG
	Run   func(c *mui.Context)
}

func (u *UI) composerCommands() []composerCommand {
	return []composerCommand{
		{
			ID: "summary", Label: "摘要", Desc: "在旁聊生成当前会话摘要，不影响主会话",
			Icon: lucide.ScrollText(),
			Run: func(c *mui.Context) {
				s := u.App.Current()
				if s == nil {
					feedback.ShowToast(c, feedback.ToastProps{Title: "当前没有会话", Type: feedback.ToastInfo})
					return
				}
				if _, err := u.App.RunSummaryCommand(s.ID); err != nil {
					feedback.ShowToast(c, feedback.ToastProps{
						Title: "无法生成摘要", Description: err.Error(), Type: feedback.ToastError,
					})
					return
				}
				feedback.ShowToast(c, feedback.ToastProps{
					Title: "摘要生成中", Description: "已切到旁聊，完成后可带回主会话。", Type: feedback.ToastInfo,
				})
			},
		},
	}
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
