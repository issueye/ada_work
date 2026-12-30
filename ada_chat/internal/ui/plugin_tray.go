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
// 只声明 dialog.layer 的发 open 事件让它自绘弹窗;其余是「在对话里
// 按需出现」的(待办 / 用量 / 回顾…),点它打开插件列表并高亮那一行。

import (
	"sort"
	"strings"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/hostui"
	"ada_chat/internal/plugins"
)

const (
	// 托盘只比默认侧栏略宽，三列 72px 图标栅格仍完整容纳；不再大幅压到
	// 主工作区。它仍是叠加层，配合遮罩明确暂时让底层内容退后。
	pluginTrayWidth     = 260
	pluginTrayTileWidth = 72
)

// trayPlugins 返回抽屉里要展示的插件:已装载的那些，按稳定 ID 排序。完整
// 插件列表也按同一 ID 键排序，同一对象在两处保持相同相对位置。
func (u *UI) trayPlugins() []plugins.PluginInfo {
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
func (u *UI) trayTooltip(p plugins.PluginInfo) string {
	parts := []string{pluginDisplayName(p.ID, p.Name) + " · #" + p.ID}
	if p.Version != "" {
		parts = append(parts, "v"+p.Version)
	}
	parts = append(parts, u.pluginForm(p))
	if slots := slotHumanText(p.Slots); slots != "" {
		parts = append(parts, slots)
	}
	return strings.Join(parts, " · ")
}

// pluginForm 说这个插件以什么形态出现:整页 / 抽屉 / 弹窗 / 随对话。
func (u *UI) pluginForm(p plugins.PluginInfo) string {
	switch {
	case u.hasContribution(p, plugins.SlotPageMain):
		return "整页"
	case u.hasContribution(p, plugins.SlotWindowMain):
		return "独立窗口"
	case u.hasContribution(p, plugins.SlotDrawerRight):
		return "抽屉"
	case u.hasContribution(p, plugins.SlotDialogLayer):
		return "弹窗"
	case u.hasContribution(p, plugins.SlotWindowPet):
		return "桌面宠物"
	default:
		return "随对话"
	}
}

// hasContribution 报告插件是否向某个槽位贡献了组件。
func hasContribution(p plugins.PluginInfo, slot string) bool {
	for _, s := range p.Slots {
		if s.Slot == slot {
			return true
		}
	}
	return false
}

// hasContribution 同时检查该插件没有停用这个槽位；桌面插件的槽位开关
// 只影响桌面渲染入口，机器人工具的装配不受影响。
func (u *UI) hasContribution(p plugins.PluginInfo, slot string) bool {
	if !hasContribution(p, slot) {
		return false
	}
	return u.App == nil || u.App.PluginSlotEnabled(p.ID, slot)
}

// pluginEnterable 报告插件是否有可直达的落点(整页/独立窗口/
// 抽屉/弹窗);随对话类只有列表详情。抽屉磁贴无障碍名、列表
// 「打开」按钮与指令面板入口共用这一判定,文案与落点一致。
func (u *UI) pluginEnterable(p plugins.PluginInfo) bool {
	return u.hasContribution(p, plugins.SlotPageMain) ||
		u.hasContribution(p, plugins.SlotWindowMain) ||
		u.hasContribution(p, plugins.SlotDrawerRight) ||
		u.hasContribution(p, plugins.SlotDialogLayer)
}

// slotHumanText 把槽位贡献压成人话落点一行(去重),供 tooltip。
func slotHumanText(slots []plugin.Contribution) string {
	seen := map[string]bool{}
	var parts []string
	for _, s := range slots {
		name := slotHumanName(s.Slot)
		if seen[name] {
			continue
		}
		seen[name] = true
		parts = append(parts, name)
	}
	return strings.Join(parts, " · ")
}

// enterPlugin 从抽屉进入一个插件。
//
// 四种形态各有落点:整页(page.main,如 MCP 客户端、定时任务)→ 接管主区;
// 抽屉 → 右侧滑出;只声明 dialog.layer 的弹窗类插件(消息总线、
// 提问、第三方自绘模态)→ 统一发 open 事件让它自己弹,与作者文档
// 契约一致,不再只认硬编码名单;其余是「随对话出现」的(待办、
// 用量、任务卡片…),没有可打开的一页,于是进插件列表并高亮那一行。
func (u *UI) enterPlugin(c *hostui.Context, p plugins.PluginInfo) {
	if u.Plugins == nil {
		return
	}
	switch {
	case u.hasContribution(p, plugins.SlotPageMain):
		u.pluginTrayUp = false
		if !u.Plugins.OpenPage(p.ID) {
			hostui.ShowToast(c, hostui.ToastProps{
				Title: "整页已被占用", Description: "先返回到对话,再打开「" + pluginDisplayName(p.ID, p.Name) + "」。",
				Type: hostui.ToastWarning,
			})
			return
		}
		// 插件整页已打开:关宿主整页标记让它露出来,不关它自己。
		u.closeHostPageFlags()
	case u.hasContribution(p, plugins.SlotWindowMain):
		u.pluginTrayUp = false
		if u.openPluginWindow == nil || !u.openPluginWindow(p.ID) {
			hostui.ShowToast(c, hostui.ToastProps{
				Title: "独立窗口不可用", Description: "当前环境无法打开「" + pluginDisplayName(p.ID, p.Name) + "」的独立窗口。",
				Type: hostui.ToastWarning,
			})
			return
		}
	case u.hasContribution(p, plugins.SlotDrawerRight):
		u.pluginTrayUp = false
		if !u.Plugins.OpenDrawer(p.ID) {
			hostui.ShowToast(c, hostui.ToastProps{
				Title: "抽屉已被占用", Description: "先关掉当前的抽屉,再打开「" + pluginDisplayName(p.ID, p.Name) + "」。",
				Type: hostui.ToastWarning,
			})
			return
		}
	case u.hasContribution(p, plugins.SlotDialogLayer):
		u.pluginTrayUp = false
		if err := u.Plugins.Open(p.ID); err != nil {
			hostui.ShowToast(c, hostui.ToastProps{
				Title: "打开「" + pluginDisplayName(p.ID, p.Name) + "」失败", Description: err.Error(), Type: hostui.ToastError,
			})
			return
		}
	default:
		u.openPluginDetail(p.ID)
		return
	}
	c.Invalidate()
}
