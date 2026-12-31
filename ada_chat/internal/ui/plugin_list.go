package ui

// 插件列表页:接管主区的一整页(page.main),不再是弹窗。
//
// 为什么改成整页:
//   - 列表要展示「桌面 / 机器人 / 两者」三种来源、槽位、能力,还带启停开关,
//     弹窗里放不下,只能滚动;整页有完整高度,左右分栏也更清楚;
//   - 启停是「改配置」的动作,用户可能需要边看边对照侧栏的机器人/会话,
//     弹窗会盖住它们,整页保留侧栏。
//
// 展示模型:桌面插件与机器人插件**合并成一张表**,一行一个 id;
// 来源用列/标签标「桌面 / 机器人 / 桌面+机器人」,相同 id 只出现一次。

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"sort"
	"strings"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"github.com/issueye/ada_t/plugin"
)

// PluginSource 是一个插件出现在哪一侧。
type PluginSource int

const (
	SourceDesktop PluginSource = 1 << 0
	SourceBot     PluginSource = 1 << 1
)

// Has 报告来源是否包含某一侧。
func (s PluginSource) Has(want PluginSource) bool { return s&want != 0 }

// Label 是来源列的文案:桌面 / 机器人 / 桌面+机器人。
func (s PluginSource) Label() string {
	switch s {
	case SourceDesktop:
		return "桌面"
	case SourceBot:
		return "机器人"
	case SourceDesktop | SourceBot:
		return "桌面+机器人"
	default:
		return "—"
	}
}

// pluginRow 是合并后的一行。
type pluginRow struct {
	ID      string
	Name    string
	Version string
	// Description 是列表行一句说明(PluginDetails 优先,宿主登记兜底)。
	Description string
	Source      PluginSource
	// Level 是等级标注(内置/全局/项目/机器人/未知),判定口径
	// 见 plugin_levels.go。
	Level pluginLevel
	Slots []plugin.Contribution
	Caps  []string
	// Enabled 是全局层默认(所有机器人),不含当前机器人覆盖。
	Enabled bool
	// Override 是当前机器人对这个插件的三态覆盖;无当前机器人时恒为
	// 跟随全局。
	Override app.PluginOverride
	// BotKnown 报告机器人那一侧是否已知(未启动时开关无意义)。
	BotKnown bool
	// Health 是当前机器人 agent 进程里这个插件的运行健康;nil 表示
	// 还没拉到/不在快照里(纯桌面插件恒为 nil)。运行状态只认它,
	// Enabled/Override 只是配置意图,不冒充运行状态。
	Health *app.PluginHealthInfo
	// Consent 是当前机器人对这个插件的待同意权限申请;nil 表示
	// 没有待处理申请。行内展示明细与同意/拒绝确认。
	Consent *app.PluginConsentRecord
	// RobotPolicyMissing 标降级登记件之一确认未装载/已停用
	// (批2 降级明示):行恒补齐不消失,RobotPolicyNote 写失去什么。
	// 未知(无法核对)时 Missing=false、Note 标未核对。
	RobotPolicyMissing bool
	RobotPolicyNote    string
	// RobotPolicySynthetic 标这一行是登记表补行新建的(不在 caps/
	// 桌面/停用/覆盖/待同意任何一侧):能力页只收其中确认缺失的
	// (降级明示),未知/预计在场不进可用能力计数。
	RobotPolicySynthetic bool
}

// openPluginList 打开插件列表页(整页,占主区)。
func (u *UI) openPluginList() {
	u.noteReturnSessionSource()
	u.closeHostPages()
	u.userMenu = false
	u.pluginTrayUp = false
	u.pluginTrayFocus = ""
	u.pluginListPage = true
	// 每次打开重扫四层目录:外部插件目录可能在关页期间被改动。
	u.pluginLevelCache = nil
	u.pluginLevelCacheKey = ""
	u.pluginMisplacedCache = nil
	u.pluginMisplacedCacheKey = ""
	// 每次打开重拉健康快照:插件可能在关页期间失败/重载。
	u.pluginHealthStale = true
	// 每次打开重读待同意记录:关页期间可能有新申请(事件没到
	// 或桌面刚重启时靠文件展示)。
	u.pluginConsentLoaded = false
}

// openPluginDetail 打开插件列表页并把某个插件推到前面:左侧抽屉点「对话内」
// 插件走这里。它没有可打开的一页,详情就是「它在哪出现、有哪些能力、能不能停」。
func (u *UI) openPluginDetail(id string) {
	u.openPluginList()
	// 跳详情重置等级筛选与搜索:目标行不被筛选排除看不见;
	// 滚动揭示由列表桥按 TrayFocus 待定位一帧后 Reveal。
	u.pluginLevelFilter = levelFilterAll
	u.pluginListQuery = ""
	u.pluginTrayFocus = id
	u.pluginListReveal = id
	u.pluginListRevealFrames = 0
}

// closePluginList 返回来源会话(与其它整页同一口径)。
func (u *UI) closePluginList(c *hostui.Context) {
	u.backToReturnSession()
	if c != nil {
		c.Invalidate()
	}
}

// pluginRows 合并桌面与机器人两侧的插件;相同 id 只出现一次,来源取并集。
// bot 是当前对话绑定的机器人(没有时为 nil);botKnown 报告它是否已报告
// 装配清单。等级标注与机器人覆盖都在这里折算好,表格只做呈现。
func (u *UI) pluginRows() (rows []pluginRow, bot *app.Bot, botKnown bool) {
	byID := map[string]*pluginRow{}
	order := make([]string, 0, 32)
	get := func(id string) *pluginRow {
		if r, ok := byID[id]; ok {
			return r
		}
		// Enabled 默认 true:下面只把「被停用的」置 false。
		// 别靠零值——那会让所有插件一上来就显示「已停用」。
		r := &pluginRow{ID: id, Enabled: true}
		byID[id] = r
		order = append(order, id)
		return r
	}

	// 桌面侧:已装载的 UI 插件。
	if u.Plugins != nil {
		for _, p := range u.Plugins.Plugins() {
			r := get(p.ID)
			r.Source |= SourceDesktop
			if r.Name == "" {
				r.Name = p.Name
			}
			if r.Description == "" {
				r.Description = p.Description
			}
			if r.Version == "" {
				r.Version = p.Version
			}
			r.Slots = p.Slots
			r.Caps = p.Capabilities
		}
	}

	// 机器人侧:agent 在 initialize 里报告的已装配插件。
	if s := u.App.Current(); s != nil {
		bot = u.botForSession(s)
	}
	if bot != nil && bot.Caps != nil {
		botKnown = true
		for _, id := range bot.Caps.Plugins {
			r := get(id)
			r.Source |= SourceBot
			r.BotKnown = true
		}
		for _, d := range bot.Caps.PluginDetails {
			r := get(d.ID)
			if r.Description == "" {
				r.Description = d.Description
			}
			if r.Name == "" && d.Name != "" {
				r.Name = d.Name
			}
			if r.Version == "" {
				r.Version = d.Version
			}
		}
	}

	// 用户停用了但当前没装载的插件也要列出来:否则关掉之后它从列表里消失,
	// 用户再也没法打开它。来源不在这里猜:停用后重启不在 caps 里,
	// 默认标桌面会把机器人插件标错来源/等级且给不出单机器人重开
	// 入口;统一在下方按已知登记解析(resolveRowSource)。
	if u.App != nil {
		for _, id := range u.App.DisabledPluginIDs() {
			get(id).Enabled = false
		}
	}
	// 当前机器人设了覆盖但没装载的插件同样要列出来:覆盖关掉的插件
	// 不在 caps 里、也不在全局停用表里,不列出来就没法改回跟随。
	if bot != nil {
		for id := range bot.PluginOverrides {
			r := get(id)
			if r.Source == 0 && id != "index-panel" {
				// 设了机器人覆盖的必是机器人侧插件。
				r.Source = SourceBot
			}
		}
	}

	// 待同意申请也要成行:申请中的插件还没装配、不在 caps 里,
	// 桌面面板也被 consent 挡板拦着,不补行用户就无处确认。
	// 同 id 多条 pending(不同目录)时行内只挂第一条,其余在
	// 这条处理完后下一轮刷新出现。
	consentByID := map[string]*app.PluginConsentRecord{}
	if bot != nil {
		for _, rec := range u.cachedPluginConsent(bot) {
			r := get(rec.PluginID)
			if r.Consent == nil {
				record := rec
				r.Consent = &record
				consentByID[rec.PluginID] = &record
			}
			if r.Source == 0 {
				r.Source = SourceBot
			}
			if r.Name == "" {
				r.Name = rec.Name
			}
			if r.Version == "" {
				r.Version = rec.PluginVersion
			}
		}
	}

	// 降级登记表恒补行(批2/下沉批0):旧 preset/旧 plugins/只
	// 停用其一时登记件不在 caps 里,以前列表连行都没有、用户
	// 无从发现降级。登记表由插件清单 degradation 自声明合并
	// 现算(种子三件兜底旧组合),按宿主核对标缺失与失去什么;
	// 无当前机器人时按全局意图+preset 预测。
	if u.App != nil {
		st := u.App.RobotPolicyStatusFor(bot)
		for _, e := range st.Entries {
			p := e.Plugin
			_, existed := byID[p.ID]
			r := get(p.ID)
			if !existed {
				r.RobotPolicySynthetic = true
			}
			r.Source |= SourceBot
			switch st.StateOf(p.ID) {
			case app.RobotPolicyMissing:
				r.RobotPolicyMissing = true
				r.RobotPolicyNote = "未装载/已停用，机器人模式失去" + p.Loss +
					"。请把 presets/plugins 与 ada 运行时换新到同批，或启用后重启机器人进程。"
			case app.RobotPolicyUnknown:
				r.RobotPolicyNote = "装载状态未核对（机器人进程未报告且 preset 不可读）；启动机器人后以实际装配为准。"
			}
		}
	}

	scanned := u.cachedPluginLevels(bot)
	for _, id := range order {
		r := byID[id]
		u.resolveRowSource(r, scanned)
		if r.Name == "" {
			r.Name = r.ID
		}
		r.Description = pluginDescription(r.ID, r.Description)
		r.Level = resolvePluginLevel(r.ID, r.Source, scanned)
		// 待同意行的等级以记录 scope 为准:它还没装配,来源列的
		// 「机器人」只是为了成行,不能触发「未命中=内置」兜底。
		if rec, ok := consentByID[r.ID]; ok {
			if level := consentLevel(rec.Scope); level != levelUnknown {
				r.Level = level
			}
		}
		if bot != nil && u.App != nil {
			r.Override = u.App.BotPluginOverride(bot.ID, r.ID)
		}
		rows = append(rows, *r)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	// 健康快照并进来:失败/等依赖的插件不在 caps 里,靠这一步补行;
	// 快照属于别的机器人时不并(切机器人后旧数据作废)。
	if bot != nil && u.pluginHealthBotID == bot.ID {
		rows = mergePluginHealth(rows, u.pluginHealth, func(r *pluginRow) {
			r.Level = resolvePluginLevel(r.ID, r.Source, scanned)
			if u.App != nil {
				r.Override = u.App.BotPluginOverride(bot.ID, r.ID)
			}
		})
	}
	return rows, bot, botKnown
}

// resolveRowSource 给停用/未装载行定来源:已装载行来源已由桌面/
// caps 确定,只补未定或停用未装载的行。判定只认已知登记——桌面:
// 内置 UI、index-panel、桌面宿主记下的磁盘插件目录;机器人:四层
// 外部目录扫描命中、登记的 index-helper、三插件、preset plugins
// 清单里 kind 非 ui 的插件。都认不出时保持未知(来源列「—」),
// 不猜桌面。来源定对后等级(内置/外部)与单机器人覆盖入口
// (overrideApplicable)随之正确,全局停用的机器人插件重启后仍可
// 「仅此机器人开」。
func (u *UI) resolveRowSource(r *pluginRow, scanned map[string]pluginLevel) {
	if r.Source.Has(SourceDesktop) && r.Source.Has(SourceBot) {
		return
	}
	if plugins.IsBuiltinUI(r.ID) || r.ID == "index-panel" {
		r.Source |= SourceDesktop
	}
	if u.Plugins != nil {
		if _, fromDisk := u.Plugins.PluginDir(r.ID); fromDisk {
			r.Source |= SourceDesktop
		}
	}
	if _, external := scanned[r.ID]; external {
		r.Source |= SourceBot
	}
	if r.ID == app.IndexHelperPluginID {
		r.Source |= SourceBot
	}
	if app.IsRobotPolicySeed(r.ID) {
		r.Source |= SourceBot
	}
	if u.App != nil {
		if kind, ok := u.App.PresetPluginKind(r.ID); ok && kind != "ui" {
			r.Source |= SourceBot
		}
	}
}

// cachedPluginLevels 返回四层目录扫描结果;机器人或目录变化才重扫,
// 打开列表页时缓存被清(见 openPluginList)。
func (u *UI) cachedPluginLevels(bot *app.Bot) map[string]pluginLevel {
	botID := 0
	if bot != nil {
		botID = bot.ID
	}
	dirs := levelDirsForBot(u.App, bot)
	key := dirs.key(botID)
	if u.pluginLevelCache != nil && u.pluginLevelCacheKey == key {
		return u.pluginLevelCache
	}
	u.pluginLevelCache = scanPluginLevels(dirs)
	u.pluginLevelCacheKey = key
	return u.pluginLevelCache
}

// setPluginOverride 写当前机器人的三态覆盖并提示生效口径:只影响这个
// 机器人下一次启动的进程,不动全局默认、也不重启正在跑的回合。
func (u *UI) setPluginOverride(c *hostui.Context, bot *app.Bot, r pluginRow, override app.PluginOverride) {
	if u.App == nil || bot == nil {
		return
	}
	changed, err := u.App.SetBotPluginOverride(bot.ID, r.ID, override)
	if err != nil {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "保存机器人插件覆盖失败", Description: err.Error(), Type: hostui.ToastError,
		})
		return
	}
	if !changed {
		return
	}
	hostui.ShowToast(c, hostui.ToastProps{
		Title:       "机器人插件覆盖已记录",
		Description: "仅当前机器人（" + bot.Name + "），重启该机器人的进程后生效。",
		Type:        hostui.ToastInfo,
	})
	c.Invalidate()
}

// uniquePluginSlots 按槽位名去重：停用是按 (插件,槽位) 记录的；同一插件
// 即使向一个槽位投了多个组件，也只有一个开关。
func uniquePluginSlots(slots []plugin.Contribution) []plugin.Contribution {
	seen := make(map[string]bool, len(slots))
	out := make([]plugin.Contribution, 0, len(slots))
	for _, s := range slots {
		if seen[s.Slot] {
			continue
		}
		seen[s.Slot] = true
		out = append(out, s)
	}
	return out
}

// togglePluginSlot 停用/启用某个桌面插件的一个槽位；它只改该槽位的过滤
// 状态，不卸载插件，下一次重绘就生效。
func (u *UI) togglePluginSlot(c *hostui.Context, r pluginRow, slot string) {
	if u.App == nil || !r.Source.Has(SourceDesktop) {
		return
	}
	enabled := u.App.PluginSlotEnabled(r.ID, slot)
	changed, err := u.App.SetPluginSlotEnabled(r.ID, slot, !enabled)
	if err != nil {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "保存插件槽位设置失败", Description: err.Error(), Type: hostui.ToastError,
		})
		return
	}
	if changed {
		if u.Plugins != nil {
			// 停用去向:正占整页/抽屉的槽位停用时同步收回
			// owner(发 close),不留空白页/空抽屉挡别人;
			// 独立窗口槽位停用时关窗,不留空窗。
			if enabled && slot == plugins.SlotPageMain && u.Plugins.PageOwner() == r.ID {
				u.Plugins.ClosePage()
			}
			if enabled && slot == plugins.SlotDrawerRight && u.Plugins.DrawerOwner() == r.ID {
				u.Plugins.CloseDrawer()
			}
			if enabled && slot == plugins.SlotWindowMain && u.closePluginWindow != nil {
				u.closePluginWindow(r.ID)
			}
			u.Plugins.SyncPetWindow()
		}
		c.Invalidate()
	}
}

// togglePlugin 切换启用状态:写配置,再让对应宿主生效。
func (u *UI) togglePlugin(c *hostui.Context, r pluginRow) {
	enable := !r.Enabled
	changed, err := u.App.SetPluginEnabled(r.ID, enable)
	if err != nil {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "保存插件设置失败", Description: err.Error(), Type: hostui.ToastError,
		})
		return
	}
	if !changed {
		return
	}
	// 桌面插件:能运行期启停的就立刻生效(来自磁盘的那些)。
	if u.Plugins != nil && r.Source.Has(SourceDesktop) {
		if err := u.Plugins.SetEnabled(r.ID, enable); err != nil {
			if _, fromDisk := u.Plugins.PluginDir(r.ID); fromDisk {
				// 磁盘插件的重载/卸载失败时，回滚刚写入的意图；否则它既没运行也不在
				// 停用表里，下一帧整行消失，用户看不到失败原因也无法重试。
				title, description := "启用失败，已保持停用", err.Error()
				if !enable {
					title = "停用失败，已保持启用"
				}
				if _, rollbackErr := u.App.SetPluginEnabled(r.ID, !enable); rollbackErr != nil {
					description += "；恢复原状态也失败: " + rollbackErr.Error()
				}
				hostui.ShowToast(c, hostui.ToastProps{
					Title: title, Description: description, Type: hostui.ToastError,
				})
				c.Invalidate()
				return
			}
			// 内置插件无法运行期启停(它们编译进二进制且没有来源目录):
			// 如实告知,不要假装成功。
			hostui.ShowToast(c, hostui.ToastProps{
				Title:       "已保存，但需要重启窗口才生效",
				Description: err.Error(), Type: hostui.ToastWarning,
			})
		}
	}
	if r.Source.Has(SourceBot) {
		hostui.ShowToast(c, hostui.ToastProps{
			Title:       "机器人插件已记录",
			Description: "重启该机器人的进程后生效(装配在进程启动时定死)。",
			Type:        hostui.ToastInfo,
		})
	}
	if u.Plugins != nil {
		u.Plugins.SyncPetWindow()
	}
	if !enable && u.closePluginWindow != nil {
		// 整体停用:独立窗口一并关掉(整页/抽屉 owner 由
		// Unload 收回),不留空窗。
		u.closePluginWindow(r.ID)
	}
	c.Invalidate()
}

// sourceIcon 按来源给图标:只桌面、只机器人、两侧都有。
func sourceIcon(s PluginSource) *ui.SVG {
	switch {
	case s.Has(SourceDesktop) && s.Has(SourceBot):
		return lucide.Puzzle()
	case s.Has(SourceBot):
		return lucide.Bot()
	default:
		return lucide.Monitor()
	}
}

// healthIconColor 按运行健康给行图标上色:失败红、等待/过渡橙、
// 运行中次要色;没有健康数据(纯桌面/未拉到)回退中性色,不再拿
// 启停配置冒充运行状态。
func healthIconColor(tk *theme.Tokens, r pluginRow) style.Color {
	if r.Health == nil {
		return tk.TextTertiary
	}
	switch r.Health.State {
	case "failed":
		return tk.Error
	case "pending", "loading", "unloading":
		return tk.Warning
	case "active":
		return tk.TextSecondary
	default:
		return tk.TextTertiary
	}
}

// pluginDetailLine 把槽位与能力压成一行,供列表展开时回看。
func pluginDetailLine(r pluginRow) string {
	parts := make([]string, 0, 2)
	if slots := slotText(r.Slots); slots != "" {
		parts = append(parts, "槽位 "+slots)
	}
	if caps := strings.Join(r.Caps, " · "); caps != "" {
		parts = append(parts, "能力 "+caps)
	}
	return strings.Join(parts, "　")
}

// slotText 把槽位贡献压成「slot/component」一行;没有槽位返回空串。
func slotText(slots []plugin.Contribution) string {
	parts := make([]string, 0, len(slots))
	for _, s := range slots {
		v := s.Slot
		if s.Component != "" {
			v += "/" + s.Component
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, " · ")
}
