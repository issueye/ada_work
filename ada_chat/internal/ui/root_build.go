package ui

// root_build.go 是窗口 retained 布局(批 E 收尾):Build 只跑一次,
// 路由切换靠帧同步的 route 信号 DynamicOn 重建主区;弹窗/抽屉/
// 托盘/预览/toast 常驻挂载,开合靠各自信号。帧(Root)只折算
// 快照推桥与同步信号,不再描述元素树。

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/hostui"
	"ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// Root 返回窗口宿主根:帧 + retained 布局。
func (u *UI) Root() hostui.Root {
	return hostui.Root{Frame: u.frame, Build: u.build}
}

// routeSig 是主区路由信号(帧同步)。
func (u *UI) routeSig() *ui.Signal[string] {
	if u.routeSignal == nil {
		u.routeSignal = ui.NewSignal("")
	}
	return u.routeSignal
}

// slotIDsSig 是插件槽位成员信号(帧同步,全部槽位 id 串)。
func (u *UI) slotIDsSig() *ui.Signal[string] {
	if u.slotIDsSignal == nil {
		u.slotIDsSignal = ui.NewSignal("")
	}
	return u.slotIDsSignal
}

// capsDrawerSig 是能力抽屉覆盖形态开合信号(帧同步)。
func (u *UI) capsDrawerSig() *ui.Signal[bool] {
	if u.capsDrawerSignal == nil {
		u.capsDrawerSignal = ui.NewSignal(false)
	}
	return u.capsDrawerSignal
}

// winWidthSig 是窗口宽度信号(帧同步,设置页居中留白用)。
func (u *UI) winWidthSig() *ui.Signal[float32] {
	if u.winWidthSignal == nil {
		u.winWidthSignal = ui.NewSignal[float32](0)
	}
	return u.winWidthSignal
}

// invalidateHost 经宿主上下文请求下一帧(retained 动作回调)。
func (u *UI) invalidateHost() {
	if u.hostCtx != nil {
		u.hostCtx.Invalidate()
	}
}

// setRoute 同步路由信号(等值跳过)。
func (u *UI) setRoute(route string) {
	if sig := u.routeSig(); sig.Peek() != route {
		sig.Set(route)
	}
}

// modalKeys 是全部常驻弹窗壳 key(与各 dialog 帧入口 modalPush 对应)。
var modalKeys = []string{
	"component-versions", "rename", "delete-session", "bot",
	"collab-remove", "collab-delete", "context", "bot-delete",
	"skill-audit", "settings-leave", "logs", "approval",
	"bg-exec", "inbox", "provider-editor", "model-editor",
	"provider-delete", "model-delete",
}

// build 建 retained 布局(只跑一次)。
func (u *UI) build(c *hostui.Context) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(func() string { return u.routeSig().Get() },
			func(route string) { u.routeMount(c, route) })
		// 常驻浮层:能力抽屉(覆盖形态)位于普通内容之上、弹窗之下。
		u.capsDrawerMount()
		for _, key := range modalKeys {
			u.modalMount(key)
		}
		// 子代理面板在抽屉之下(详情开抽屉,关抽屉回面板);
		// 子代理/插件抽屉与左侧插件托盘常驻(滑入动画靠 Animated)。
		absoluteMount(func() { u.subPanelBridge().panelView(u) })
		absoluteMount(func() { u.subagentBridge().drawerView(u) })
		absoluteMount(func() { u.pluginTrayBridge().drawerView(u) })
		absoluteMount(func() {
			br := u.pluginTrayBridge()
			br.Builds++
			br.trayView(u)
		})
		// 插件自绘弹窗常驻画布 + 图片预览 + toast(顶部居中)。
		u.slotMount(plugins.SlotDialogLayer)
		u.previewBridge().view(u)
		u.toastsMount(c)
	})
}

// absoluteMount 把 retained 子树铺满窗口(抽屉/托盘壳自带定位)。
func absoluteMount(view func()) {
	// PassThrough:空抽屉壳不拦截下层右键/滚动,子件仍可点。
	ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
	).Children(view)
}

// growMount 把整页 retained 子树放进主区剩余空间。
func growMount(view func()) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(view)
}

// routeMount 按路由挂主区布局。
func (u *UI) routeMount(c *hostui.Context, route string) {
	switch {
	case route == "pet":
		u.petMount()
		return
	case route == "pluginwin":
		u.pluginWindowMount()
		return
	case route == "settingswin":
		u.titleBarMount()
		growMount(func() { u.settingsMount() })
		return
	}
	u.titleBarMount()
	switch route {
	case "onboard", "onboard-settings", "onboard-provider":
		if route == "onboard-settings" {
			growMount(func() { u.settingsMount() })
		} else if route == "onboard-provider" {
			u.providerPageMount()
		} else {
			growMount(func() {
				br := u.onboardBridge()
				br.Builds++
				br.view(u)
			})
		}
		u.footerMount()
		return
	case "settings":
		growMount(func() { u.settingsMount() })
		u.footerMount()
		return
	}
	// 主工作区:侧栏 + 主区(+宽屏能力停靠列)。
	ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		u.sidebarMount(c)
		switch {
		case route == "provider":
			u.providerPageMount()
		case route == "pluginlist":
			growMount(func() { u.pluginListBridge().view(u) })
		case route == "memory":
			growMount(func() {
				br := u.memoryBridge()
				br.Builds++
				br.view(u)
			})
		case route == "collab":
			growMount(func() {
				u.pageFrameMount(u.collabBridge().Tk, func() { u.collabMount() })
			})
		case route == "board":
			growMount(func() {
				br := u.boardBridge()
				br.Builds++
				br.view(u)
			})
		case len(route) > 11 && route[:11] == "pluginpage:":
			owner := route[11:]
			growMount(func() { u.pluginPageMount(owner) })
		default: // chat / chat-capsdock
			growMount(func() { u.chatShellBridge().view(u) })
			if route == "chat-capsdock" {
				u.capsDockMount()
			}
		}
	})
	u.footerMount()
}

func (u *UI) titleBarMount() {
	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
		br := u.titleBarBridge()
		br.Builds++
		br.view(u)
	})
}

func (u *UI) footerMount() {
	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
		br := u.compBridge()
		br.Builds++
		br.footerView(u)
	})
}

// providerPageMount 挂供应商整页:pageFrame + 页头 + 内容。
func (u *UI) providerPageMount() {
	growMount(func() {
		br := u.providerBridge()
		u.pageFrameMount(br.Tk, func() {
			u.pageHeaderMount(br.Tk, pageHeaderSpec{Title: "供应商", Actions: func() {
				rkit.BackButton(br.Tk, "返回对话", func() {
					u.providerPageOpen = false
					u.invalidateHost()
				})
			}})
			pageHeaderRule(br.Tk)
			u.providerMount()
		})
	})
}

// sidebarMount 挂侧栏:窄轨/宽栏按快照信号切换,宽度走样式绑定
// (拖拽不重建),搜索浮层按快照开合。
func (u *UI) sidebarMount(c *hostui.Context) {
	br := u.sidebarBridge()
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil || !v.SidebarOpen {
			return "closed"
		}
		// 窄轨按本窗尺寸判定(多窗/多 Tester 共用 UI 时快照
		// Narrow 会被最后跑帧的窗覆盖,布局不能跟它走)。
		if c != nil && c.Beta() != nil {
			if w := c.Beta().Size().Get().Width; w > 0 && w < sidebarRailBreakpoint {
				return "rail"
			}
		} else if v.Narrow {
			return "rail"
		}
		return "wide"
	}, func(mode string) {
		switch mode {
		case "rail":
			ui.Column().Style(s.Width(sidebarRailWidth), s.NoShrink(true),
				s.Height(s.Fill)).Children(func() {
				br.Builds++
				br.railView(u)
			})
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.RailSearch
			}, func() {
				absoluteMount(func() { br.railSearchView(u) })
			})
		case "wide":
			ui.Column().Style(s.NoShrink(true), s.Height(s.Fill),
				s.Dynamic(func() s.Attr {
					w := float32(sidebarDefault)
					if v := br.Snap.Get(); v != nil && v.Width > 0 {
						w = v.Width
					}
					return s.Width(w)
				})).Children(func() {
				br.Builds++
				br.wideView(u)
			})
		default:
			ui.Box().Style(s.Width(0), s.NoShrink(true))
		}
	})
}

// toastsMount 挂提示层:顶部居中浮现,不压发送区与页签行。
func (u *UI) toastsMount(c *hostui.Context) {
	tk := u.frameTkSig()
	ui.Show(func() bool { return len(c.ToastsSignal().Get()) > 0 }, func() {
		ui.Overlay(func() {
			ui.Column().Style(
				s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(44),
				s.Align(s.Center), s.Gap(8),
			).Children(func() {
				ui.For(func() []hostui.ToastItem { return c.ToastsSignal().Get() },
					func(t hostui.ToastItem) int { return t.ID },
					func(t hostui.ToastItem) { u.toastCardMount(c, tk, t) })
			})
		})
	})
}

func (u *UI) toastCardMount(c *hostui.Context, tk *ui.Signal[*theme.Tokens], t hostui.ToastItem) {
	ui.Row().Style(
		s.Align(s.Center), s.Gap(10), s.Radius(8),
		s.PaddingX(14), s.PaddingY(10), s.MaxWidth(520),
		s.Dynamic(func() s.Attr {
			v := tk.Get()
			return s.Of(s.Background(v.BgLayout),
				s.BorderWidth(1), s.BorderColor(v.BorderSecondary), s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				v := tk.Get()
				dot := v.InfoText
				switch t.Kind {
				case "success":
					dot = v.Success
				case "warning":
					dot = v.Warning
				case "error":
					dot = v.Error
				}
				return s.Background(dot)
			}))
		ui.Column().Style(s.Gap(2), s.Grow(1)).Children(func() {
			if t.Title != "" {
				ui.Text(t.Title).Style(s.FontSize(13), s.FontWeight(600),
					rkit.Fg(tk, func(v *theme.Tokens) s.Color { return v.Text }))
			}
			if t.Description != "" {
				ui.Text(t.Description).Style(s.FontSize(12),
					rkit.Fg(tk, func(v *theme.Tokens) s.Color { return v.TextSecondary }))
			}
		})
		if t.Action != "" && t.OnAction != nil {
			act := t.OnAction
			ui.ButtonBase().Label(t.Action).OnClick(func() {
				act()
				u.dismissToast(c, t)
			}).Style(s.Height(26), s.PaddingX(10), s.Radius(6),
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				rkit.Fg(tk, func(v *theme.Tokens) s.Color { return v.PrimaryText }),
			).Children(func() {
				ui.Text(t.Action).Style(s.FontSize(12))
			})
		}
		ui.ButtonBase().Label("关闭提示").OnClick(func() {
			u.dismissToast(c, t)
		}).Style(s.Width(24), s.Height(24), s.Radius(6),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			rkit.Fg(tk, func(v *theme.Tokens) s.Color { return v.TextTertiary }),
		).Children(func() {
			ui.Text("✕").Style(s.FontSize(11))
		})
	})
}

// dismissToast 按内容关一条提示(队列下标随过期变化,不存下标)。
func (u *UI) dismissToast(c *hostui.Context, t hostui.ToastItem) {
	for i, item := range c.Toasts() {
		if item.Title == t.Title && item.Description == t.Description && item.Kind == t.Kind {
			c.DismissToast(i)
			break
		}
	}
	u.invalidateHost()
}
