package main

import (
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	fillStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	// screenStyle 是底部 Tab 页的内容区：只占「头部 + 滚动内容 + 固定底栏」里
	// 中间剩下的高度，MinHeight(0) 让中间的长列表真正滚动而不是把底栏顶出窗口。
	screenStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	headerStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Padding(10, 14), s.Gap(8), s.Width(s.Fill),
		s.Shrink(0), s.Background(brandHeaderBg), s.BorderWidth(0, 0, 1, 0), s.BorderColor(brandHeaderBorder))
	scrollStyle = s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
	contentCol  = s.Of(s.Padding(16, 16, 28, 16), s.Gap(14), s.Width(s.Fill))
	mutedText   = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	// 以下软底/发丝线与桌面灰阶令牌同值(UI v2 批4):面板档
	// #F0F0F2/#202226、边框次级 #E9E9ED/#1F2024;语义软底按桌面
	// applyStatuses 的混色比例(底 8.5%/边 28%)预混。绿/黄/红
	// 只表达成功、警告与危险,信息底走靛蓝淡底。
	surfaceMutedFill  = s.LightDark(s.Hex("#F0F0F2"), s.Hex("#202226"))
	borderSubtleInk   = s.LightDark(s.Hex("#E9E9ED"), s.Hex("#1F2024"))
	accentSubtle      = s.LightDark(s.Hex("#EFF0FB"), s.Hex("#1C1F2C"))
	warningSoftBg     = s.LightDark(s.Hex("#F6F2EA"), s.Hex("#23201A"))
	warningSoftBorder = s.LightDark(s.Hex("#E3D3B9"), s.Hex("#4B3F28"))
	infoSoftBg        = s.LightDark(s.Hex("#EFF0FB"), s.Hex("#1C1F2C"))
	infoSoftBorder    = s.LightDark(s.Hex("#C6CBEF"), s.Hex("#313556"))
	thinkingBg        = s.LightDark(s.Hex("#F0F0F2"), s.Hex("#202226"))
)

// primaryStyle 让主按钮使用单一靛蓝强调色(与桌面同值)，而不是 UIArc 默认紫罗兰。
// UIArc 主按钮默认对禁用态整体半透明（深色下会变成一颗灰白圆钮）；这里改为明确的
// SurfaceMuted 底 + TextMuted 字，保持文字对比度与「当前不可点」语义。
func primaryStyle(extra ...s.Attr) []s.Attr {
	base := []s.Attr{
		s.Background(s.Palette.Accent),
		s.TextColor(s.Palette.AccentText),
		s.Hover(s.Background(s.Palette.AccentHover), s.TextColor(s.Palette.AccentText)),
		s.Pressed(s.Background(s.Palette.AccentPressed), s.TextColor(s.Palette.AccentText)),
		s.Disabled(s.Opacity(1), s.Background(surfaceMutedFill), s.TextColor(s.Palette.TextMuted),
			s.BorderColor(s.Palette.Border), s.Shadow(s.BoxShadow{})),
	}
	return append(base, extra...)
}

func iconLeading(fn func() *ui.SVG) func() {
	return func() { ui.Icon(fn()).Style(s.Size(16)) }
}

func (a *app) view() {
	c := ui.Current()
	a.uiCtx = c
	a.setPost(c.Post)
	// Android 系统返回键：mygo 先以 Escape 关弹窗/抽屉层，再以 KeyBack
	// 送进内容。只在返回键应被应用消费时注册快捷键；首页不注册，
	// 返回键不被消费、由系统退出应用（见 handleBack）。
	ui.Show(func() bool { return a.backConsumable() }, func() {
		ui.Shortcut(0, ui.KeyBack, func() { a.handleBack() })
	})
	// Toast 放在输入区/底栏上方，避免遮挡发送键与底部 Tab。
	ui.ToastViewport(func(v ui.Element) {
		v.Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(96),
			s.Align(s.Center), s.Gap(8))
	})
	if a.pendingAuto {
		a.pendingAuto = false
		c.Post(a.connect)
	}
	a.brandProvider(func() {
		ui.Column().Style(fillStyle).Children(func() {
			ui.Show(func() bool { return a.screen.Get() != int(screenChat) }, func() {
				ui.Column().Style(fillStyle).Children(func() {
					ui.Show(func() bool { return a.screen.Get() == int(screenHome) }, a.homeScreen)
					ui.Show(func() bool { return a.screen.Get() == int(screenCaps) }, a.capsScreen)
					ui.Show(func() bool { return a.screen.Get() == int(screenMe) }, a.meScreen)
					a.tabBar()
				})
			})
			ui.Show(func() bool { return a.screen.Get() == int(screenChat) }, func() {
				// 聊天页内直接跳到另一会话（如其他会话待确认横幅、通知点击）时 screen 不变，
				// 必须按 sessionID 作为 key 重建子树，否则模型切到了 B、界面还画着 A。
				chats := ui.NewMemoFunc(func() []*chatState {
					st := a.currentChat.Get()
					if st == nil {
						return nil
					}
					return []*chatState{st}
				}, func(x, y []*chatState) bool {
					if len(x) != len(y) {
						return false
					}
					return len(x) == 0 || x[0] == y[0]
				})
				ui.For(chats, func(st *chatState) string { return st.sessionID }, func(st *chatState) {
					a.chatScreen(st)
				})
				ui.Show(func() bool { return a.currentChat.Get() == nil }, func() {
					ui.Column().Style(fillStyle).Children(func() {
						kit.EmptyState("没有打开的对话", kit.NoticeOptions{Description: "返回会话列表，选择一个对话。"})
					})
				})
			})
			a.botDrawer()
			a.previewDialog()
		})
	})
}

// tabBar 是底部三个 Tab：对话 / 能力 / 我的。
func (a *app) tabBar() {
	type tabDef struct {
		label string
		icon  func() *ui.SVG
	}
	tabs := []tabDef{
		{"对话", lucide.MessageSquare},
		{"能力", lucide.Sparkles},
		{"我的", lucide.UserRound},
	}
	// 底部导航不参与中间 ScrollView 的滚动：两条都禁止在剩余空间不足时被压缩，
	// 与上面的 screenStyle（Grow + MinHeight(0)）一起形成「头部 / 滚动内容 / 固定底栏」。
	kit.Separator(s.Shrink(0))
	ui.Row().Style(s.Width(s.Fill), s.Background(s.Palette.Surface), s.Gap(4), s.Align(s.Center), s.Padding(4, 18, 8, 18), s.Shrink(0)).Children(func() {
		for i := range tabs {
			i := i
			drawTab := func(selected bool) {
				ui.Column().Style(s.Grow(1), s.MinHeight(52), s.Align(s.Center), s.Justify(s.Center), s.Gap(3), s.Padding(5, 0),
					s.Radius(12), s.Cursor(s.CursorPointer),
					s.Pressed(s.Background(s.Palette.SurfacePressed))).
					Style(s.Dynamic(func() s.Attr {
						t := kit.CurrentTokens()()
						if selected {
							return s.TextColor(t.Accent)
						}
						return s.TextColor(t.TextMuted)
					})).
					Role(ui.RoleTab).Label(func() string {
					if i == int(screenHome) {
						label := tabs[i].label
						if n := a.pendingCount(); n > 0 {
							label += "，" + strconv.Itoa(n) + " 项待确认"
						}
						if n := a.unreadCount(); n > 0 {
							label += "，" + strconv.Itoa(n) + " 个会话未读"
						}
						return label
					}
					return tabs[i].label
				}).AccessSelected(selected).
					OnClick(func() { a.screen.Set(i) }).Children(func() {
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Icon(func() *ui.SVG { return tabs[i].icon() }).Style(s.Size(21))
						// 「对话」Tab 待审批角标：在能力/我的页也能感知有审批在等。
						ui.Show(func() bool { return i == int(screenHome) && a.pendingCount() > 0 }, func() {
							ui.Box().Style(s.MinWidth(18), s.Height(18), s.Padding(0, 5), s.Radius(9),
								s.Background(s.Palette.Danger), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.Text(func() string { return strconv.Itoa(a.pendingCount()) }).
									Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Background))
							})
						})
						// 未读点：无待确认角标时以小圆点提示有会话新回复。
						ui.Show(func() bool {
							return i == int(screenHome) && a.pendingCount() == 0 && a.unreadCount() > 0
						}, func() {
							ui.Box().Style(s.Size(8, 8), s.Radius(4), s.Background(s.Palette.Danger), s.Shrink(0))
						})
					})
					ui.Text(tabs[i].label).Style(s.FontSize(12), s.FontWeight(s.Semibold))
				})
			}
			// AccessSelected 不是动态样式闭包：切换 Tab 后要让选中态分支真正重建，
			// 否则无障碍树会一直把首个「对话」报成 Selected。
			ui.Show(func() bool { return a.screen.Get() == i }, func() { drawTab(true) }, func() { drawTab(false) })
		}
	})
}

// previewDialog 是全屏图片预览（工具读取的图片点击后打开）：双指捏合
// 或页脚按钮缩放（1–4 倍）、放大后可拖动平移、按原始字节保存到系统
// 选择的位置。仍是唯一覆盖层，弹窗深度 ≤1；页脚按钮均为 44 高。
func (a *app) previewDialog() {
	ui.Show(func() bool { return a.previewOpen.Get() }, func() {
		kit.Dialog(a.previewOpen, kit.ModalOptions{
			Title: "图片预览", CloseLabel: "关闭", Close: kit.Override{Style: []s.Attr{s.Width(44), s.Height(44)}},
		}, func() {
			// 按图片指针键控重建：预览开着时换一张图也要刷新内容与
			// 保存按钮状态，不能停留在上一张的闭包里。
			imgs := ui.NewMemoFunc(func() []*toolImage {
				if img := a.preview.Get(); img != nil && img.bmp != nil {
					return []*toolImage{img}
				}
				return nil
			}, func(x, y []*toolImage) bool {
				return len(x) == len(y) && (len(x) == 0 || x[0] == y[0])
			})
			ui.For(imgs, func(img *toolImage) *toolImage { return img }, func(img *toolImage) {
				a.previewBody(img)
			})
		})
	})
}

// previewBody 是预览对话框主体：图片区 + 页脚缩放/保存。
func (a *app) previewBody(img *toolImage) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		// 图片区：捏合缩放 + 拖动平移，溢出裁剪在圆角框内。
		box := ui.Box().Style(s.Width(s.Fill), s.Height(420), s.Radius(12),
			s.Overflow(s.Clip), s.Align(s.Center), s.Justify(s.Center),
			s.Background(surfaceMutedFill)).
			Role(ui.RoleImage).Label("预览图片，双指捏合可缩放").
			OnPinch(func(p ui.Pinch) { a.zoomPreview(p.Scale) })
		box.Children(func() {
			ui.Image(img.bmp).Fit(ui.Contain).
				Style(s.Width(s.Fill), s.Height(420)).
				Style(s.Dynamic(func() s.Attr {
					return s.Scale(a.previewScale.Get())
				})).
				Draggable(a.previewOffset, ui.DraggableOptions{
					Bounds: &ui.Rect{X: -600, Y: -600, W: 1200, H: 1200},
				})
		})
		// 页脚：缩小 / 倍率 / 放大 / 重置 / 保存，全部 44 触控。
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			previewFooterButton("缩小图片", lucide.ZoomOut, func() { a.zoomPreview(1 / 1.5) })
			ui.Text(func() string { return previewZoomLabel(a.previewScale.Get()) }).
				Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.MinWidth(52),
					s.TextColor(s.Palette.TextMuted))
			previewFooterButton("放大图片", lucide.ZoomIn, func() { a.zoomPreview(1.5) })
			previewFooterButton("重置缩放", lucide.Maximize, a.resetPreviewZoom)
			ui.Spacer()
			ui.Show(func() bool { return len(img.data) > 0 }, func() {
				kit.Button(func() string {
					if a.previewSaving.Get() {
						return "保存中…"
					}
					return "保存图片"
				}, kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
					Style:   primaryStyle(s.MinHeight(44), s.Padding(0, 14)),
					Leading: iconLeading(lucide.Download),
				}}).Disabled(func() bool { return a.previewSaving.Get() }).
					OnClick(a.savePreviewImage)
			}, func() {
				// 没有原始字节（如仅位图）时明示不支持保存，
				// 不放一个点了没反应的假按钮。
				ui.Text("此图片不支持保存").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})
		ui.Text("双指捏合缩放，放大后可拖动查看细节。").
			Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
	})
}

// previewFooterButton 是预览页脚的 44×44 图标按钮。
func previewFooterButton(label string, icon func() *ui.SVG, onClick func()) {
	ui.Box().Style(s.Size(44, 44), s.Radius(12), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Role(ui.RoleButton).Label(label).OnClick(onClick).Children(func() {
		ui.Icon(icon()).Style(s.Size(18), s.TextColor(s.Palette.TextMuted))
	})
}

// headerIconButton 是品牌头部上的 44×44 幽灵图标按钮：图标用 LOGO 墨/纸对比色，
// 悬停/按下用同色系浅层反馈，保证在暖砂与深墨两种头部背景上都清晰可读。
func headerIconButton(label string, icon func() *ui.SVG, onClick func()) ui.Element {
	return ui.Box().Style(s.Size(44, 44), s.Radius(14), s.Background(s.Transparent), s.Shrink(0),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(brandHeaderHover)), s.Pressed(s.Background(brandHeaderPressed))).
		Role(ui.RoleButton).Label(label).OnClick(onClick).Children(func() {
		ui.Icon(icon()).Style(s.Size(20), s.TextColor(brandHeaderFg))
	})
}

// chipButton 是消息下方的轻量胶囊按钮（复制 / 重试）。
func chipButton(label string, text func() string, onClick func()) ui.Element {
	return ui.Box().Style(s.MinWidth(44), s.MinHeight(44), s.Padding(0, 8), s.Radius(10),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(s.Transparent), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Role(ui.RoleButton).Label(label).OnClick(onClick).Children(func() {
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent))
	})
}

// pageHeaderWithLead 在品牌栏最左侧再留一个插槽（首页的客户端抽屉入口）。
// subtitle 可传字符串，也可传 func() string 绑定（连接后才有的服务端
// 信息必须走绑定，否则页头只建一次会冻结在未连接时的文案）。
func pageHeaderWithLead(lead func(), icon func() *ui.SVG, title string, subtitle any, right func()) {
	ui.Row().Style(headerStyle).Children(func() {
		if lead != nil {
			lead()
		}
		ui.Icon(icon()).Style(s.Size(24), s.TextColor(brandHeaderFg), s.Shrink(0))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(title).Style(s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(brandHeaderFg), s.SingleLine(true))
			subStyle := []s.Attr{s.FontSize(12), s.TextColor(brandHeaderSubtitle), s.SingleLine(true)}
			switch sub := subtitle.(type) {
			case func() string:
				ui.Text(sub).Style(subStyle...)
			case string:
				ui.Text(sub).Style(subStyle...)
			}
		})
		if right != nil {
			right()
		}
	})
}

// drawerButton 是页头左侧的抽屉入口：打开客户端与分组。
func (a *app) drawerButton() {
	headerIconButton("客户端与分组", lucide.Menu, a.openDrawer)
}

// inlineConfirmBar 是破坏性操作的页面内联确认条（代替弹窗，深度恒为 0）：
// 只在当前待确认操作属于 kinds 时展开，说明后果并给取消/确认两个 44 高按钮。
func (a *app) inlineConfirmBar(kinds ...confirmKind) {
	ui.Show(func() bool {
		req := a.confirmAction.Get()
		for _, k := range kinds {
			if req.kind == k {
				return true
			}
		}
		return false
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.Radius(14), s.BorderWidth(1),
			s.Background(warningSoftBg), s.BorderColor(warningSoftBorder)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Icon(lucide.TriangleAlert()).Style(s.Size(15), s.TextColor(s.Palette.Warning), s.Shrink(0))
				ui.Text(func() string { return a.confirmText(a.confirmAction.Get()) }).
					Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.LineHeight(1.4), s.Grow(1), s.MinWidth(0))
			})
			ui.Row().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
				kit.Button("取消", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
					Style: []s.Attr{s.Grow(1), s.MinHeight(44)},
				}}).OnClick(a.cancelPendingAction)
				kit.Button(func() string { return confirmButtonLabel(a.confirmAction.Get().kind) },
					kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
						Style: primaryStyle(s.Grow(1), s.MinHeight(44)),
					}}).OnClick(a.confirmPendingAction)
			})
		})
	})
}
