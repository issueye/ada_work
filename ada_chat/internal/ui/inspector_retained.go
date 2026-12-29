package ui

// 检查器 retained 视图(右侧抽屉批,抽屉三点批,UI v2
// 批2):四页签恒定存在,左缘整条拖拽带+中部点阵手柄
// 调宽(320-720 记住,拖动浮出宽度提示),>=1240 贴右入流
// (对话列收窄重排不被覆盖),<1240 右侧覆盖+遮罩同样可
// 拖(零阴影),显示宽钳制保对话列 360 不覆盖记住值。运行页签第一级
// 即当前轮次详情(旧下钻层整删),其后状态卡(宠物等)+
// 协作入口+header_action 插件槽;子代理页签:子代理列表;
// 产出页签:产出文件清单+工作台四文件合并单滚动;能力
// 页签:技能/工具/插件+记忆块入口+panel.right 插件槽。
// 任务/回顾不在抽屉,改对话区浮卡。中性灰阶单靛蓝,
// 不弹窗套弹窗。

import (
	"fmt"
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/design"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// drawerView 是检查器右侧抽屉:>=1240 入流贴右(对话列
// 收窄重排),<1240 由骨架绝对定位覆盖+遮罩(overlay=true
// 时抬升面+左发丝线)。标题行「检查器」+收起/关闭,下接四
// 页签与当前页签内容。宽度走快照绑定(拖拽调宽不重建
// 节点丢捕获),左缘整条拖拽带+中部点阵手柄。入流面
// BgContainerSecondary、覆盖面 BgElevated,零阴影。
func (br *inspectorBridge) drawerView(u *UI, overlay bool) {
	tk := br.Tk
	ui.Column().Label("检查器抽屉").Style(
		s.NoShrink(true), s.MinHeight(0), s.Height(s.Fill),
		s.Position(s.Relative),
		s.Justify(s.Start), s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			w := inspectorDrawerWidth
			if v := br.Snap.Get(); v != nil && v.DrawerW > 0 {
				w = v.DrawerW
			}
			// 面档位(设计稿 v2):入流抽屉是面板档
			// BgContainerSecondary,覆盖抽屉才是抬升面
			// BgElevated;零阴影,覆盖靠遮罩+发丝线分层。
			bg := t.BgContainerSecondary
			if overlay {
				bg = t.BgElevated
			}
			return s.Of(
				s.Width(w),
				s.Background(bg), s.TextColor(t.Text),
				s.BorderWidth(style.Pad(0, 0, 0, 1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid),
			)
		}),
	).OnClick(func() {}).Children(func() {
		br.body(u, tk)
		br.drawerDragHandle(u, tk)
	})
}

// drawerDragHandle 是抽屉左缘拖拽带:整条可拖,中部点阵
// 手柄(靛蓝点+发丝边框胶囊),拖动浮出宽度提示;拖拽
// 改的是记住宽(钳制 320-720,松手落 Prefs),显示宽再按
// 窗宽-侧栏-360 钳制——钳制中拖拽不把显示宽写回记住值,
// 窗口变宽恢复。手柄节点只建一次,宽度走绑定,逐帧拖动
// 不重建丢捕获。
func (br *inspectorBridge) drawerDragHandle(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	var startX, startW float32
	dragging := false
	// 键盘替代(UI v2 批3):手柄可聚焦(separator 语义,
	// 无障碍名带当前记住宽),左右方向键 ±16、Shift ±64
	// (左缘左移变宽),Home/End 到最窄/最宽;改记住宽并
	// 落盘,与拖拽同一语义。
	handle := rkit.FocusRing(ui.Box().Label(func() string {
		w := inspectorDrawerWidth
		if v := br.Snap.Get(); v != nil && v.DrawerW > 0 {
			w = v.DrawerW
		}
		return "调整检查器宽度（当前 " +
			strconv.Itoa(int(w+0.5)) +
			"，方向键调整，Shift 加速）"
	}).Role(ui.RoleSeparator).Focusable().
		Tooltip("拖拽或方向键调整检查器宽度（Shift 加速）"))
	handle.OnKey(func(ev ui.KeyEvent) bool {
		step := float32(16)
		if ev.Mods&ui.Shift != 0 {
			step = 64
		} else if ev.Mods != 0 {
			return false
		}
		w := clampInspectorDrawerW(u.inspectorDrawerW)
		switch ev.Key {
		case ui.KeyLeft:
			w += step
		case ui.KeyRight:
			w -= step
		case ui.KeyHome:
			w = inspectorDrawerMin
		case ui.KeyEnd:
			w = inspectorDrawerMax
		default:
			return false
		}
		if w < inspectorDrawerMin {
			w = inspectorDrawerMin
		}
		if w > inspectorDrawerMax {
			w = inspectorDrawerMax
		}
		u.inspectorDrawerW = w
		u.persistInspectorDrawerW()
		br.inv()
		return true
	})
	handle.Style(
		s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0),
		s.Width(12), s.ZIndex(7), s.Cursor(s.CursorResizeEW),
		s.FocusVisible(s.Background(s.Palette.Focus.Alpha(0.35))),
	).OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				dragging = true
				u.inspectorDragging = true
				startX = ev.Window.X
				// 起点用记住宽而非显示宽:显示被钳制时拖拽
				// 增量仍作用在记住值上。
				startW = clampInspectorDrawerW(u.inspectorDrawerW)
				br.inv()
			}
		case ui.PointerMove:
			if dragging {
				// 显式钳制不用 clampInspectorDrawerW:它把
				// <=0 当未设置回默认 400,拖过头会跳宽。
				w := startW + startX - ev.Window.X
				if w < inspectorDrawerMin {
					w = inspectorDrawerMin
				}
				if w > inspectorDrawerMax {
					w = inspectorDrawerMax
				}
				u.inspectorDrawerW = w
				br.inv()
			}
		default:
			if dragging {
				dragging = false
				u.inspectorDragging = false
				u.persistInspectorDrawerW()
				br.inv()
			}
		}
	}).Children(func() {
		// 中部点阵手柄:三点竖排胶囊,贴左缘居中。
		ui.Column().Style(
			s.Position(s.Absolute), s.Left(1),
			s.Top(s.Percent(50)), s.TranslatePercent(0, -50),
			s.Width(10), s.Padding(style.Pad(spaceMD, 0)),
			s.Gap(4), s.Align(s.Center), s.Radius(5),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(
					s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.Primary),
					s.BorderStyle(s.Solid))
			}),
		).Children(func() {
			for i := 0; i < 3; i++ {
				ui.Box().Style(s.Width(4), s.Height(4), s.Radius(2),
					s.NoShrink(true),
					rkit.Bg(tk, func(t *theme.Tokens) s.Color {
						return t.Primary
					}))
			}
		})
	})
	// 拖动宽度提示:手柄左侧深色小签,数值走绑定实时更新。
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Dragging
	}, func() {
		ui.Box().Label("检查器宽度提示").Style(
			s.Position(s.Absolute), s.Left(-118),
			s.Top(s.Percent(50)), s.TranslatePercent(0, -50),
			s.ZIndex(8), s.Radius(6), s.NoShrink(true),
			s.Padding(style.Pad(spaceMD, spaceLG)),
			s.Dynamic(func() s.Attr {
				return s.Of(
					s.Background(s.Hex("#262626")),
					s.TextColor(s.Hex("#ffffff")))
			}),
		).Children(func() {
			ui.Text(func() string {
				w := inspectorDrawerWidth
				if v := br.Snap.Get(); v != nil && v.DrawerW > 0 {
					w = v.DrawerW
				}
				return fmt.Sprintf("↔ 拖拽调宽 %d", int(w+0.5))
			}).Style(s.FontSize(12), s.SingleLine(true))
		})
	})
}

// body 是检查器本体:标题行(检查器+收起/关闭)+页签行
// (运行/子代理/产出/能力恒定)+当前页签内容。页签切换只
// 改宿主状态,快照下一帧折算。
func (br *inspectorBridge) body(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center),
			s.Gap(spaceMD), s.MinHeight(40),
			s.Padding(style.Pad(spaceSM, spaceLG, spaceSM, space2XL)),
			s.Width(s.Fill)).Children(func() {
			ui.Text("检查器").Style(s.FontSize(13),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			// 抽屉头上下文(设计稿 inspector2:研究员 · 第 40 轮),
			// 320 窄档单行省略不挤收起/关闭。
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Run.CtxLine
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextQuaternary
				}))
			plainTextButtonRetained(tk, "» 收起", func() {
				u.closeInspector()
				br.inv()
			})
			rkit.IconButton(tk, lucide.X(), "关闭检查器", false, func() {
				u.closeInspector()
				br.inv()
			})
		})
		// 页签等宽分段(设计稿 inspector2):面板底容器内四枚
		// 等宽,选中抬升面(浅色白/深色选中灰)+发丝边,计数
		// 徽标恒显示;tab 语义/方向键批3口径不变。
		ui.Row().Label("检查器页签").Role(ui.RoleTabList).
			FocusGroup(ui.Horizontal).Style(s.NoShrink(true),
			s.Align(s.Center), s.Gap(spaceXS), s.Radius(6),
			s.Margin(style.Pad(0, spaceXL, spaceLG, spaceXL)),
			s.Padding(style.Pad(spaceXS)),
			s.Dynamic(func() s.Attr {
				return s.Background(tk.Get().BgLayout)
			})).Children(func() {
			for tab, label := range inspectorTabLabels {
				tab, label := tab, label
				br.tabButton(u, tk, tab, label)
			}
		})
		// 页签内容按快照 Tab 切换;四页签恒定存在,内容为空
		// 时各自明示空状态,不藏页签。
		ui.DynamicOn(func() int {
			if v := br.Snap.Get(); v != nil {
				return v.Tab
			}
			return 0
		}, func(int) {
			switch br.snap().Tab {
			case inspectorTabSub:
				br.subTab(u, tk)
			case inspectorTabOutput:
				br.outputTab(u, tk)
			case inspectorTabCaps:
				br.capsTab(u, tk)
			default:
				br.runTab(u, tk)
			}
		})
	})
}

// tabButton 是一枚等宽分段页签(设计稿 inspector2):选中
// 抬升面(浅色白/深色选中灰)+发丝边(边宽常驻不跳版),
// 子代理/产出/能力计数徽标恒显示(含 0,能力无机器人不
// 显示),运行页签异常红/琥珀点不藏。语义 RoleTab+
// AccessSelected/Checked,计数/异常进无障碍名文字等价;
// 左右/Home/End 移焦点并同步选中(批3口径)。
// 按钮元素只建一次:计数/选中态/异常点走绑定,不随快照
// 变化整钮重建——重建发生在按下与抬起之间会吞点击,
// 右侧按钮要点几次才生效即由此来。
func (br *inspectorBridge) tabButton(u *UI, tk *ui.Signal[*theme.Tokens],
	tab int, label string) {
	selected := func() bool {
		v := br.Snap.Get()
		return v != nil && v.Tab == tab
	}
	count := func() (string, bool) {
		v := br.Snap.Get()
		if v == nil {
			return "", false
		}
		switch tab {
		case inspectorTabSub:
			return strconv.Itoa(v.Run.ActiveSubs), true
		case inspectorTabOutput:
			return strconv.Itoa(v.Run.OutputCount), true
		case inspectorTabCaps:
			if v.Run.CapsCount >= 0 {
				return strconv.Itoa(v.Run.CapsCount), true
			}
		}
		return "", false
	}
	aria := func() string {
		name := "检查器页签 " + label
		if v := br.Snap.Get(); v != nil {
			switch tab {
			case inspectorTabSub:
				if v.Run.ActiveSubs > 0 {
					name += "（" + strconv.Itoa(v.Run.ActiveSubs) +
						" 个活跃子代理）"
				}
			case inspectorTabRun:
				if v.Run.Anomaly > 0 {
					name += "（有异常）"
				}
			}
		}
		return name
	}
	el := rkit.FocusRing(ui.ButtonBase().Label(aria).Role(ui.RoleTab).
		AccessSelected(selected).Checked(selected).
		OnClick(func() {
			u.inspectorTab = tab
			br.inv()
		}))
	el.OnKey(func(ev ui.KeyEvent) bool {
		rkit.TabIndexPick(ev, len(inspectorTabLabels), tab, func(to int) {
			u.inspectorTab = to
			br.inv()
		})
		return false
	})
	el.Style(
		s.Grow(1), s.MinWidth(0), s.Height(28), s.PaddingX(spaceSM),
		s.Radius(6), s.Gap(spaceSM),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if selected() {
				bg := t.BgElevated
				if t.Dark {
					bg = design.SelectedSurface(t)
				}
				return s.Of(
					s.Background(bg),
					s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.Border),
					s.BorderStyle(s.Solid))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(s.Transparent),
				s.BorderStyle(s.Solid),
				s.Hover(s.Background(design.HoverSurface(t))))
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if selected() {
					return s.FontWeight(s.Weight(600))
				}
				return s.FontWeight(s.Weight(400))
			}))
		ui.Show(func() bool {
			_, ok := count()
			return ok
		}, func() {
			ui.Text(func() string {
				c, _ := count()
				return c
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextQuaternary
				}))
		})
		if tab == inspectorTabRun {
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.Run.Anomaly > 0
			}, func() {
				ui.Box().Label("有异常").Tooltip("有异常").
					Style(s.Width(6), s.Height(6), s.Radius(3),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							t := tk.Get()
							if v := br.Snap.Get(); v != nil &&
								v.Run.AnomalyTone >= 2 {
								return s.Background(t.Error)
							}
							return s.Background(t.Warning)
						}))
			})
		}
	})
}

// runTab 是运行页签:第一级即当前轮次详情(标题+执行中
// 徽标+步进器/四格/先回复/契约/核对/验证/改动/风险/
// 全量过程+筛选,见 bgExecBridge.runDetailView),其后
// 状态卡/协作/插件动作,单滚动列纵贯;旧下钻层与返回
// 运行整删。计划任务与子代理不在此(任务浮卡,子代理
// 独立页签)。
func (br *inspectorBridge) runTab(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
		s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill),
			s.Justify(s.Start),
			s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL)),
		).Children(func() {
			bg := u.bgExecBridge()
			bg.Builds++
			bg.runDetailView(u)
			br.runStatusCardSection(u, tk)
			br.runDetailSection(u, tk)
			br.runPluginSection(u, tk)
		})
	})
}

// sectionHead 是页签内段头:灰字小标题+右侧计数/动作。
func inspectorSectionHead(tk *ui.Signal[*theme.Tokens], title,
	right string) {
	ui.Row().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Text(title).Style(s.FontSize(fontCaption),
			s.FontWeight(s.Weight(600)), s.SingleLine(true),
			s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		if right != "" {
			ui.Text(right).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		}
	})
}

func inspectorEmptyText(tk *ui.Signal[*theme.Tokens], text string) {
	ui.Text(text).Style(s.FontSize(12), s.LineHeight(1.5),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color {
			return t.TextTertiary
		}))
}

// runStatusCardSection 是 overlay 槽状态卡段:宠物等卡在
// 此;任务卡/回顾卡已移对话区浮卡,不在此重复。检查器关
// 时卡不出现是既定口径(桌面宠物独立窗口不受影响)。
func (br *inspectorBridge) runStatusCardSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snapTracked()
		return v.Run.OverlaySlot + "|" +
			strconv.FormatBool(v.Run.StatusCards)
	}, func(string) {
		run := br.snap().Run
		if !run.StatusCards || u.Plugins == nil {
			return
		}
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			inspectorSectionHead(tk, "状态卡", "")
			inspectorEmptyText(tk,
				"宠物等插件卡随检查器开合展示；桌面宠物不受影响。")
			ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				u.Plugins.DrawRetainedExcept(
					chatplugins.SlotChatOverlayTopRight,
					todoPanelPluginID, reviewPanelPluginID)
			})
		})
	})
}

// runPluginSection 是 chat.header_action 插件槽段(批2 从
// 头部迁入运行页签):插件的会话动作在此,不再挤头部;
// 无插件占槽时整段不展示。
func (br *inspectorBridge) runPluginSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		return br.snapTracked().Run.HeaderSlot
	}, func(string) {
		if br.snap().Run.HeaderSlot == "" || u.Plugins == nil {
			return
		}
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			inspectorSectionHead(tk, "插件动作", "")
			ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				u.Plugins.DrawRetained(plugin.SlotChatHeader)
			})
		})
	})
}

// inspectorStepIcon 是计划步骤状态图标(SVG,不用 emoji):
// 完成对勾、进行中实心点、受阻警告、待处理空心圈。
func inspectorStepIcon(tk *ui.Signal[*theme.Tokens], status string) {
	switch status {
	case "completed":
		ui.Icon(lucide.Check()).Style(s.Width(14), s.Height(14),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.SuccessText
			}))
	case "in_progress":
		ui.Box().Label("进行中").Tooltip("进行中").
			Style(s.Width(8), s.Height(8), s.Radius(4),
				s.NoShrink(true),
				rkit.Bg(tk, func(t *theme.Tokens) s.Color {
					return t.Warning
				}))
	case "blocked":
		ui.Icon(lucide.CircleAlert()).Style(s.Width(14), s.Height(14),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.ErrorText
			}))
	default:
		ui.Box().Label("待处理").Tooltip("待处理").
			Style(s.Width(8), s.Height(8), s.Radius(4),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.TextQuaternary),
						s.BorderStyle(s.Solid))
				}))
	}
}

// subTab 是子代理页签(单独 tab,检查器批6):计数行+
// 筛选段+活跃/已结束分组列表都在面板 body 内,单滚动
// 列,空状态明示。
func (br *inspectorBridge) subTab(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
		s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start),
			s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL)),
		).Children(func() {
			u.subPanelBridge().panelRows(u, tk)
		})
	})
}

// runDetailSection 是协作入口(旧头部「协作」迁入)。
// 无编排时整段不展示。
func (br *inspectorBridge) runDetailSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		run := br.snapTracked().Run
		return fmt.Sprintf("%d|%d", run.LeaderID, run.CollabTasks)
	}, func(string) {
		run := br.snap().Run
		if run.LeaderID == 0 {
			return
		}
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			inspectorSectionHead(tk, "协作",
				fmt.Sprintf("任务 %d", run.CollabTasks))
			ui.Row().Style(s.Gap(spaceMD), s.Justify(s.End),
				s.Width(s.Fill)).Children(func() {
				plainTextButtonRetained(tk, "协作名单 ›", func() {
					u.openBoardCollab(run.LeaderID, collabTabRoster)
					br.inv()
				})
				plainTextButtonRetained(tk, "协作任务板 ›", func() {
					u.openBoardCollab(run.LeaderID, collabTabBoard)
					br.inv()
				})
			})
		})
	})
}

// outputTab 是产出页签(批2合并,批7深化):计数行(本轮
// N·本会话 N 个文件)+本轮产出组(空态明示原因+下一步)+
// 本会话产出组(类型徽标/路径/说明·大小·相对时间/打开/
// 定位/···,已不存在明示禁用)+任务工作台段,单滚动列;
// 无产出/无工作台各自明示空状态+下一步,页签恒定不藏。
func (br *inspectorBridge) outputTab(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
		s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill),
			s.Justify(s.Start),
			s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL)),
		).Children(func() {
			br.outputFilesSection(u, tk)
			rkit.Divider(tk)
			br.outputWorkbenchSection(u, tk)
		})
	})
}

// outputEmptyBlock 是产出页空状态块:粗标题+原因+下一步,
// 与子代理页空状态同形。
func outputEmptyBlock(tk *ui.Signal[*theme.Tokens], title, body, next string) {
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Text(title).Style(s.FontSize(13),
			s.FontWeight(s.Weight(600)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.Text
			}))
		inspectorEmptyText(tk, body)
		if next != "" {
			inspectorEmptyText(tk, next)
		}
	})
}

func (br *inspectorBridge) outputFilesSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snapTracked()
		key := fmt.Sprintf("%d|%d|%s|%s|%s|%v|",
			v.OutputTurn, len(v.TurnOutputs),
			v.OutputEmptyBody, v.OutputEmptyNext, v.OutputBotName,
			v.DrawerW <= 360)
		for _, f := range v.Outputs {
			key += f.Path + "\x00" + f.Raw + "\x00" +
				strconv.FormatBool(f.Exists) + "\x00" +
				strconv.Itoa(f.Turn) + "\x00"
		}
		for _, f := range v.TurnOutputs {
			key += "t:" + f.Path + "\x00" + f.Raw + "\x00" +
				strconv.FormatBool(f.Exists) + "\x00"
		}
		return key
	}, func(string) {
		v := br.snap()
		files, turnFiles := v.Outputs, v.TurnOutputs
		narrow := v.DrawerW > 0 && v.DrawerW <= 360
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			// 计数行(设计稿 inspector3):本轮 N 粗字+本会话
			// N 个文件,含 0 恒显示。
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
				s.Width(s.Fill)).Children(func() {
				ui.Text(fmt.Sprintf("本轮 %d", len(turnFiles))).Style(
					s.FontSize(13), s.FontWeight(s.Weight(600)),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
				ui.Text(fmt.Sprintf("· 本会话 %d 个文件", len(files))).Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
			if len(files) == 0 {
				bot := v.OutputBotName
				if bot == "" {
					bot = "机器人"
				}
				outputEmptyBlock(tk, "本会话还没有产出文件",
					"机器人交付文件后会出现在这里，单击打开、右键可定位 / 复制路径 / 预览。",
					"下一步：让"+bot+"把结论落盘成文件，或建立任务工作台。")
				ui.Row().Style(s.Gap(spaceMD)).Children(func() {
					rkit.Button(tk, "去对话派发", rkit.BtnOutline, func() {
						u.closeInspector()
						br.inv()
					})
					plainTextButtonRetained(tk, "查看运行 ›", func() {
						u.openInspector(inspectorTabRun)
						br.inv()
					})
				})
				return
			}
			// 本轮产出组:有文件逐行,无文件明示原因+下一步。
			inspectorSectionHead(tk, "本轮产出", "")
			if len(turnFiles) == 0 {
				outputEmptyBlock(tk, "本轮没有产出文件",
					v.OutputEmptyBody, v.OutputEmptyNext)
			}
			for _, f := range turnFiles {
				outputFileRowRetained(u, tk, br.hostCtx, f, true, narrow)
			}
			// 本会话产出组:全部轮次聚合,说明行带轮次坐标,
			// 轮次未记录明示不冒充。
			inspectorSectionHead(tk, "本会话产出",
				strconv.Itoa(len(files)))
			for _, f := range files {
				outputFileRowRetained(u, tk, br.hostCtx, f, true, narrow)
			}
			inspectorEmptyText(tk,
				"单击文件名或「打开」用系统默认应用打开；右键与 ··· 菜单同口径，键盘可达。")
		})
	})
}

func (br *inspectorBridge) outputWorkbenchSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snapTracked()
		return fmt.Sprintf("%v|%v", v.HasWorkbench, v.HasPreview)
	}, func(string) {
		v := br.snap()
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			inspectorSectionHead(tk, "任务工作台", "")
			if v.HasWorkbench || v.HasPreview {
				u.chatShellBridge().workbenchBodyRetained(u, tk)
				return
			}
			outputEmptyBlock(tk, "还没有任务工作台",
				"机器人建立工作台后，计划、笔记、错误与交付物会出现在这里。",
				"下一步：在对话里派发一个长任务，机器人会建立工作台记录计划与交付物。")
			ui.Row().Style(s.Gap(spaceMD)).Children(func() {
				rkit.Button(tk, "去对话派发", rkit.BtnOutline, func() {
					u.closeInspector()
					br.inv()
				})
			})
		})
	})
}

// capsTab 是能力页签(批2):技能/工具/该机器人插件+记忆块
// 入口+panel.right 插件槽(见 caps_retained.go),旧能力栏
// 页头已去;无机器人且无插件卡时明示空状态。
func (br *inspectorBridge) capsTab(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		return strconv.FormatBool(br.snapTracked().CapsAvailable)
	}, func(string) {
		if br.snap().CapsAvailable {
			capsBr := u.capsBridge()
			capsBr.Builds++
			capsBr.view(u)
			return
		}
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			s.Justify(s.Start), s.Gap(spaceMD),
			s.Padding(style.Pad(spaceXL, space2XL))).Children(func() {
			inspectorSectionHead(tk, "能力", "")
			inspectorEmptyText(tk,
				"当前会话没有绑定机器人，暂无技能、工具与插件清单。")
		})
	})
}
