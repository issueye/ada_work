package ui

// 指令面板真保留式(批 E 第三轮):「+」按钮与单层浮层脱旧对账,
// 键盘上下/Esc 仍由 宿主帧 Shortcut 接管(面板开着时不落到
// 输入框),选中行焦点经 Effect 跟随,回车即点选中行。指令
// 注册与执行仍在 commands.go。

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type cmdItem struct {
	ID, Label, Desc, Icon string
	Selected              bool
}

type commandsSnapshot struct {
	Items        []cmdItem
	FocusPending bool
}

type commandsBridge struct {
	*rkit.Bridge[commandsSnapshot]
	hostCtx *hostui.Context
	rows    map[string]ui.Element
}

func (u *UI) commandsBridge() *commandsBridge {
	if u.commandsRetained == nil {
		u.commandsRetained = &commandsBridge{Bridge: rkit.NewBridge[commandsSnapshot]()}
	}
	return u.commandsRetained
}

// commandButtonView 是附件旁的「+」:点开/收起指令面板。
// 由输入区 retained 子树直接挂载(批 E 第五轮)。
func (u *UI) commandButtonView() {
	br := u.commandsBridge()
	el := rkit.IconButtonEl(br.Tk, lucide.Plus(), "指令", false, func() {
		u.cmdPanelUp = !u.cmdPanelUp
		u.cmdSel = 0
		u.cmdFocusPending = u.cmdPanelUp
		br.hostCtx.Invalidate()
	})
	// 面板开着时焦点可能还停在「+」上(选中行首帧聚焦未必
	// 落稳):此时回车应执行选中指令,而不是把「+」再点一次关掉。
	el.OnKey(func(ev ui.KeyEvent) bool {
		if u.cmdPanelUp && ev.Key == ui.KeyEnter && ev.Mods == 0 {
			u.executeSelectedCommand(br.hostCtx)
			return true
		}
		return false
	})
}

// executeSelectedCommand 执行当前选中的指令并关面板。
func (u *UI) executeSelectedCommand(c *hostui.Context) {
	cmds := u.composerCommands()
	if u.cmdSel < 0 || u.cmdSel >= len(cmds) {
		return
	}
	cmd := cmds[u.cmdSel]
	u.cmdPanelUp = false
	u.cmdFocusPending = false
	cmd.Run(c)
	if c != nil {
		c.Invalidate()
	}
}

func (br *commandsBridge) snapOrEmpty() *commandsSnapshot {
	if v := br.Snap.Peek(); v != nil {
		return v
	}
	return &commandsSnapshot{}
}

// prepareCommands 在 宿主帧处理指令面板键盘接管并推送快照:
// 面板开着时上下/Esc 由面板接管,不落到输入框移光标。
func (u *UI) prepareCommands(c *hostui.Context, tk *theme.Tokens) {
	br := u.commandsBridge()
	br.hostCtx = c
	if !u.cmdPanelUp {
		br.Push(br.snapOrEmpty(), tk)
		return
	}
	cmds := u.composerCommands()
	if u.cmdSel >= len(cmds) {
		u.cmdSel = len(cmds) - 1
	}
	if u.cmdSel < 0 {
		u.cmdSel = 0
	}
	switch {
	case c.Shortcut(0, ui.KeyEnter):
		// 面板开着时回车执行选中指令,不落到输入框发送/换行;
		// 焦点跟随只是视觉与读屏辅助,不作执行前提。
		if u.cmdSel >= 0 && u.cmdSel < len(cmds) {
			u.executeSelectedCommand(c)
			br.Push(br.snapOrEmpty(), tk)
			return
		}
	case c.Shortcut(0, ui.KeyEscape):
		u.cmdPanelUp = false
		c.Invalidate()
		br.Push(br.snapOrEmpty(), tk)
		return
	case c.Shortcut(0, ui.KeyDown):
		if u.cmdSel < len(cmds)-1 {
			u.cmdSel++
			u.cmdFocusPending = true
			c.Invalidate()
		}
	case c.Shortcut(0, ui.KeyUp):
		if u.cmdSel > 0 {
			u.cmdSel--
			u.cmdFocusPending = true
			c.Invalidate()
		}
	}
	snap := &commandsSnapshot{FocusPending: u.cmdFocusPending}
	for i, cmd := range cmds {
		icon := "plugin"
		if cmd.ID == "summary" {
			icon = "summary"
		}
		snap.Items = append(snap.Items, cmdItem{
			ID: cmd.ID, Label: cmd.Label, Desc: cmd.Desc, Icon: icon,
			Selected: i == u.cmdSel,
		})
	}
	br.Push(snap, tk)
}

// commandPanelView 是指令浮层本体:贴在输入卡片上方左对齐,
// 单层,不弹窗套弹窗。由输入区浮动层直接挂载。
func (u *UI) commandPanelView() {
	br := u.commandsBridge()
	ui.Box().Style(s.Width(300), s.MaxWidth(s.Percent(92)),
		s.AlignSelf(s.Start)).Children(func() {
		br.Builds++
		br.view(u)
		// 面板行建完后再聚焦选中行:行内 Effect 在 Show 分支
		// 首建时可能早于元素入树,焦点会落回「+」按钮,回车
		// 只会把面板关掉而不执行指令。
		ui.Effect(func() {
			v := br.Snap.Get()
			if v == nil || !v.FocusPending {
				return
			}
			for _, it := range v.Items {
				if it.Selected {
					if row, ok := br.rows[it.ID]; ok {
						row.Focus()
						u.cmdFocusPending = false
					}
				}
			}
		})
	})
}

func (br *commandsBridge) view(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(spaceSM), s.Gap(2), s.Radius(6),
		s.Justify(s.Start), s.AlignContent(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgElevated),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.Border),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Text("指令").Style(s.FontSize(12),
			s.Padding(style.Pad(spaceXS, spaceMD, spaceXS, spaceMD)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.For(func() []cmdItem {
			if v := br.Snap.Get(); v != nil {
				return v.Items
			}
			return nil
		}, func(it cmdItem) string { return it.ID }, func(it cmdItem) {
			icon := lucide.Puzzle()
			if it.Icon == "summary" {
				icon = lucide.ScrollText()
			}
			row := rkit.FocusRing(ui.ButtonBase()).Label(it.Label).
				OnClick(func() {
					u.cmdPanelUp = false
					for _, cmd := range u.composerCommands() {
						if cmd.ID == it.ID {
							cmd.Run(br.hostCtx)
							break
						}
					}
					br.hostCtx.Invalidate()
				})
			if br.rows == nil {
				br.rows = map[string]ui.Element{}
			}
			br.rows[it.ID] = row
			row.Style(
				s.Width(s.Fill), s.Gap(spaceMD),
				s.Padding(style.Pad(spaceMD, spaceMD)), s.Radius(6),
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Justify(s.Start), s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if it.Selected {
						return s.Background(design.SelectedSurface(t))
					}
					return s.Hover(s.Background(design.SelectedSurface(t)))
				}),
			).Children(func() {
				ui.Icon(icon).Style(s.Width(15), s.Height(15), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0),
					s.Justify(s.Start)).Children(func() {
					ui.Text(it.Label).Style(s.FontSize(13), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					ui.Text(it.Desc).Style(s.FontSize(12), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				})
			})
			if it.Selected {
				if v := br.Snap.Peek(); v != nil && v.FocusPending {
					row.Focus()
				}
			}
		})
		ui.Text("↑↓ 选择 · Enter 执行 · Esc 关闭").Style(s.FontSize(12),
			s.Padding(style.Pad(spaceXS, spaceMD, spaceXS, spaceMD)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextQuaternary }))
	})
}
