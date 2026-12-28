package ui

// 对话骨架真保留式(批 E 第五轮):欢迎空态、标题栏下发丝线、
// 消息区+输入区布局、右上任务浮层插件槽、任务工作台只读浮层、
// 回到底部浮钮与右侧 40px 细轨。标题栏/消息流/输入区各自的
// retained 视图直接挂进本骨架,不再各自经 mui.Custom 挂载;
// mui 帧只折算各桥快照并挂本骨架一处。

import (
	"math"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/ui/rkit"
)

// chatOverlayWidth 是消息区右上角浮动插槽的宽度;展开的插件卡
// 按 100% 填满它,收起的插件只画一枚图标并自己靠右对齐。
// chatOverlayTopMargin 让浮窗离标题分隔线留一点呼吸;
// chatOverlayRightMargin 只留 8 DIP,让右侧浮动插件贴着对话区
// 右边缘停靠,而不是悬在消息中间。
const (
	chatOverlayWidth       float32 = 288
	chatOverlayTopMargin   float32 = 16
	chatOverlayRightMargin float32 = 8
)

// chatRailWidth 是细轨宽度:32px 按钮两侧各留 4px。
// chatRailMinWindow 是显示细轨的最小窗口宽度;低于它正文优先,
// 入口回顶栏。宽稿 1440 显示、窄稿 760 不显示。
const (
	chatRailWidth     float32 = 40
	chatRailMinWindow float32 = 1024
)

// workbenchPanelWidth 与任务浮层同宽,窄窗不挤正文(浮层覆盖)。
const workbenchPanelWidth float32 = 360

type workbenchFileSnap struct {
	Name    string
	Content string
	Exists  bool
}

type chatShellSnapshot struct {
	HasSession    bool
	SidebarOpen   bool
	CreateLabel   string
	ScrollAway    bool
	TodoOverlay   bool
	OverlaySlot   string
	WorkbenchOpen bool
	WorkbenchFile string
	Workbench     []workbenchFileSnap
	RailVisible   bool
	RailHasTodo   bool
	CapsAvailable bool
	CapsOpen      bool
}

type chatShellBridge struct {
	*rkit.Bridge[chatShellSnapshot]
	muiCtx *mui.Context
}

func (u *UI) chatShellBridge() *chatShellBridge {
	if u.chatShellRetained == nil {
		u.chatShellRetained = &chatShellBridge{
			Bridge: rkit.NewBridge[chatShellSnapshot](),
		}
	}
	return u.chatShellBridgeValue()
}

func (u *UI) chatShellBridgeValue() *chatShellBridge { return u.chatShellRetained }

func (br *chatShellBridge) inv() {
	if br.muiCtx != nil {
		br.muiCtx.Invalidate()
	}
}

func (br *chatShellBridge) snap() *chatShellSnapshot {
	if v := br.Snap.Peek(); v != nil {
		return v
	}
	return &chatShellSnapshot{}
}

// chatRailVisible 报告本帧是否显示右侧细轨:宽窗且有可收纳的
// 入口(能力栏或任务计划)才显示,不留空轨。
func (u *UI) chatRailVisible(c *mui.Context) bool {
	width, _ := c.Size()
	if width < chatRailMinWindow {
		return false
	}
	if u.capsAvailable() {
		return true
	}
	sess := u.App.Current()
	return sess != nil && sess.Todo != nil && len(sess.Todo.Steps) > 0
}

// prepareChatShell 折算骨架快照:工作台文件只在浮层开着时读,
// 插件槽只带成员 id 串。
func (u *UI) prepareChatShell(c *mui.Context, tk *theme.Tokens) {
	br := u.chatShellBridge()
	br.muiCtx = c
	snap := &chatShellSnapshot{
		SidebarOpen:   u.sidebarOpen,
		CreateLabel:   u.createButtonLabel(),
		ScrollAway:    u.scrollAway,
		TodoOverlay:   u.todoOverlayOpen,
		RailVisible:   u.chatRailVisible(c),
		CapsAvailable: u.capsAvailable(),
		CapsOpen:      u.capsOpen,
	}
	if sess := u.App.Current(); sess != nil {
		snap.HasSession = true
		snap.RailHasTodo = sess.Todo != nil && len(sess.Todo.Steps) > 0
		if u.workbenchOpen && u.App.HasTaskWorkbench(sess.BotID, sess.ID) {
			files := u.App.ReadTaskWorkbench(sess.BotID, sess.ID)
			if u.workbenchFile == "" && len(files) > 0 {
				u.workbenchFile = files[0].Name
			}
			snap.WorkbenchOpen = true
			snap.WorkbenchFile = u.workbenchFile
			for _, f := range files {
				snap.Workbench = append(snap.Workbench, workbenchFileSnap{
					Name: f.Name, Content: f.Content, Exists: f.Exists,
				})
			}
		}
	}
	if u.Plugins != nil {
		snap.OverlaySlot = u.Plugins.SlotViewIDs(chatplugins.SlotChatOverlayTopRight)
	}
	br.Push(snap, tk)
}

func (br *chatShellBridge) view(u *UI) {
	br.Builds++
	tk := br.Tk
	// 主区全幅铺开,不套圆角卡片外框;与侧栏之间只留一条发丝线,
	// 分层靠底色与分隔线(原 pageFrame 口径,仅对话页)。
	ui.Column().Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Overflow(s.Clip),
		s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			attrs := []s.Attr{s.Background(t.BgContainer)}
			if v := br.Snap.Get(); v != nil && v.SidebarOpen {
				attrs = append(attrs,
					s.BorderWidth(style.Pad(0, 0, 0, 1)),
					s.BorderColor(t.Border), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.HasSession
		}, func() {
			br.chatColumnRetained(u, tk)
		}, func() {
			br.welcomeRetained(u, tk)
		})
	})
}

// welcomeRetained 是没有任何对话时的空工作台:没有预置聊天,
// 只引导添加机器人。
func (br *chatShellBridge) welcomeRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center),
		s.Justify(s.Center), s.Padding(style.Pad(design.Space4XL)),
	).Children(func() {
		ui.DynamicOn(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.CreateLabel
			}
			return ""
		}, func(label string) {
			rkit.EmptyState(tk, lucide.Bot(), "还没有对话",
				"添加一个机器人，选择它的工作目录。消息会交给那个工作区里的进程。",
				func() {
					rkit.Button(tk, label, rkit.BtnPrimary, func() {
						u.openBotDialog()
						br.inv()
					})
				})
		})
	})
}

func (br *chatShellBridge) chatColumnRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	// 标题栏铺满整张卡,下面只放消息 + 输入框。能力清单在宽屏
	// 是主 Row 的第三列(由 Root 在同级追加);普通窗口才以带
	// 遮罩侧页覆盖本卡片。
	u.chatHeaderBridge().view(u)
	rkit.Divider(tk)
	ui.Row().Style(
		s.Grow(1), s.MinHeight(0), s.Align(s.Stretch),
	).Children(func() {
		ui.Column().Style(
			s.Grow(1), s.MinWidth(0), s.Justify(s.Start),
		).Children(func() {
			// 消息区:相对定位锚住右上浮层与回到底部浮钮,
			// 两者绝对定位不进布局、不挤动消息与输入框。
			ui.Column().Style(
				s.Grow(1), s.MinHeight(0), s.Align(s.Center),
				s.Position(s.Relative), s.Justify(s.Start),
			).Children(func() {
				ui.Column().Style(
					s.Grow(1), s.MinHeight(0),
					s.Width(conversationWidth), s.MaxWidth(s.Percent(100)),
					s.Justify(s.Start),
				).Children(func() {
					u.transcriptBridge().view(u)
				})
				br.scrollToEndRetained(u, tk)
				br.chatOverlayRetained(u)
				br.workbenchRetained(u, tk)
			})
			u.composerBridge().view(u)
		})
		// 右侧浮层按钮收进 40px 细轨:发丝分隔线+中性面板钮+
		// 灰图标,宽窗常驻、窄窗不显示(入口回顶栏)。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.RailVisible
		}, func() {
			br.chatRailRetained(u, tk)
		})
	})
}

// scrollToEndRetained 是消息区底部中央的浮动按钮:列表不在
// 末尾时出现,点击回到底部;位于输入框正上方,不占消息布局。
func (br *chatShellBridge) scrollToEndRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.ScrollAway
	}, func() {
		ui.ButtonBase().Label("回到底部").OnClick(func() {
			u.transcriptBridge().scroll.ScrollTo(0, math.MaxFloat32, ui.Smooth)
			u.scrollAway = false
			br.inv()
		}).Style(
			s.Position(s.Absolute), s.Left(s.Percent(50)),
			s.Bottom(space10), s.TranslatePercent(-50, 0), s.ZIndex(2),
			s.Width(32), s.Height(32), s.Radius(16), s.NoShrink(true),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid), s.TextColor(t.TextSecondary),
					s.Hover(s.Background(t.PrimaryBg)))
			}),
		).Children(func() {
			ui.Icon(lucide.ChevronDown()).Style(
				s.Width(15), s.Height(15), s.NoShrink(true))
		})
	})
}

// chatOverlayRetained 把 chat.overlay.top_right 的插件视图浮在
// 消息区右上角:绝对定位退出布局,不盖出占位、不挤动消息与
// 输入框;各卡自己在「当前会话无关」时整卡不渲染,宿主不为
// 某张卡判断业务条件。浮层默认收起,顶栏「任务」按钮或右侧
// 细轨展开;浮卡贴消息区右缘(细轨左侧),不盖细轨按钮。
func (br *chatShellBridge) chatOverlayRetained(u *UI) {
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.TodoOverlay && v.OverlaySlot != ""
	}, func() {
		ui.Column().Style(
			s.Position(s.Absolute), s.Top(chatOverlayTopMargin),
			s.Right(chatOverlayRightMargin), s.ZIndex(2),
			s.Width(chatOverlayWidth), s.Gap(spaceLG), s.NoShrink(true),
			s.Justify(s.Start),
		).Children(func() {
			ui.DynamicOn(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.OverlaySlot
				}
				return ""
			}, func(string) {
				if u.Plugins != nil {
					u.Plugins.DrawRetained(chatplugins.SlotChatOverlayTopRight)
				}
			})
		})
	})
}

// workbenchRetained 是任务工作台只读浮层:顶栏「工作台」展开,
// 消息区右上浮卡内按四文件页签只读查看 plan/notes/errors/
// deliverable。只读不编辑,弹窗深度 0(浮层页内展开)。
func (br *chatShellBridge) workbenchRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.WorkbenchOpen
	}, func() {
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			var b strings.Builder
			b.WriteString(v.WorkbenchFile)
			for _, f := range v.Workbench {
				b.WriteString("\x00" + f.Name + "\x00" +
					strconv.FormatBool(f.Exists) + "\x00" + f.Content)
			}
			return b.String()
		}, func(string) {
			snap := br.snap()
			ui.Column().Style(
				s.Position(s.Absolute), s.Top(chatOverlayTopMargin),
				s.Right(chatOverlayRightMargin), s.ZIndex(3),
				s.Width(workbenchPanelWidth), s.MaxWidth(s.Percent(92)),
				s.Gap(spaceSM), s.NoShrink(true), s.Padding(style.Pad(spaceLG)),
				s.Radius(design.RadiusDialog), s.Justify(s.Start),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.Background(t.BgContainer),
						s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
						s.BorderStyle(s.Solid))
				}),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
					ui.Text("任务工作台（只读）").Style(
						s.FontSize(fontCaption), s.FontWeight(s.Weight(600)),
						s.Grow(1), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					plainTextButtonRetained(tk, "关闭", func() {
						u.workbenchOpen = false
						br.inv()
					})
				})
				// 四文件页签:纯文字钮,选中态提亮,不用强调色块。
				ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center)).Children(func() {
					for _, f := range snap.Workbench {
						name := f.Name
						label := name
						if !f.Exists {
							label = name + "（缺失）"
						}
						plainTextButtonRetainedState(tk, label,
							name == snap.WorkbenchFile, func() {
								u.workbenchFile = name
								br.inv()
							})
					}
				})
				for _, f := range snap.Workbench {
					if f.Name != snap.WorkbenchFile {
						continue
					}
					content := f.Content
					if !f.Exists {
						content = "（文件不存在：工作台目录在，但这个文件还没生成或已被删）"
					} else if content == "" {
						content = "（空文件）"
					}
					ui.ScrollView().Style(
						s.Height(320), s.NoShrink(true), s.MinHeight(0),
					).Children(func() {
						ui.Text(content).Style(
							s.FontSize(fontCaption), s.LineHeight(1.5),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextSecondary
							}))
					})
				}
				ui.Text("plan 为宿主快照勿手改；过程笔记在 notes/errors，产物证据在 deliverable。").Style(
					s.FontSize(11),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextQuaternary }))
			})
		})
	})
}

// chatRailRetained 是右侧细轨本体:任务浮层与能力栏两个中性
// 面板钮纵向排。窄窗不显示细轨,入口回到顶栏,不挤压正文。
func (br *chatShellBridge) chatRailRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(
		s.Width(chatRailWidth), s.NoShrink(true), s.Height(s.Fill),
		s.Align(s.Center), s.Gap(spaceLG),
		s.Padding(style.Pad(spaceLG, 0)), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainer),
				s.BorderWidth(style.Pad(0, 0, 0, 1)),
				s.BorderColor(t.BorderSecondary), s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.RailHasTodo
		}, func() {
			ui.DynamicOn(func() bool {
				v := br.Snap.Get()
				return v != nil && v.TodoOverlay
			}, func(open bool) {
				chatRailButtonRetained(tk, lucide.ListTodo(), "任务浮层", open, func() {
					u.todoOverlayOpen = !u.todoOverlayOpen
					br.inv()
				})
			})
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.CapsAvailable
		}, func() {
			ui.DynamicOn(func() bool {
				v := br.Snap.Get()
				return v != nil && v.CapsOpen
			}, func(open bool) {
				icon, label := lucide.PanelRightOpen(), "展开能力栏"
				if open {
					icon, label = lucide.PanelRightClose(), "收起能力栏"
				}
				chatRailButtonRetained(tk, icon, label, open, func() {
					u.capsOpen = !u.capsOpen
					u.capsDetail = ""
					u.capsQuery = ""
					br.inv()
				})
			})
		})
	})
}

// chatRailButtonRetained 是一枚细轨按钮:32×32 中性面板钮,
// 灰图标;展开态底色抬一档、图标提亮,不用强调色块。
func chatRailButtonRetained(tk *ui.Signal[*theme.Tokens], icon *ui.SVG,
	label string, active bool, onClick func()) {
	ui.ButtonBase().Label(label).Tooltip(label).OnClick(onClick).Style(
		s.Width(32), s.Height(32), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if active {
				return s.Of(s.Background(design.SelectedSurface(t)),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid), s.TextColor(t.Text))
			}
			return s.Of(s.Background(t.BgContainerSecondary),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid), s.TextColor(t.TextSecondary),
				s.Hover(s.Background(design.HoverSurface(t))))
		}),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(16), s.Height(16), s.NoShrink(true))
	})
}
