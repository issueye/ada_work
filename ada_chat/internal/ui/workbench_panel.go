package ui

// workbench_panel.go 是任务工作台只读浮层（记忆批 D 可发现性）：
// 顶栏「工作台」展开，消息区右上浮卡内按四文件页签只读查看
// plan/notes/errors/deliverable。只读不编辑——plan 是宿主快照、
// notes/errors 是模型工作记忆，改动走对话；弹窗深度 0（浮层
// 页内展开）。中性灰阶、发丝边框，与任务浮层同口径。

import (
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"

	"ada_chat/internal/design"
)

// workbenchPanelWidth 与任务浮层同宽，窄窗不挤正文（浮层覆盖）。
const workbenchPanelWidth float32 = 360

// workbenchPanel 画工作台只读浮层；未展开/当前会话无工作台不画。
func (u *UI) workbenchPanel(c *mui.Context, tk *theme.Tokens) {
	if !u.workbenchOpen {
		return
	}
	s := u.App.Current()
	if s == nil || !u.App.HasTaskWorkbench(s.BotID, s.ID) {
		return
	}
	files := u.App.ReadTaskWorkbench(s.BotID, s.ID)
	if u.workbenchFile == "" && len(files) > 0 {
		u.workbenchFile = files[0].Name
	}
	panel := mui.Column(c).Width(workbenchPanelWidth).MaxWidthPercent(92).
		Gap(spaceSM).Shrink(0).Padding(spaceLG).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary).
		Radius(design.RadiusDialog).
		Attach(mui.AnchorTopRight, mui.AnchorTopRight).
		Top(chatOverlayTopMargin).Right(chatOverlayRightMargin).ZIndex(3)
	panel.Children(func() {
		mui.Row(c).AlignItems(mui.Center).Gap(spaceSM).Children(func() {
			mui.Text(c, "任务工作台（只读）").FontSize(fontCaption).
				FontWeight(600).TextColor(tk.Text).Grow(1).Basis(0).MinWidth(0)
			if plainTextButton(c, tk, "关闭").Clicked() {
				u.workbenchOpen = false
			}
		})
		// 四文件页签：纯文字钮，选中态提亮，不用强调色块。
		mui.Row(c).Gap(spaceXS).AlignItems(mui.Center).Children(func() {
			for _, f := range files {
				name := f.Name
				label := name
				if !f.Exists {
					label = name + "（缺失）"
				}
				btn := plainTextButton(c, tk, label)
				if name == u.workbenchFile {
					btn.Background(design.SelectedSurface(tk))
				}
				if btn.Clicked() {
					u.workbenchFile = name
					c.Invalidate()
				}
			}
		})
		for _, f := range files {
			if f.Name != u.workbenchFile {
				continue
			}
			content := f.Content
			if !f.Exists {
				content = "（文件不存在：工作台目录在，但这个文件还没生成或已被删）"
			} else if content == "" {
				content = "（空文件）"
			}
			mui.Scroll(c).Height(320).Shrink(0).MinHeight(0).Children(func() {
				mui.Text(c, content).FontSize(fontCaption).
					TextColor(tk.TextSecondary).LineHeight(1.5)
			})
		}
		mui.Text(c, "plan 为宿主快照勿手改；过程笔记在 notes/errors，产物证据在 deliverable。").
			FontSize(11).TextColor(tk.TextQuaternary)
	})
}
