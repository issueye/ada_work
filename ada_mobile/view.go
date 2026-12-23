package main

import (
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
	headerStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Padding(10, 16), s.Gap(10), s.Width(s.Fill))
	scrollStyle = s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
	contentCol  = s.Of(s.Padding(16, 16, 28, 16), s.Gap(14), s.Width(s.Fill))
	mutedText   = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))

	// 语义色用 LightDark 跟随浅色/深色主题，避免写死单套颜色。
	accentSubtle      = s.LightDark(s.Hex("#efecfe"), s.Hex("#2a2440"))
	accentSoftBorder  = s.LightDark(s.Hex("#d9d2fb"), s.Hex("#3d3566"))
	warningSoftBg     = s.LightDark(s.Hex("#fffaf3"), s.Hex("#2a2114"))
	warningSoftBorder = s.LightDark(s.Hex("#f2d3ae"), s.Hex("#4a3618"))
	infoSoftBg        = s.LightDark(s.Hex("#f7faff"), s.Hex("#182238"))
	infoSoftBorder    = s.LightDark(s.Hex("#c7d7fb"), s.Hex("#2a3d63"))
	thinkingBg        = s.LightDark(s.Hex("#f7f6f2"), s.Hex("#232128"))
	successSoftBg     = s.LightDark(s.Hex("#e8f6ee"), s.Hex("#173326"))
	successSoftBorder = s.LightDark(s.Hex("#c9ecd7"), s.Hex("#25553c"))
)

// primaryStyle 让主按钮使用品牌紫罗兰，而不是 UIArc 默认的黑白主按钮。
func primaryStyle(extra ...s.Attr) []s.Attr {
	base := []s.Attr{
		s.Background(s.Palette.Accent),
		s.TextColor(s.Palette.AccentText),
		s.Hover(s.Background(s.Palette.AccentHover), s.TextColor(s.Palette.AccentText)),
		s.Pressed(s.Background(s.Palette.AccentPressed), s.TextColor(s.Palette.AccentText)),
	}
	return append(base, extra...)
}

func iconLeading(fn func() *ui.SVG) func() {
	return func() { ui.Icon(fn()).Style(s.Size(16)) }
}

func (a *app) view() {
	c := ui.Current()
	a.setPost(c.Post)
	if a.pendingAuto {
		a.pendingAuto = false
		c.Post(a.connect)
	}
	kit.KitProvider(a.appearance, func() {
		ui.Column().Style(fillStyle).Children(func() {
			ui.Show(func() bool { return a.screen.Get() != int(screenChat) }, func() {
				ui.Column().Style(fillStyle).Children(func() {
					ui.Show(func() bool { return a.screen.Get() == int(screenHome) }, a.homeScreen)
					ui.Show(func() bool { return a.screen.Get() == int(screenCaps) }, a.capsScreen)
					ui.Show(func() bool { return a.screen.Get() == int(screenMe) }, a.meScreen)
					a.tabBar()
				})
			})
			ui.Show(func() bool { return a.screen.Get() == int(screenChat) }, a.chatScreen)
			a.botDrawer()
			a.botEditorDialog()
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
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Gap(3), s.Padding(6, 0, 2, 0),
					s.Radius(12), s.Cursor(s.CursorPointer)).
					Style(s.Dynamic(func() s.Attr {
						t := kit.CurrentTokens()()
						if selected {
							return s.TextColor(t.Accent)
						}
						return s.TextColor(t.TextMuted)
					})).
					Role(ui.RoleTab).Label(tabs[i].label).AccessSelected(selected).
					OnClick(func() { a.screen.Set(i) }).Children(func() {
					ui.Box().Style(s.Padding(4, 12), s.Radius(999)).Style(s.Dynamic(func() s.Attr {
						t := kit.CurrentTokens()()
						if selected {
							return s.Background(t.AccentSubtle)
						}
						return s.Background(s.Transparent)
					})).Children(func() {
						ui.Icon(func() *ui.SVG { return tabs[i].icon() }).Style(s.Size(18))
					})
					ui.Text(tabs[i].label).Style(s.FontSize(11), s.FontWeight(s.Semibold))
				})
			}
			// AccessSelected 不是动态样式闭包：切换 Tab 后要让选中态分支真正重建，
			// 否则无障碍树会一直把首个「对话」报成 Selected。
			ui.Show(func() bool { return a.screen.Get() == i }, func() { drawTab(true) }, func() { drawTab(false) })
		}
	})
}

// previewDialog 是全屏图片预览（工具读取的图片点击后打开）。
func (a *app) previewDialog() {
	ui.Show(func() bool { return a.previewOpen.Get() }, func() {
		kit.Dialog(a.previewOpen, kit.ModalOptions{
			Title: "图片预览", CloseLabel: "关闭", Close: kit.Override{Style: []s.Attr{s.Width(44), s.Height(44)}},
		}, func() {
			bmp := a.preview.Get()
			if bmp == nil {
				return
			}
			ui.Box().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Image(bmp).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(420), s.Radius(12))
			})
		})
	})
}

// iconButton 是 44×44 的圆角图标按钮（首页设置入口等），满足移动端最小触控目标。
func iconButton(label string, icon func() *ui.SVG, onClick func()) ui.Element {
	return ui.Box().Style(s.Size(44, 44), s.Radius(13), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Background(s.Palette.Surface), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Role(ui.RoleButton).Label(label).OnClick(onClick).Children(func() {
		ui.Icon(icon()).Style(s.Size(18), s.TextColor(s.Palette.TextMuted))
	})
}

// chipButton 是消息下方的轻量胶囊按钮（复制 / 重试）。
func chipButton(label string, text func() string, onClick func()) ui.Element {
	return ui.Box().Style(s.MinHeight(44), s.Padding(0, 12), s.Radius(12), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(s.Palette.Surface), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Role(ui.RoleButton).Label(label).OnClick(onClick).Children(func() {
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
	})
}

func (a *app) backButton(onClick func()) {
	kit.Button("返回", kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
		Leading: iconLeading(lucide.ArrowLeft),
	}}).OnClick(onClick)
}

// pageHeader 是三个 Tab 页共用的品牌栏：图标块 + 标题 + 副标题 + 右侧插槽。
func pageHeader(icon func() *ui.SVG, title, subtitle string, right func()) {
	pageHeaderWithLead(nil, icon, title, subtitle, right)
}

// pageHeaderWithLead 在品牌栏最左侧再留一个插槽（首页的客户端抽屉入口）。
func pageHeaderWithLead(lead func(), icon func() *ui.SVG, title, subtitle string, right func()) {
	ui.Row().Style(headerStyle).Children(func() {
		if lead != nil {
			lead()
		}
		ui.Box().Style(s.Size(36, 36), s.Radius(11), s.Background(s.Palette.Accent),
			s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
			ui.Icon(icon()).Style(s.Size(19), s.TextColor(s.Palette.AccentText))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(title).Style(s.FontSize(20), s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Text(subtitle).Style(mutedText, s.SingleLine(true))
		})
		if right != nil {
			right()
		}
	})
}

// drawerButton 是页头左侧的抽屉入口：打开客户端与项目组。
func (a *app) drawerButton() {
	iconButton("客户端与项目组", lucide.Menu, a.openDrawer)
}
