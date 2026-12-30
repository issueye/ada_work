package ui

// 任务/回顾浮卡(抽屉三点批,UI v2 批2):移出 header
// 下拉,改回对话区右上浮窗(窄窗左上),默认收缩为一条
// 计数入口(设计稿 floatstrip:任务 done/total、回顾),
// 点击展开详情;各自独立收缩/展开并记住状态(插件卡在
// 槽时由插件按会话记住,宿主兜底落 Prefs),有新内容只
// 更新计数不自动弹开、不重复报状态(状态条主报)。

// header 只剩对话|看板·任务· ···(窄窗收进溢出菜单)。

import (
	"fmt"
	"strconv"
	"strings"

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

type statusCardsSnapshot struct {
	// Narrow/FloatW/StatusBarOn 决定浮卡位置:宽窗右上,
	// 窄窗左上,状态条在时下移。
	Narrow      bool
	FloatW      float32
	StatusBarOn bool
	// ShowTask 只在有计划时出任务卡(无计划不占浮窗);
	// TodoCard 表示插件任务卡在槽,只由卡呈现。
	ShowTask bool
	// TaskTarget 是浮卡「查看任务详情」打开的任务弹窗
	// 坐标(当前会话活跃优先、否则最新子代理);无子代理
	// 时 CallID 空,入口退回任务整页。
	TaskSessionID int
	TaskTurnID    int
	TaskCallID    string
	PlanTitle     string
	PlanDone      int
	PlanTotal     int
	PlanSteps     []panelStepSnap
	TodoCard      bool
	TaskCollapsed bool
	// ShowReview 绑定机器人时出回顾卡;ReviewCard 表示插件
	// 回顾卡在槽。ReviewSummary 是收缩条摘要,ReviewLines
	// 是展开详情(宿主兜底口径)。
	ShowReview     bool
	ReviewSummary  string
	ReviewLines    []string
	ReviewCard     bool
	ReviewExpanded bool
	// OverlayExtra/OverlayIDs 是任务/回顾/宠物之外的 overlay
	// 占用者(第三方 ambient 卡):按作者契约进对话区浮列,
	// 无内容时整卡不渲染由插件自己负责;IDs 供 DynamicOn
	// 感知成员增删重建。
	OverlayExtra bool
	OverlayIDs   string
}

type statusCardsBridge struct {
	*rkit.Bridge[statusCardsSnapshot]
	hostCtx *hostui.Context
}

func (u *UI) statusCardsBridge() *statusCardsBridge {
	if u.statusCardsRetained == nil {
		u.statusCardsRetained = &statusCardsBridge{
			Bridge: rkit.NewBridge[statusCardsSnapshot](),
		}
	}
	return u.statusCardsRetained
}

func (br *statusCardsBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

func (br *statusCardsBridge) snap() *statusCardsSnapshot {
	if v := br.Snap.Peek(); v != nil {
		return v
	}
	return &statusCardsSnapshot{}
}

// prepareStatusCards 折算浮卡快照推送(视图由骨架挂载)。
func (u *UI) prepareStatusCards(c *hostui.Context, tk *theme.Tokens) {
	br := u.statusCardsBridge()
	br.hostCtx = c
	winW, _ := c.Size()
	snap := &statusCardsSnapshot{
		Narrow:         winW > 0 && winW < sidebarRailBreakpoint,
		FloatW:         360,
		TaskCollapsed:  taskCardCollapsed(u.App.Prefs.TaskCardCollapsed),
		ReviewExpanded: u.App.Prefs.ReviewCardExpanded,
	}
	if snap.Narrow {
		// 浮列定位在对话列内(56px 图标轨右侧)左 16:列宽必须按
		// 对话列算,按整窗算展开卡右缘恒溢出约 40px(UED 批3)。
		if avail := winW - sidebarRailWidth - 32; avail < snap.FloatW {
			snap.FloatW = avail
		}
		if snap.FloatW < 200 {
			snap.FloatW = 200
		}
	}
	sess := u.App.Current()
	if sess != nil {
		if views := subagentViewsOf(sess, c.Now()); len(views) > 0 {
			v := views[0]
			snap.TaskSessionID, snap.TaskTurnID, snap.TaskCallID =
				v.SessionID, v.TurnID, v.CallID
		}
		snap.StatusBarOn = u.statusBarSnapshotOf(sess, c.Now()) != nil
		bot := u.botForSession(sess)
		if sess.Todo != nil {
			if done, total := sess.Todo.Counts(); total > 0 {
				snap.ShowTask = true
				snap.PlanTitle = sess.Todo.Title
				snap.PlanDone, snap.PlanTotal = done, total
				for _, step := range sess.Todo.Steps {
					snap.PlanSteps = append(snap.PlanSteps,
						panelStepSnap{Content: step.Content,
							Status: step.Status})
				}
			}
		}
		if bot != nil {
			snap.ShowReview = true
			if turns := detailTurns(sess); len(turns) > 0 {
				// 回顾认最近一条有回顾结果的轮次(最新轮执行中
				// 尚无回顾时不拿空结果盖掉上一轮)。
				snap.ReviewLines = reviewLinesOf(turns[len(turns)-1])
				for i := len(turns) - 1; i >= 0; i-- {
					if turns[i].Review != nil {
						snap.ReviewLines = reviewLinesOf(turns[i])
						break
					}
				}
			} else {
				snap.ReviewLines = []string{"还没有对话轮次，暂无回顾。"}
			}
			if len(snap.ReviewLines) > 0 {
				snap.ReviewSummary = snap.ReviewLines[0]
			}
		}
	}
	if u.Plugins != nil {
		for _, id := range u.Plugins.SlotPluginIDs(
			chatplugins.SlotChatOverlayTopRight) {
			switch id {
			case todoPanelPluginID:
				snap.TodoCard = true
			case reviewPanelPluginID:
				snap.ReviewCard = true
			case petBuddyPluginID:
				// 宠物主窗卡随轮次详情,不进浮列。
			default:
				snap.OverlayExtra = true
				if snap.OverlayIDs != "" {
					snap.OverlayIDs += "\x00"
				}
				snap.OverlayIDs += id
			}
		}
	}
	br.Push(snap, tk)
}

// taskCardCollapsed 折算任务浮卡收缩态:未设置(nil)默认
// 收缩为一条,显式值按用户记住的选择。
func taskCardCollapsed(pref *bool) bool {
	return pref == nil || *pref
}

// floatTopInset 是正文滚动区为浮卡列预留的顶部避让:收缩条
// 每条约 38 高+列间距 8。状态条高恒定预留:浮列在状态条
// 出现时下移一档,但正文避让不随状态条显隐变化,免得
// 状态条一出正文被顶下(批4 overlay 不挤正文口径)。展开是
// 用户主动动作、正文可滚动让开,不按展开高预留(插件卡展开
// 态宿主也无从得知);无浮卡时 0,不改变原有版式。
func floatTopInset(v *statusCardsSnapshot) float32 {
	if v == nil {
		return 0
	}
	n := 0
	if v.ShowTask {
		n++
	}
	if v.ShowReview {
		n++
	}
	if v.OverlayExtra {
		n++
	}
	if n == 0 {
		return 0
	}
	return float32(n*38+(n-1)*8+12) + statusBarHeight
}

// floatView 是浮卡列:绝对定位对话区右上(窄窗左上),两卡
// 默认收缩条独立展开,新内容只更新计数不自动弹开;

func (br *statusCardsBridge) floatView(u *UI) {
	br.Builds++
	tk := br.Tk
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && (v.ShowTask || v.ShowReview || v.OverlayExtra)
	}, func() {
		ui.Column().Label("任务回顾浮卡").Style(
			s.Position(s.Absolute), s.ZIndex(6), s.Gap(spaceMD),
			s.Justify(s.Start), s.Align(s.End),
			s.Dynamic(func() s.Attr {
				v := br.Snap.Get()
				w := float32(360)
				top := float32(chatHeaderHeight + 12)
				attrs := []s.Attr{}
				if v != nil {
					if v.FloatW > 0 {
						w = v.FloatW
					}
					if v.Narrow {
						attrs = append(attrs, s.Left(16),
							s.Align(s.Start))
					} else {
						attrs = append(attrs, s.Right(16))
					}
					if v.StatusBarOn {
						top += statusBarHeight
					}
				} else {
					attrs = append(attrs, s.Right(16))
				}
				attrs = append(attrs, s.Width(w), s.Top(top))
				return s.Of(attrs...)
			}),
		).Children(func() {
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.ShowTask
			}, func() { br.taskCardView(u, tk) })
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.ShowReview
			}, func() { br.reviewCardView(u, tk) })
			// 第三方 ambient 卡与任务/回顾同列(按槽位 order
			// 绘制,宠物主窗卡除外):声明 overlay 即在对话区
			// 出现,不再被塞进轮次详情弹窗。
			ui.DynamicOn(func() string {
				v := br.Snap.Get()
				if v == nil {
					return ""
				}
				return v.OverlayIDs
			}, func(string) {
				v := br.snap()
				if !v.OverlayExtra || u.Plugins == nil {
					return
				}
				u.Plugins.DrawRetainedExcept(
					chatplugins.SlotChatOverlayTopRight,
					todoPanelPluginID, reviewPanelPluginID,
					petBuddyPluginID)
			})
		})
	})
}

// floatCardShell 是宿主兜底浮卡外壳:抬升面+发丝边框,
// 圆角 6、零阴影(设计稿 inspector2)。收缩条自适应宽
// 右对齐(列 Align End),展开卡占满列宽 360。
func floatCardShell(tk *ui.Signal[*theme.Tokens], expanded bool,
	children func()) {
	width := s.Attr{}
	if expanded {
		width = s.Width(s.Fill)
	}
	ui.Column().Style(
		width, s.Justify(s.Start), s.Radius(6),
		s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.Background(t.BgElevated), s.TextColor(t.Text),
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(children)
}

// floatCardHeader 是兜底浮卡标题行:图标+标题+右侧计数/
// 摘要+收缩/展开箭头,整行可点切换并记住状态。
func (br *statusCardsBridge) floatCardHeader(u *UI,
	tk *ui.Signal[*theme.Tokens], label, title, right string,
	expanded bool, icon *ui.SVG, onToggle func()) {
	rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(onToggle).Style(
		s.MinHeight(32),
		s.Padding(style.Pad(spaceMD, spaceXL)),
		s.Gap(spaceMD), s.Direction(s.Horizontal),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Hover(s.Background(design.HoverSurface(t)))
		}),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(14), s.Height(14), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		ui.Text(title).Style(s.FontSize(13),
			s.FontWeight(s.Weight(600)), s.SingleLine(true),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		rightStyle := []s.Attr{s.FontSize(12), s.SingleLine(true),
			s.MinWidth(0)}
		if expanded {
			rightStyle = append(rightStyle, s.Grow(1))
		}
		ui.Text(right).Style(append(rightStyle,
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))...)
		chev := lucide.ChevronRight()
		if expanded {
			chev = lucide.ChevronDown()
		}
		ui.Icon(chev).Style(s.Width(14), s.Height(14), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
	})
}

func (br *statusCardsBridge) taskCardView(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		// 卡在槽时只认卡在槽/有无计划:步骤变化由卡自己
		// 订阅事件更新,重建会重置卡收缩态。
		if v.TodoCard {
			return fmt.Sprintf("card|%v", v.ShowTask)
		}
		key := fmt.Sprintf("host|%v|%d/%d|%s|", v.TaskCollapsed,
			v.PlanDone, v.PlanTotal, v.PlanTitle)
		for _, step := range v.PlanSteps {
			key += step.Status + "\x00" + step.Content + "\x00"
		}
		return key
	}, func(string) {
		v := br.snap()
		if v.TodoCard && u.Plugins != nil {
			u.Plugins.DrawOwnedRetained(
				chatplugins.SlotChatOverlayTopRight,
				todoPanelPluginID)
			return
		}
		expanded := !v.TaskCollapsed
		label := "展开任务卡"
		if expanded {
			label = "收缩任务卡"
		}
		floatCardShell(tk, expanded, func() {
			right := fmt.Sprintf("%d/%d", v.PlanDone, v.PlanTotal)
			if expanded && v.PlanTitle != "" {
				right = v.PlanTitle + " · " + right
			}
			br.floatCardHeader(u, tk, label, "任务", right,
				expanded, lucide.ListTodo(), func() {
					collapsed := expanded
					u.App.Prefs.TaskCardCollapsed = &collapsed
					_ = u.App.SavePrefs()
					br.inv()
				})
			if !expanded {
				return
			}
			rkit.Divider(tk)
			ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
				s.Justify(s.Start),
				s.Padding(style.Pad(spaceLG, spaceXL, spaceXL, spaceXL)),
			).Children(func() {
				for _, step := range v.PlanSteps {
					step := step
					ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
						s.Width(s.Fill)).Children(func() {
						panelStepIcon(tk, step.Status)
						ui.Text(step.Content).Style(s.FontSize(13),
							s.LineHeight(1.45), s.Grow(1), s.MinWidth(0),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								if step.Status == "completed" {
									return t.TextSecondary
								}
								return t.Text
							}))
						ui.Text(panelStepStatusLabel(step.Status)).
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
				plainTextButtonRetained(tk, "查看任务详情 ›", func() {
					v := br.snap()
					if v.TaskCallID != "" {
						u.openTaskModal(v.TaskSessionID,
							v.TaskTurnID, v.TaskCallID)
					} else {
						u.openTaskPage()
					}
					br.inv()
				})
			})
		})
	})
}

func (br *statusCardsBridge) reviewCardView(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		// 卡在槽时回顾变化由卡自己订阅事件更新,不重建
		// (否则卡收缩态被重置)。
		if v.ReviewCard {
			return "card"
		}
		return "host|" + strconv.FormatBool(v.ReviewExpanded) +
			"|" + strings.Join(v.ReviewLines, "\x00")
	}, func(string) {
		v := br.snap()
		if v.ReviewCard && u.Plugins != nil {
			u.Plugins.DrawOwnedRetained(
				chatplugins.SlotChatOverlayTopRight,
				reviewPanelPluginID)
			return
		}
		expanded := v.ReviewExpanded
		label := "展开回顾卡"
		if expanded {
			label = "收缩回顾卡"
		}
		floatCardShell(tk, expanded, func() {
			// 收缩条只作入口不带摘要:回顾内容展开后看,
			// 状态不在浮卡重复报(UI v2 批2)。
			br.floatCardHeader(u, tk, label, "回顾",
				"", expanded, lucide.Sparkles(),
				func() {
					u.App.Prefs.ReviewCardExpanded =
						!u.App.Prefs.ReviewCardExpanded
					_ = u.App.SavePrefs()
					br.inv()
				})
			if !expanded {
				return
			}
			rkit.Divider(tk)
			ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
				s.Justify(s.Start),
				s.Padding(style.Pad(spaceLG, spaceXL, spaceXL, spaceXL)),
			).Children(func() {
				if len(v.ReviewLines) == 0 {
					panelEmptyText(tk,
						"本轮没有回顾记录（未触发或尚未返回）。")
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
