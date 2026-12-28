package ui

// 对话标题栏真保留式(批 E 第五轮):标题+模式标识+置顶标签+
// 灰字副标题+元信息一行+对话|看板分段+任务/回顾下拉+
// 检查器开关+对话菜单(任务/回顾移出抽屉进 header 下拉;
// header_action 插件槽在检查器运行页签)。宿主帧只折算
// 快照推送;动作回调宿主原有方法,下拉/菜单单层 Popover
// (深度 1),不弹窗套弹窗。窄窗 header 两行:标题行+动作行。

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// headerChipSnap 是标题行里的一枚小标签(置顶等)。
type headerChipSnap struct {
	Label string
	Icon  string
	Tip   string
	Gold  bool
}

// headerActionSnap 是顶栏一枚纯文字动作(收敛后只剩检查器
// 开关)。Badge 非空时在文字后画计数徽标(BadgeTone 同汇报
// 色调:0 靛蓝活跃/1 琥珀待核对/2 红验证失败),警告不藏
// 进检查器。Tip 是口径说明,Selected 是检查器开着的选中态。
type headerActionSnap struct {
	Key       string
	Label     string
	Badge     string
	BadgeTone int
	Tip       string
	Selected  bool
}

type chatHeaderSnapshot struct {
	SessionID    int
	BotID        int
	Title        string
	Subtitle     string
	ShowSubtitle bool
	ModeLabel    string
	// ShowBoard:「对话|看板」分段切换(无机器人会话不展示);
	// Inspector 是检查器开关(徽标汇总活跃/异常)。Narrow 时
	// header 两行(标题行+动作行)。
	ShowBoard bool
	Narrow    bool
	Inspector headerActionSnap
	// ShowTask/ShowReview:任务/回顾下拉(任务绑定机器人或
	// 有计划时展示,回顾绑定机器人时展示;均移出抽屉)。
	// TaskLabel 带进度「任务 2/3」;TodoCard/ReviewCard 表示
	// overlay 槽任务卡/回顾卡在槽,下拉只由卡呈现,宿主
	// 计划步骤/回顾行兜底。
	ShowTask    bool
	ShowReview  bool
	TaskLabel   string
	HasPlan     bool
	PlanTitle   string
	PlanDone    int
	PlanTotal   int
	PlanSteps   []inspectorStepSnap
	TodoCard    bool
	ReviewCard  bool
	ReviewLines []string
	Chips       []headerChipSnap
	MetaLine    string
	Menu        []menuItemSnap
}

type chatHeaderBridge struct {
	*rkit.Bridge[chatHeaderSnapshot]
	hostCtx *hostui.Context
}

func (u *UI) chatHeaderBridge() *chatHeaderBridge {
	if u.chatHeaderRetained == nil {
		u.chatHeaderRetained = &chatHeaderBridge{
			Bridge: rkit.NewBridge[chatHeaderSnapshot](),
		}
	}
	return u.chatHeaderRetained
}

func (br *chatHeaderBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

func (br *chatHeaderBridge) snap() *chatHeaderSnapshot { return br.Snap.Peek() }

// plainTextButtonRetained 是顶栏纯文字动作的 retained 形态:
// 无描边盒子,悬停一档灰底,圆角 6(plainTextButton 对应件)。
func plainTextButtonRetained(tk *ui.Signal[*theme.Tokens], label string, onClick func()) {
	plainTextButtonRetainedState(tk, label, false, onClick)
}

func plainTextButtonRetainedState(tk *ui.Signal[*theme.Tokens], label string, selected bool, onClick func()) {
	ui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.MinHeight(26), s.PaddingX(spaceLG), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if selected {
				return s.Of(s.Background(design.SelectedSurface(t)),
					s.TextColor(t.TextSecondary))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.Hover(s.Background(design.HoverSurface(t))))
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true))
	})
}

// menuButtonRetained 是图标触发的单层菜单浮层(kit.MenuButton
// 对应件):点触发钮展开,点项执行并收起,点外/Esc 关闭。
// items 在绑定里读快照折算,菜单开着时项变化只重建面板行。
// headerActionButtonRetained 是顶栏动作钮:纯文字+可选异常
// 徽标(计数小 pill,琥珀/红),无徽标与 plainTextButton 同形。
func headerActionButtonRetained(tk *ui.Signal[*theme.Tokens],
	a headerActionSnap, onClick func()) {
	label := a.Label
	if a.Badge != "" && a.BadgeTone > 0 {
		label = a.Label + "（" + a.Badge + " 项异常）"
	} else if a.Badge != "" {
		label = a.Label + "（" + a.Badge + " 个活跃）"
	}
	tip := label
	if a.Tip != "" {
		tip = a.Tip
	}
	ui.ButtonBase().Label(label).Tooltip(tip).OnClick(onClick).Style(
		s.MinHeight(26), s.PaddingX(spaceLG), s.Radius(6), s.NoShrink(true),
		s.Gap(spaceSM),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if a.Selected {
				return s.Of(s.Background(design.SelectedSurface(t)),
					s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.Hover(s.Background(design.HoverSurface(t))))
		}),
	).Children(func() {
		ui.Text(a.Label).Style(s.FontSize(13), s.SingleLine(true))
		if a.Badge != "" {
			ui.Box().Style(s.MinWidth(16), s.Height(16), s.Radius(8),
				s.PaddingX(4), s.NoShrink(true),
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					bg, fg := t.PrimaryBg, t.PrimaryText
					if a.BadgeTone == 1 {
						bg, fg = t.WarningBg, t.WarningText
					}
					if a.BadgeTone >= 2 {
						bg, fg = t.ErrorBg, t.ErrorText
					}
					return s.Of(s.Background(bg), s.TextColor(fg))
				})).Children(func() {
				ui.Text(a.Badge).Style(s.FontSize(11),
					s.FontWeight(s.Weight(600)), s.SingleLine(true))
			})
		}
	})
}

// headerSegmentRetained 是「对话|看板」分段切换:外框发丝线
// 圆角 6,对话选中态灰底(本页),看板点击进看板页。
func (br *chatHeaderBridge) headerSegmentRetained(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.Row().Style(
		s.NoShrink(true), s.Radius(6), s.Padding(2), s.Gap(2),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		for _, seg := range []struct {
			label    string
			selected bool
		}{{"对话", true}, {"看板", false}} {
			seg := seg
			ui.ButtonBase().Label(seg.label).OnClick(func() {
				if !seg.selected {
					u.chatHeaderAction("board")
					br.inv()
				}
			}).Style(
				s.MinHeight(24), s.PaddingX(spaceLG), s.Radius(5),
				s.NoShrink(true), s.Direction(s.Horizontal),
				s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if seg.selected {
						return s.Of(
							s.Background(design.SelectedSurface(t)),
							s.TextColor(t.Text),
							s.BorderWidth(style.Pad(1)),
							s.BorderColor(t.BorderSecondary),
							s.BorderStyle(s.Solid))
					}
					return s.Of(s.TextColor(t.TextSecondary),
						s.Hover(s.Background(design.HoverSurface(t))))
				}),
			).Children(func() {
				ui.Text(seg.label).Style(s.FontSize(13),
					s.SingleLine(true), s.Dynamic(func() s.Attr {
						if seg.selected {
							return s.FontWeight(s.Weight(600))
						}
						return s.Attr{}
					}))
			})
		}
	})
}

func menuButtonRetained(tk *ui.Signal[*theme.Tokens], triggerLabel string,
	triggerIcon *ui.SVG, items func() []menuItemSnap, onPick func(string)) {
	open := ui.NewSignal(false)
	trigger := rkit.IconButtonEl(tk, triggerIcon, triggerLabel, false, func() {
		open.Set(!open.Peek())
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Role(ui.RoleMenu).Style(
			s.Radius(8), s.Padding(spaceSM), s.MinWidth(200),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.Shadow(s.BoxShadow{Y: 8, Blur: 24,
						Color: s.Hex("#000000").Alpha(0.18)}))
			}),
		)
		panel.Children(func() {
			ui.Column().Style(s.Gap(2), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.For(items, func(it menuItemSnap) string {
					if it.Divider {
						return "divider:" + it.Key
					}
					return it.Key
				}, func(it menuItemSnap) {
					if it.Divider {
						rkit.Divider(tk)
						return
					}
					menuRowRetained(tk, it, func() {
						open.Set(false)
						onPick(it.Key)
					})
				})
			})
		})
	}, ui.Placement{
		Side: ui.SideBottom, Align: s.End, Offset: 4, EdgeMargin: 8,
		SwallowOutside: true,
	})
}

func menuRowRetained(tk *ui.Signal[*theme.Tokens], it menuItemSnap, onClick func()) {
	el := ui.ButtonBase().Label(it.Label).Role(ui.RoleMenuItem).
		Disabled(it.Disabled)
	if !it.Disabled {
		el.OnClick(onClick)
	}
	el.Style(
		s.Height(32), s.PaddingX(spaceLG), s.Radius(6), s.Gap(spaceLG),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			fg := t.Text
			if it.Danger {
				fg = t.Error
			}
			if it.Disabled {
				fg = t.TextTertiary
			}
			return s.Of(s.TextColor(fg),
				s.Hover(s.Background(t.PrimaryFillQuaternary)))
		}),
	).Children(func() {
		if icon := menuIconSVG(it.Icon); icon != nil {
			ui.Icon(icon).Style(s.Width(15), s.Height(15), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					if it.Danger {
						return t.Error
					}
					return t.TextSecondary
				}))
		}
		ui.Text(it.Label).Style(s.FontSize(13), s.SingleLine(true),
			s.Grow(1), s.MinWidth(0))
	})
}

// menuIconSVG 按名字取菜单图标(与 menuIconsByName 同表,
// retained 菜单行直接画 SVG,不走原生菜单图标)。
func menuIconSVG(name string) *ui.SVG {
	if fn := menuIconsByName[name]; fn != nil {
		return fn()
	}
	return nil
}

func (br *chatHeaderBridge) view(u *UI) {
	br.Builds++
	tk := br.Tk
	// 窄窗 header 两行(标题行+动作行),宽窗一行;结构只随
	// Narrow 切换重建,动作按钮本身走绑定不逐帧重建。
	ui.DynamicOn(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Narrow
	}, func(narrow bool) {
		if narrow {
			ui.Column().Style(
				s.NoShrink(true), s.Width(s.Fill),
				s.Padding(style.Pad(spaceLG, space2XL, spaceSM, space2XL)),
				s.Gap(spaceSM), s.Justify(s.Start),
			).Children(func() {
				br.headerTitleRetained(tk)
				br.headerActionsRetained(u, tk)
			})
			return
		}
		ui.Row().Style(
			s.Height(chatHeaderHeight), s.NoShrink(true), s.Width(s.Fill),
			s.Padding(style.Pad(spaceLG, space2XL)), s.Gap(spaceLG),
			s.Align(s.Center), s.Justify(s.SpaceBetween),
		).Children(func() {
			br.headerTitleRetained(tk)
			br.headerActionsRetained(u, tk)
		})
	})
}

// headerTitleRetained 是标题列:标题+模式+标签+副标题一行,
// 元信息弱化一行。
func (br *chatHeaderBridge) headerTitleRetained(tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceXS),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Title
				}
				return ""
			}).Style(s.FontSize(15), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), s.MaxWidth(560), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.ModeLabel != ""
			}, func() {
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil {
						return v.ModeLabel
					}
					return ""
				}).Style(s.FontSize(12), s.FontWeight(s.Weight(600)),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.PrimaryText
					}))
			})
			ui.For(func() []headerChipSnap {
				if v := br.Snap.Get(); v != nil {
					return v.Chips
				}
				return nil
			}, func(ch headerChipSnap) string { return ch.Label },
				func(ch headerChipSnap) {
					headerChipRetained(tk, ch)
				})
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.ShowSubtitle && v.Subtitle != ""
			}, func() {
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil {
						return v.Subtitle
					}
					return ""
				}).Style(s.FontSize(12), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.MetaLine != ""
		}, func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.MetaLine
				}
				return ""
			}).Style(s.FontSize(10.5), s.SingleLine(true), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
	})
}

// headerActionsRetained 是 header 动作行:对话|看板分段+
// 任务/回顾下拉+检查器开关+··· 菜单。
func (br *chatHeaderBridge) headerActionsRetained(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center),
		s.NoShrink(true)).Children(func() {
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.ShowBoard
		}, func() {
			br.headerSegmentRetained(u, tk)
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.ShowTask
		}, func() {
			br.taskDropdownRetained(u, tk)
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.ShowReview
		}, func() {
			br.reviewDropdownRetained(u, tk)
		})
		ui.DynamicOn(func() string {
			if v := br.Snap.Get(); v != nil {
				a := v.Inspector
				return a.Label + "|" + a.Badge + "|" +
					strconv.Itoa(a.BadgeTone) + "|" + a.Tip +
					"|" + strconv.FormatBool(a.Selected)
			}
			return ""
		}, func(string) {
			if v := br.snap(); v != nil {
				headerActionButtonRetained(tk, v.Inspector, func() {
					u.chatHeaderAction("inspector")
					br.inv()
				})
			}
		})
		menuButtonRetained(tk, "对话操作", lucide.Ellipsis(),
			func() []menuItemSnap {
				if v := br.Snap.Get(); v != nil {
					return v.Menu
				}
				return nil
			}, func(key string) {
				u.conversationMenuAction(br.hostCtx, key)
				br.inv()
			})
	})
}

// headerDropdownRetained 是 header 下拉面板外壳:文字触发钮
// (文案绑定)+单层 Popover 面板(点外/Esc 关闭,不占抽屉)。
func (br *chatHeaderBridge) headerDropdownRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], name string,
	label func() string, panel func()) {
	open := ui.NewSignal(false)
	// 同步开合到宿主:Esc 先关下拉不连带关抽屉。
	ui.DynamicOn(func() bool { return open.Get() },
		func(v bool) {
			if u.headerDropdownsOpen == nil {
				u.headerDropdownsOpen = map[string]bool{}
			}
			if u.headerDropdownsOpen[name] && !v {
				u.headerDropdownClosedAt = time.Now()
			}
			u.headerDropdownsOpen[name] = v
		})
	trigger := ui.ButtonBase().Label(name).OnClick(func() {
		open.Set(!open.Peek())
	}).Style(
		s.MinHeight(26), s.PaddingX(spaceLG), s.Radius(6),
		s.NoShrink(true), s.Direction(s.Horizontal),
		s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if open.Get() {
				return s.Of(s.Background(design.SelectedSurface(t)),
					s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.Hover(s.Background(design.HoverSurface(t))))
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true))
	})
	ui.PopoverBase(trigger, open, func(p ui.Element) {
		p.Style(
			s.Radius(8), s.Padding(spaceXL), s.Width(340),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgElevated),
					s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.Shadow(s.BoxShadow{Y: 8, Blur: 24,
						Color: s.Hex("#000000").Alpha(0.18)}))
			}),
		)
		p.Children(panel)
	}, ui.Placement{
		Side: ui.SideBottom, Align: s.End, Offset: 4, EdgeMargin: 8,
		SwallowOutside: true,
	})
}

// taskDropdownRetained 是 header「任务」下拉:本轮计划步骤
// (todo 卡在槽时只由卡呈现,宿主步骤兜底),不进抽屉。
func (br *chatHeaderBridge) taskDropdownRetained(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	br.headerDropdownRetained(u, tk, "任务下拉", func() string {
		if v := br.Snap.Get(); v != nil && v.TaskLabel != "" {
			return v.TaskLabel
		}
		return "任务"
	}, func() {
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			// 卡在槽时只认卡在槽/有无计划:步骤变化由卡
			// 自己订阅事件更新,面板重建会重置卡折叠态。
			if v.TodoCard {
				return fmt.Sprintf("card|%v", v.HasPlan)
			}
			key := fmt.Sprintf("%v|%v|%d/%d|%s|", v.TodoCard,
				v.HasPlan, v.PlanDone, v.PlanTotal, v.PlanTitle)
			for _, step := range v.PlanSteps {
				key += step.Status + "\x00" + step.Content + "\x00"
			}
			return key
		}, func(string) {
			v := br.snap()
			ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Width(s.Fill)).
					Children(func() {
						ui.Text("任务 · 本轮计划").Style(
							s.FontSize(13), s.FontWeight(s.Weight(600)),
							s.SingleLine(true), s.Grow(1), s.MinWidth(0),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.Text
							}))
						ui.Show(func() bool {
							snap := br.Snap.Get()
							return snap != nil && snap.HasPlan
						}, func() {
							ui.Text(func() string {
								if snap := br.Snap.Get(); snap != nil {
									return fmt.Sprintf("%d/%d",
										snap.PlanDone, snap.PlanTotal)
								}
								return ""
							}).Style(
								s.FontSize(fontCaption),
								s.SingleLine(true), s.NoShrink(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.TextTertiary
								}))
						})
					})
				if v != nil && v.TodoCard && u.Plugins != nil {
					u.Plugins.DrawOwnedRetained(
						chatplugins.SlotChatOverlayTopRight,
						todoPanelPluginID)
					if !v.HasPlan {
						inspectorEmptyText(tk,
							"本会话还没有计划任务。机器人制定计划后，步骤与进度会出现在这里。")
					}
					return
				}
				if v == nil || !v.HasPlan {
					inspectorEmptyText(tk,
						"本会话还没有计划任务。机器人制定计划后，步骤与进度会出现在这里。")
					return
				}
				if v.PlanTitle != "" {
					ui.Text(v.PlanTitle).Style(s.FontSize(13),
						s.FontWeight(s.Weight(600)),
						s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
				}
				for _, step := range v.PlanSteps {
					step := step
					ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
						s.Width(s.Fill)).Children(func() {
						inspectorStepIcon(tk, step.Status)
						ui.Text(step.Content).Style(s.FontSize(13),
							s.LineHeight(1.45), s.Grow(1), s.MinWidth(0),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								if step.Status == "completed" {
									return t.TextSecondary
								}
								return t.Text
							}))
						ui.Text(inspectorStepStatusLabel(step.Status)).
							Style(s.FontSize(fontCaption),
								s.SingleLine(true), s.NoShrink(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									switch step.Status {
									case "completed":
										return t.SuccessText
									case "in_progress":
										return t.WarningText
									case "blocked":
										return t.ErrorText
									}
									return t.TextTertiary
								}))
					})
				}
			})
		})
	})
}

// reviewDropdownRetained 是 header「回顾」下拉:最新轮次
// 回顾结果(review 卡在槽时只由卡呈现,宿主回顾行兜底)。
func (br *chatHeaderBridge) reviewDropdownRetained(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	br.headerDropdownRetained(u, tk, "回顾下拉", func() string {
		return "回顾"
	}, func() {
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			// 卡在槽时回顾变化由卡自己订阅事件更新,面板
			// 不重建(否则卡折叠态被重置)。
			if v.ReviewCard {
				return "card"
			}
			return "host|" + strings.Join(v.ReviewLines, "\x00")
		}, func(string) {
			v := br.snap()
			ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.Text("回顾").Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
				if v != nil && v.ReviewCard && u.Plugins != nil {
					u.Plugins.DrawOwnedRetained(
						chatplugins.SlotChatOverlayTopRight,
						reviewPanelPluginID)
					return
				}
				if v == nil || len(v.ReviewLines) == 0 {
					inspectorEmptyText(tk, "本轮没有回顾记录（未触发或尚未返回）。")
					return
				}
				for _, line := range v.ReviewLines {
					ui.Text(line).Style(s.FontSize(13),
						s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
				}
			})
		})
	})
}

// headerChipRetained 是标题行小标签(图标+文字,置顶金色走
// warning 色调,同 kit.Tag gold 口径)。
func headerChipRetained(tk *ui.Signal[*theme.Tokens], ch headerChipSnap) {
	el := ui.Row().Style(
		s.Align(s.Center), s.Gap(4), s.PaddingX(6), s.Height(20),
		s.Radius(4), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			fg, bg := t.TextSecondary, t.PrimaryFillQuaternary
			if ch.Gold {
				fg, bg = t.WarningText, t.WarningBg
			}
			return s.Of(s.Background(bg), s.TextColor(fg))
		}),
	)
	if ch.Tip != "" {
		el.Tooltip(ch.Tip)
	}
	el.Children(func() {
		if icon := menuIconSVG(ch.Icon); icon != nil {
			ui.Icon(icon).Style(s.Width(11), s.Height(11), s.NoShrink(true))
		}
		ui.Text(ch.Label).Style(s.FontSize(11), s.SingleLine(true))
	})
}
