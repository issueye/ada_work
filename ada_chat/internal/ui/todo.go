package ui

import (
	"strconv"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// todoPanel 显示 agent 当前的任务计划,位于右侧信息栏的「能力」浮窗上方。
//
// 它与能力浮窗同宽(同一套卡片表面:圆角/边框/阴影/悬浮底色)、同样的标题行
// (图标 + 标题 + 进度 + 折叠箭头)与同样的列表排版;默认展开,用户折叠后按会话
// 记住状态,折叠时只留一条写着「任务 1/3」的窄条。
func (u *UI) todoPanel(c *mui.Context, tk *theme.Tokens) {
	s := u.App.Current()
	if s == nil || s.Todo == nil || len(s.Todo.Steps) == 0 {
		return
	}
	todo := s.Todo
	done, total := todo.Counts()
	if !*u.todoOpenState(s.ID) {
		u.todoChip(c, tk, todo, done, total, s.ID)
		return
	}
	edge := tk.Border
	if tk.Dark {
		edge = tk.BorderSecondary
	}
	card := mui.Column(c).Width(sidePanelWidth).Radius(tk.BorderRadiusLG).Border(1, edge).
		Background(tk.BgElevated).Clip().
		Shadow(0, 1, 2, 0, mui.RGBA(0, 0, 0, 0.04)).
		Shadow(0, 12, 32, 0, mui.RGBA(0, 0, 0, 0.08))
	card.Children(func() {
		head := mui.ButtonBase(c).Label("任务").Row().FillWidth().Padding(9, 10, 9, 10).Gap(6).
			AlignItems(mui.Center).Cursor(mui.CursorPointer)
		if head.Hovered() {
			head.Background(tk.FillTertiary)
		}
		head.Children(func() {
			mui.Icon(c, lucide.ListTodo()).FontSize(14).TextColor(tk.TextSecondary)
			mui.Text(c, "任务").FontSize(12).FontWeight(600).TextColor(tk.TextSecondary)
			if todo.Title != "" {
				mui.Text(c, todo.Title).FontSize(12).TextColor(tk.TextTertiary).
					SingleLine().Grow(1).MinWidth(0)
			} else {
				mui.Spacer(c)
			}
			display.Tag(c, strconv.Itoa(done)+"/"+strconv.Itoa(total), display.TagProps{
				Variant: display.TagBorderless, Color: todoProgressColor(todo, done, total), Size: theme.Small,
			})
			mui.Icon(c, lucide.ChevronDown()).FontSize(12).TextColor(tk.TextTertiary).Rotate(180)
		})
		if head.Clicked() {
			*u.todoOpenState(s.ID) = false
		}
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Scroll(c).MaxHeight(200).MaxWidthPercent(100).Children(func() {
			mui.Column(c).Padding(2, 8, 8, 8).Gap(6).Children(func() {
				for _, step := range todo.Steps {
					todoRow(c, tk, step)
				}
			})
		})
	})
}

// todoChip 是任务面板收缩后的窄条:只留「任务 1/3」,点开恢复完整面板。
func (u *UI) todoChip(c *mui.Context, tk *theme.Tokens, todo *app.Todo, done, total, sessionID int) {
	b := mui.ButtonBase(c).Label("任务").Row().Padding(6, 10).Gap(6).AlignItems(mui.Center).
		Cursor(mui.CursorPointer)
	bg := tk.BgElevated
	if b.Hovered() {
		bg = tk.FillTertiary
	}
	b.Background(bg).Border(1, tk.BorderSecondary).Radius(tk.BorderRadiusLG)
	b.Children(func() {
		mui.Icon(c, lucide.ListTodo()).FontSize(13).TextColor(tk.TextSecondary)
		display.Text(c, "任务", display.TextProps{Type: display.TextSecondary, FontSize: 11})
		display.Tag(c, strconv.Itoa(done)+"/"+strconv.Itoa(total), display.TagProps{
			Variant: display.TagBorderless, Color: todoProgressColor(todo, done, total), Size: theme.Small,
		})
	})
	hint := "点开查看任务步骤"
	if todo.Title != "" {
		hint = todo.Title + " · " + hint
	}
	overlay.Tooltip(c, b, hint, overlay.TooltipProps{})
	if b.Clicked() {
		*u.todoOpenState(sessionID) = true
	}
}

// todoProgressColor 按进度选 tag 颜色:全部完成绿、有进行中蓝、其余灰。
func todoProgressColor(todo *app.Todo, done, total int) display.TagColor {
	switch {
	case total > 0 && done == total:
		return display.TagSuccess
	case hasInProgress(todo):
		return display.TagProcessing
	}
	return display.TagGray
}

func (u *UI) todoOpenState(sessionID int) *bool {
	if u.todoOpen == nil {
		u.todoOpen = map[int]*bool{}
	}
	if p, ok := u.todoOpen[sessionID]; ok {
		return p
	}
	open := true
	u.todoOpen[sessionID] = &open
	return &open
}

func hasInProgress(todo *app.Todo) bool {
	for _, step := range todo.Steps {
		if step.Status == "in_progress" {
			return true
		}
	}
	return false
}

func todoRow(c *mui.Context, tk *theme.Tokens, step app.TodoStep) {
	icon := lucide.Circle()
	color := tk.TextTertiary
	contentColor := tk.TextSecondary
	switch step.Status {
	case "completed":
		icon = lucide.CheckCircle2()
		color = tk.Success
		contentColor = tk.TextTertiary
	case "in_progress":
		icon = lucide.CircleDot()
		color = tk.Primary
		contentColor = tk.Text
	}
	mui.Row(c).Gap(8).AlignItems(mui.Start).Children(func() {
		mui.Icon(c, icon).FontSize(13).TextColor(color).Margin(1, 0, 0, 0)
		// 与能力浮窗的列表同一个字号与对比度:未开始最淡、完成变灰、进行中最实。
		mui.Text(c, step.Content).FontSize(12).LineHeight(1.45).TextColor(contentColor).
			Grow(1).Basis(0).MinWidth(0)
		if step.Priority == "high" {
			display.Tag(c, "高", display.TagProps{
				Variant: display.TagBorderless, Color: display.TagGold, Size: theme.Small,
			})
		}
	})
}
