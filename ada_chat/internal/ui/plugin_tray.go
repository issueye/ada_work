package ui

// 左侧插件抽屉:侧栏底部「插件」按钮打开的启动器。
//
// 为什么单独做一个抽屉:
//   - 插件会越装越多,它们的入口不该混在原生导航里(机器人 / 会话 / 用户菜单),
//     否则用户分不清「这是应用自带的功能」还是「装上去的插件」;
//   - 抽屉是插件专属的一侧:原生一侧只留自己的东西,插件集中在这里;
//   - 图标栅格比列表更省纵向空间,一屏能放下十几个插件。
//
// 进入规则见 enterPlugin:有 page.main 的开整页,有 drawer.right 的开右侧抽屉,
// 两者都没有的插件是「在对话里按需出现」的(待办 / 用量 / 回顾…),
// 点它打开插件列表并高亮那一行——槽位、能力与启停开关都在那里。

import (
	"sort"
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/plugin"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/motion"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/plugins"
	"ada_chat/internal/ui/kit"
)

// pluginTrayState 记录抽屉的进出动画;和子代理抽屉一样,关闭时要再构建几帧
// 让面板滑出去,不能一关就停止构建。
type pluginTrayState struct {
	shown, closing, entered bool
}

const (
	// 托盘只比默认侧栏略宽，三列 72px 图标栅格仍完整容纳；不再大幅压到
	// 主工作区。它仍是叠加层，配合遮罩明确暂时让底层内容退后。
	pluginTrayWidth     = 260
	pluginTrayTileWidth = 72
)

// pluginTray 画左侧插件抽屉。它盖在侧栏上,不铺遮罩(Esc、× 或再点一次入口关闭)。
func (u *UI) pluginTray(c *mui.Context, tk *theme.Tokens) {
	st := mui.Local(mui.Box(c).Absolute().Size(0, 0), "plugin-tray",
		func() pluginTrayState { return pluginTrayState{} })
	if u.pluginTrayUp {
		st.shown, st.closing = true, false
	} else if st.shown {
		st.closing = true
	}
	if !st.shown {
		return
	}

	gone := false
	mui.Overlay(c, func() {
		// 遮罩随抽屉进出淡入淡出；点击空白让底层退出，而不是看似还能操作被
		// 截断的半个标题/输入框。
		scrim := mui.Box(c).Absolute().Top(TitleBarHeight).Left(0).Right(0).Bottom(0).
			Background(tk.BgMask)
		scrim.Opacity(0)
		if scrim.Clicked() {
			u.pluginTrayUp = false
			c.Invalidate()
		}
		panel := mui.Box(c).Absolute().Top(TitleBarHeight).Left(0).Bottom(0).
			Width(pluginTrayWidth).
			Background(tk.BgElevated).TextColor(tk.Text).FontSize(tk.FontSize)
		panel.OnClick(func() {}) // 吃掉面板空白处的点击
		panel.Border(1, tk.BorderSecondary)
		panel.Shadow(6, 0, 16, 0, mui.RGBA(0, 0, 0, 0.08))
		panel.Shadow(3, 0, 6, -4, mui.RGBA(0, 0, 0, 0.12))

		if !st.entered {
			st.entered = true
			panel.Jump("shown", 0)
		}
		tr := motion.Drawer(motion.Left)
		target, anim := float32(1), mui.Animation{Duration: tr.Duration, Ease: tr.Ease}
		if st.closing {
			target, anim = 0, mui.Animation{Duration: tr.ExitDuration, Ease: tr.ExitEase}
		}
		shown := panel.AnimateTo("shown", target, anim)
		panel.TranslatePercent(-100*(1-shown), 0)
		scrim.Opacity(shown * 0.66)
		if panel.OverlayShortcut(0, mui.KeyEscape) {
			u.pluginTrayUp = false
			c.Invalidate()
		}

		list := u.trayPlugins()
		panel.Children(func() {
			mui.Column(c).Fill().Children(func() {
				u.pluginTrayHeader(c, tk, len(list))
				mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
				mui.Scroll(c).Grow(1).Basis(0).Children(func() {
					mui.Column(c).Padding(space10).Gap(spaceXL).Children(func() {
						u.pluginTrayGrid(c, tk, list)
						// 显式声明了「侧栏入口」的插件仍按原样贡献自己的行:
						// 那是插件自绘的组件,不是这里能代替的图标。
						u.pluginCustomEntries(c)
					})
				})
				mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
				u.pluginTrayFooter(c, tk, len(list))
			})
		})
		if st.closing && shown <= 0 {
			gone = true
		}
	})

	switch {
	case gone:
		*st = pluginTrayState{}
		u.pluginTrayUp = false
	}
}

// pluginTrayHeader 是抽屉顶部:标题、已装载数量、关闭。这里只列随窗口装载
// 的桌面插件；完整列表还会合并机器人运行时装配的插件，两个口径在标题里写明。
func (u *UI) pluginTrayHeader(c *mui.Context, tk *theme.Tokens, n int) {
	mui.Row(c).Height(36).Shrink(0).Padding(0, space10).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		mui.Icon(c, lucide.Puzzle()).FontSize(15).TextColor(tk.TextSecondary)
		mui.Text(c, "桌面插件").FontSize(13).FontWeight(600).TextColor(tk.Text)
		mui.Text(c, "已装载 "+strconv.Itoa(n)).FontSize(fontCaption).TextColor(tk.TextTertiary)
		mui.Spacer(c)
		if kit.ActionIcon(c, lucide.X(), action.ActionIconProps{Size: theme.Small, Title: "关闭插件面板"}).Clicked() {
			u.pluginTrayUp = false
			c.Invalidate()
		}
	})
}

// pluginTrayGrid 是分类图标栅格:先按用途分组(对话与任务 / 集成与自动化 /
// 运行与诊断 / 其他),组内一个插件一块,点进去。分组与插件列表页共用同一张表。
func (u *UI) pluginTrayGrid(c *mui.Context, tk *theme.Tokens, list []adat.PluginInfo) {
	if len(list) == 0 {
		mui.Column(c).Padding(spaceLG, spaceSM).Gap(spaceSM).Children(func() {
			kit.Text(c, "没有装载插件。", display.TextProps{Type: display.TextSecondary, FontSize: 12})
			kit.Text(c, "在下面的「插件列表」里查看可用插件与启停状态。",
				display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
		})
		return
	}
	for _, group := range groupTrayPlugins(list) {
		group := group
		mui.Column(c).Gap(spaceSM).Children(func() {
			mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Padding(0, spaceXS).Children(func() {
				mui.Text(c, group.Category.Label).FontSize(fontCaption).FontWeight(600).
					TextColor(tk.TextSecondary).SingleLine()
				mui.Text(c, strconv.Itoa(len(group.Plugins))).FontSize(fontCaption).
					TextColor(tk.TextTertiary).SingleLine()
			})
			mui.Row(c).Wrap().Gap(spaceLG).Children(func() {
				for _, p := range group.Plugins {
					p := p
					displayName := pluginDisplayName(p.ID, p.Name)
					tile := mui.ButtonBase(c).Label("打开插件 "+displayName).Column().
						Gap(spaceMD).AlignItems(mui.Center).Width(pluginTrayTileWidth).
						Padding(spaceMD, spaceXS, spaceMD, spaceXS).Radius(tk.BorderRadius).Cursor(mui.CursorPointer)
					if tile.Hovered() {
						tile.Background(tk.PrimaryFillQuaternary)
					}
					tile.Children(func() {
						// 插件图标与用户/机器人头像同一语言:主色淡底 + 语义线形图标。
						tonedIcon(c, tk, pluginGlyph(p.ID, p.Name), 40)
						mui.Text(c, displayName).FontSize(fontCaption).TextColor(tk.TextSecondary).
							MaxLines(2).LineHeight(1.2).MaxWidth(pluginTrayTileWidth - 4)
					})
					kit.Tooltip(c, tile, u.trayTooltip(p), overlay.TooltipProps{})
					if tile.Clicked() {
						u.enterPlugin(c, p)
					}
				}
			})
		})
	}
}

// pluginTrayFooter 是抽屉底部:通往完整列表(启停、槽位、能力)。
func (u *UI) pluginTrayFooter(c *mui.Context, tk *theme.Tokens, n int) {
	mui.Column(c).Shrink(0).Padding(spaceMD, spaceLG, spaceLG, spaceLG).Gap(spaceXS).Children(func() {
		row := mui.ButtonBase(c).Label("插件列表").Row().Gap(spaceLG).AlignItems(mui.Center).
			Padding(spaceMD, spaceLG, spaceMD, spaceLG).Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).
			AlignSelf(mui.Stretch)
		if row.Hovered() {
			row.Background(tk.PrimaryFillQuaternary)
		}
		row.Children(func() {
			mui.Icon(c, lucide.ListOrdered()).FontSize(15).TextColor(tk.TextSecondary).Shrink(0)
			mui.Text(c, "插件列表").FontSize(13).TextColor(tk.Text)
			mui.Spacer(c)
			mui.Text(c, "启停 · 详情").FontSize(fontCaption).TextColor(tk.TextTertiary)
		})
		if row.Clicked() {
			u.openPluginList()
		}
		if n == 0 {
			kit.Text(c, "桌面插件在窗口内即时生效;机器人插件下一次启动进程时生效。",
				display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
		}
	})
}

// pluginTrayButton 是侧栏底部、用户区上方的入口按钮。
func (u *UI) pluginTrayButton(c *mui.Context, tk *theme.Tokens) {
	n := 0
	if u.Plugins != nil {
		n = len(u.Plugins.Plugins())
	}
	// 与用户行同样的内边距,两行左边缘对齐;Grow 让整行都能点。
	b := mui.ButtonBase(c).Label("插件").Row().Gap(spaceLG).AlignItems(mui.Center).
		Grow(1).Basis(0).MinWidth(0).MinHeight(28).Padding(spaceSM, spaceSM, spaceSM, spaceMD).
		Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
	if u.pluginTrayUp {
		b.Background(tk.PrimaryBg)
	} else if b.Hovered() {
		b.Background(tk.PrimaryFillQuaternary)
	}
	b.Children(func() {
		mui.Icon(c, lucide.Puzzle()).FontSize(15).TextColor(tk.TextSecondary).Shrink(0)
		mui.Text(c, "插件").FontSize(13).TextColor(tk.Text).SingleLine().Grow(1).Basis(0).MinWidth(0)
		mui.Text(c, strconv.Itoa(n)).FontSize(fontCaption).TextColor(tk.TextTertiary)
		mui.Icon(c, lucide.ChevronRight()).FontSize(14).TextColor(tk.TextTertiary).Shrink(0)
	})
	if b.Clicked() {
		u.pluginTrayUp = !u.pluginTrayUp
	}
}

// trayPlugins 返回抽屉里要展示的插件:已装载的那些，按稳定 ID 排序。完整
// 插件列表也按同一 ID 键排序，同一对象在两处保持相同相对位置。
func (u *UI) trayPlugins() []adat.PluginInfo {
	if u.Plugins == nil {
		return nil
	}
	list := u.Plugins.Plugins()
	sort.SliceStable(list, func(i, j int) bool {
		return list[i].ID < list[j].ID
	})
	return list
}

// trayTooltip 是图标上的悬停提示:id、版本与它提供什么形态的界面。
func (u *UI) trayTooltip(p adat.PluginInfo) string {
	parts := []string{pluginDisplayName(p.ID, p.Name) + " · #" + p.ID}
	if p.Version != "" {
		parts = append(parts, "v"+p.Version)
	}
	parts = append(parts, u.pluginForm(p))
	if slots := slotText(p.Slots); slots != "" {
		parts = append(parts, "槽位 "+slots)
	}
	return strings.Join(parts, " · ")
}

// pluginForm 说这个插件以什么形态出现:整页 / 抽屉 / 弹窗 / 随对话。
func (u *UI) pluginForm(p adat.PluginInfo) string {
	switch {
	case u.hasContribution(p, plugins.SlotPageMain):
		return "整页"
	case u.hasContribution(p, plugins.SlotWindowMain):
		return "独立窗口"
	case u.hasContribution(p, plugins.SlotDrawerRight):
		return "抽屉"
	case u.hasContribution(p, plugins.SlotDialogLayer):
		return "弹窗"
	default:
		return "随对话"
	}
}

// hasContribution 报告插件是否向某个槽位贡献了组件。
func hasContribution(p adat.PluginInfo, slot string) bool {
	for _, s := range p.Slots {
		if s.Slot == slot {
			return true
		}
	}
	return false
}

// hasContribution 同时检查该插件没有停用这个槽位；桌面插件的槽位开关
// 只影响桌面渲染入口，机器人工具的装配不受影响。
func (u *UI) hasContribution(p adat.PluginInfo, slot string) bool {
	if !hasContribution(p, slot) {
		return false
	}
	return u.App == nil || u.App.PluginSlotEnabled(p.ID, slot)
}

// enterPlugin 从抽屉进入一个插件。
//
// 四种形态各有落点:整页(page.main,如 MCP 客户端、定时任务)→ 接管主区;
// 抽屉 → 右侧滑出;面板自绘在 dialog.layer 上的(消息总线)→ 发 open
// 事件让它自己弹;其余是「随对话出现」的(待办、用量、任务卡片…),没有可打开的
// 一页,于是进插件列表并高亮那一行——那里的槽位与能力说明了它到底在哪儿出现。
func (u *UI) enterPlugin(c *mui.Context, p adat.PluginInfo) {
	if u.Plugins == nil {
		return
	}
	switch {
	case u.hasContribution(p, plugins.SlotPageMain):
		u.pluginTrayUp = false
		if !u.Plugins.OpenPage(p.ID) {
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "整页已被占用", Description: "先返回到对话,再打开「" + p.Name + "」。",
				Type: feedback.ToastWarning,
			})
			return
		}
		u.teamOverviewPage = false
		u.settingsPageOpen = false
		u.providerPageOpen = false
	case u.hasContribution(p, plugins.SlotWindowMain):
		u.pluginTrayUp = false
		if u.openPluginWindow == nil || !u.openPluginWindow(p.ID) {
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "独立窗口不可用", Description: "当前环境无法打开「" + p.Name + "」的独立窗口。",
				Type: feedback.ToastWarning,
			})
			return
		}
	case u.hasContribution(p, plugins.SlotDrawerRight):
		u.pluginTrayUp = false
		if !u.Plugins.OpenDrawer(p.ID) {
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "抽屉已被占用", Description: "先关掉当前的抽屉,再打开「" + p.Name + "」。",
				Type: feedback.ToastWarning,
			})
			return
		}
	case u.Plugins.OpenableByEvent(p.ID):
		u.pluginTrayUp = false
		if err := u.Plugins.Open(p.ID); err != nil {
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "打开「" + p.Name + "」失败", Description: err.Error(), Type: feedback.ToastError,
			})
			return
		}
	default:
		u.openPluginDetail(p.ID)
		return
	}
	c.Invalidate()
}

// pluginCustomEntries 画插件自己贡献的侧栏入口(plugin.SlotSidebarItem)。
//
// 这些行以前混在原生侧栏列表里;现在收进抽屉的「插件入口」一节,
// 原生导航里只剩机器人、会话与用户菜单。
func (u *UI) pluginCustomEntries(c *mui.Context) {
	if !u.hasPluginSlot(plugin.SlotSidebarItem) {
		return
	}
	mui.Column(c).Gap(spaceXS).Children(func() {
		mui.Row(c).Padding(spaceMD, spaceSM, spaceXS, spaceSM).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			kit.Text(c, "插件入口", display.TextProps{Type: display.TextSecondary, FontSize: fontCaption, Strong: true})
		})
		u.pluginSlot(c, plugin.SlotSidebarItem)
	})
}
