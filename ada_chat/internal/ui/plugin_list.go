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
	"sort"
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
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
	// Level 是等级标注(内置/全局/编排/项目/机器人/未知),判定口径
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
}

// openPluginList 打开插件列表页(整页,占主区)。
func (u *UI) openPluginList() {
	u.collabPage = false
	u.userMenu = false
	u.pluginTrayUp = false
	u.settingsPageOpen, u.providerPageOpen = false, false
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
	u.pluginTrayFocus = id
}

// closePluginList 返回对话。
func (u *UI) closePluginList(c *mui.Context) {
	u.pluginListPage = false
	c.Invalidate()
}

// pluginListPageView 是整页内容;由 view 在 page.main 区域内调用。
func (u *UI) pluginListPageView(c *mui.Context) {
	tk := theme.TokensOf(c)
	rows, bot, _ := u.pluginRows()
	u.ensurePluginHealth(bot)
	botName := ""
	if bot != nil {
		botName = bot.Name
	}

	u.pageFrame(c, tk, func() {
		desktopCount, botCount := 0, 0
		for _, r := range rows {
			if r.Source.Has(SourceDesktop) {
				desktopCount++
			}
			if r.Source.Has(SourceBot) {
				botCount++
			}
		}
		// 托盘只数随窗口装载的桌面入口；这里是桌面与机器人运行时合并后的
		// 并集，因此明确写出三个口径，避免「为什么从 11 变成了 58」的困惑。
		meta := "共 " + strconv.Itoa(len(rows)) + " 项 · 桌面侧 " + strconv.Itoa(desktopCount) +
			" · 机器人侧 " + strconv.Itoa(botCount)
		if botName != "" {
			meta += "（" + botName + "）"
		}
		u.pageHeader(c, tk, pageHeaderSpec{
			Icon:  lucide.Puzzle(),
			Title: "插件列表",
			Meta:  meta,
			Hint:  "等级按当前机器人四层目录（全局/编排/项目/机器人）扫描判定，未命中的机器人插件按内置标；全局开关是所有机器人的默认，机器人覆盖只对当前机器人、重启进程后生效。",
			Actions: func() {
				// 无事件时的手动刷新:重扫目录挂载新面板、移除已
				// 删除插件、重读待同意记录、刷新工具明细。
				if kit.Button(c, "刷新", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.refreshPlugins(bot)
					c.Invalidate()
					return
				}
				if kit.BackButton(c, "返回对话").Clicked() {
					u.closePluginList(c)
				}
			},
		})
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)

		mui.Scroll(c).Fill().Grow(1).Children(func() {
			mui.Column(c).Padding(space2XL, space2XL).Gap(spaceLG).Children(func() {
				// 健康区接管「机器人跑没跑/插件活没活」的说明:无机器人、
				// 无进程、拉取失败都在区内明示,不再另起一行启停口径文案。
				if u.pluginNoticeText != "" {
					mui.Text(c, u.pluginNoticeText).FontSize(fontCaption).
						TextColor(tk.TextSecondary).LineHeight(1.5)
				}
				if u.pluginConsentErr != "" {
					mui.Text(c, "待同意记录读取失败:"+u.pluginConsentErr).FontSize(fontCaption).
						TextColor(tk.Error).LineHeight(1.5)
				}
				u.pluginHealthSection(c, tk, bot)
				u.pluginMisplacedSection(c, tk, bot)
				u.pluginLevelFilterBar(c, tk, rows)
				shown := filterPluginRows(rows, u.pluginLevelFilter)
				if len(shown) == 0 {
					mui.Text(c, "没有符合当前等级筛选的插件。").FontSize(12).TextColor(tk.TextTertiary)
					return
				}
				u.pluginRowsTable(c, tk, shown, bot)
			})
		})
	})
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
	// 用户再也没法打开它。
	if u.App != nil {
		for _, id := range u.App.DisabledPluginIDs() {
			r := get(id)
			if r.Source == 0 {
				// 停用的桌面插件不装载,所以拿不到槽位/能力;只知道它存在。
				r.Source = SourceDesktop
			}
			r.Enabled = false
		}
	}
	// 当前机器人设了覆盖但没装载的插件同样要列出来:覆盖关掉的插件
	// 不在 caps 里、也不在全局停用表里,不列出来就没法改回跟随。
	if bot != nil {
		for id := range bot.PluginOverrides {
			get(id)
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

	scanned := u.cachedPluginLevels(bot)
	for _, id := range order {
		r := byID[id]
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

// pluginLevelFilterBar 是等级筛选胶囊行:全部/内置/全局/编排/项目/
// 机器人/未知,带每级计数;窄窗自动换行,不与来源列挤叠。
func (u *UI) pluginLevelFilterBar(c *mui.Context, tk *theme.Tokens, rows []pluginRow) {
	counts := map[pluginLevelFilter]int{}
	for _, r := range rows {
		for _, f := range pluginLevelFilters {
			if f.Filter.matches(r.Level) {
				counts[f.Filter]++
			}
		}
	}
	mui.Row(c).Gap(spaceSM).Wrap().AlignItems(mui.Center).Children(func() {
		mui.Text(c, "等级").FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
		for _, f := range pluginLevelFilters {
			f := f
			props := action.ButtonProps{Size: theme.Small}
			if u.pluginLevelFilter == f.Filter {
				props.Variant = action.Primary
			}
			label := f.Label + " " + strconv.Itoa(counts[f.Filter])
			if kit.Button(c, label, props).Clicked() {
				u.pluginLevelFilter = f.Filter
				c.Invalidate()
			}
		}
	})
}

// pluginRowsTable 画插件表:每行 id/名称、来源、槽位/能力、启用开关。
//
// 从左侧插件抽屉点「对话内」插件进来时,那一行加一圈主色边框:
// 用户点的是图标,落地要能一眼看到对应的是哪一行。
func (u *UI) pluginRowsTable(c *mui.Context, tk *theme.Tokens, rows []pluginRow, bot *app.Bot) {
	mui.Column(c).Gap(space2XL).Children(func() {
		for _, group := range groupPluginRows(rows) {
			group := group
			mui.Column(c).Gap(spaceSM).Children(func() {
				mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Padding(spaceLG, spaceXS, spaceXS, spaceXS).Children(func() {
					mui.Text(c, group.Category.Label).FontSize(fontCaption).FontWeight(600).
						TextColor(tk.TextSecondary).SingleLine()
					mui.Text(c, strconv.Itoa(len(group.Rows))).FontSize(fontCaption).
						TextColor(tk.TextTertiary).SingleLine()
				})
				for _, r := range group.Rows {
					r := r
					focused := u.pluginTrayFocus != "" && r.ID == u.pluginTrayFocus
					// Onevra 卡片:暖白表面 + 细暖边,不再用整块米灰填充压住列表。
					// 从插件面板进入的行用赤陶淡底 + 强调色描边标出。
					card := mui.Column(c).Gap(spaceMD).Padding(spaceXL, space2XL).Radius(design.RadiusCard).
						Background(tk.BgContainer).Border(1, tk.BorderSecondary)
					if focused {
						card.Background(tk.PrimaryBg).Border(1, tk.PrimaryText)
					}
					detail := pluginDetailLine(r)
					if hd := pluginHealthDetailLine(r.Health); hd != "" {
						if detail != "" {
							detail += "\n"
						}
						detail += hd
					}
					showDetail := focused || u.pluginTechOpen[r.ID]
					card.Children(func() {
						mui.Row(c).Gap(spaceLG).Wrap().AlignItems(mui.Center).Children(func() {
							mui.Icon(c, sourceIcon(r.Source)).FontSize(14).
								TextColor(healthIconColor(tk, r))
							mui.Text(c, pluginDisplayName(r.ID, r.Name)).FontSize(fontBody).FontWeight(600).TextColor(tk.Text).SingleLine()
							mui.Text(c, "#"+r.ID).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
							kit.Tag(c, r.Source.Label(), display.TagProps{
								Variant: display.TagOutlined, Color: display.TagGray, Size: theme.Small,
							})
							kit.Tag(c, "等级·"+r.Level.Label(), display.TagProps{
								Variant: display.TagOutlined, Color: display.TagBlue, Size: theme.Small,
							})
							if r.Health != nil {
								kit.Tag(c, healthStateLabel(r.Health.State), display.TagProps{
									Variant: display.TagBorderless, Color: healthTagColor(r.Health.State), Size: theme.Small,
								})
								if r.Health.Reloads > 0 {
									kit.Tag(c, "重载 "+strconv.Itoa(r.Health.Reloads)+" 次", display.TagProps{
										Variant: display.TagBorderless, Color: display.TagGray, Size: theme.Small,
									})
								}
							}
							for _, badge := range pluginRowBadges(r, bot != nil) {
								kit.Tag(c, badge, display.TagProps{
									Variant: display.TagBorderless, Color: display.TagError, Size: theme.Small,
								})
							}
							if r.Consent != nil {
								kit.Tag(c, "待同意", display.TagProps{
									Variant: display.TagBorderless, Color: display.TagWarning, Size: theme.Small,
								})
							}
							if focused {
								kit.Tag(c, "从插件面板进入", display.TagProps{
									Variant: display.TagBorderless, Color: display.TagBlue, Size: theme.Small,
								})
							}
							mui.Spacer(c)
							if detail != "" {
								label := "技术详情"
								if showDetail {
									label = "收起详情"
								}
								if kit.Button(c, label, action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
									if u.pluginTechOpen == nil {
										u.pluginTechOpen = map[string]bool{}
									}
									u.pluginTechOpen[r.ID] = !showDetail
									c.Invalidate()
								}
							}
							if r.Version != "" {
								mui.Text(c, r.Version).FontSize(fontCaption).TextColor(tk.TextTertiary)
							}
						})
						if r.Description != "" {
							mui.Text(c, r.Description).FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
						}
						u.pluginConsentSection(c, tk, r, bot)
						u.pluginRowControls(c, tk, r, bot)
						if detail != "" && showDetail {
							kit.Text(c, detail, display.TextProps{Type: display.TextSecondary, FontSize: fontCaption}).LineHeight(1.5)
						}
						if showDetail && r.Source.Has(SourceDesktop) && len(r.Slots) > 0 {
							mui.Column(c).Gap(spaceXS).Children(func() {
								mui.Text(c, "桌面槽位（可单独停用，不影响该插件的其它槽位）").
									FontSize(fontCaption).TextColor(tk.TextTertiary)
								for _, s := range uniquePluginSlots(r.Slots) {
									slot := s.Slot
									slotEnabled := u.App == nil || u.App.PluginSlotEnabled(r.ID, slot)
									mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
										label := slot
										if s.Component != "" {
											label += " / " + s.Component
										}
										mui.Text(c, label).FontSize(fontCaption).TextColor(tk.TextSecondary).SingleLine()
										if !slotEnabled {
											kit.Tag(c, "槽位已停用", display.TagProps{
												Variant: display.TagBorderless, Color: display.TagError, Size: theme.Small,
											})
										}
										mui.Spacer(c)
										button := "停用插槽"
										if !slotEnabled {
											button = "启用插槽"
										}
										if kit.Button(c, button, action.ButtonProps{Size: theme.Small}).Clicked() {
											u.togglePluginSlot(c, r, slot)
											return
										}
									})
								}
							})
						}
					})
				}
			})
		}
	})
}

// pluginRowControls 是行内展开的启停控制区(不加弹窗):全局开关与
// 当前机器人覆盖分开标注生效范围。全局开关是所有机器人的默认;覆盖
// 三态胶囊(跟随全局/仅此机器人开/仅此机器人关)只对当前机器人,
// 重启进程后生效。无当前机器人时只画全局开关,页头已明示需先选机器人。
func (u *UI) pluginRowControls(c *mui.Context, tk *theme.Tokens, r pluginRow, bot *app.Bot) {
	mui.Row(c).Gap(spaceSM).Wrap().AlignItems(mui.Center).Children(func() {
		globalState := "开"
		if !r.Enabled {
			globalState = "关"
		}
		mui.Text(c, "全局默认（所有机器人）："+globalState).
			FontSize(fontCaption).TextColor(tk.TextSecondary).SingleLine()
		label := "全局停用"
		if !r.Enabled {
			label = "全局启用"
		}
		if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() {
			u.togglePlugin(c, r)
			return
		}
		if bot == nil || !overrideApplicable(r) {
			return
		}
		state := overrideState(r.Enabled, r.Override)
		effective := "开"
		if !state.EffectiveEnabled {
			effective = "关"
		}
		mui.Text(c, "仅当前机器人（"+bot.Name+"）：当前有效 "+effective+"，重启进程后生效").
			FontSize(fontCaption).TextColor(tk.TextSecondary).SingleLine()
		for _, option := range []struct {
			override app.PluginOverride
			label    string
		}{
			{app.OverrideFollow, "跟随全局"},
			{app.OverrideOn, "仅此机器人开"},
			{app.OverrideOff, "仅此机器人关"},
		} {
			option := option
			props := action.ButtonProps{Size: theme.Small}
			if r.Override == option.override {
				props.Variant = action.Primary
			}
			if kit.Button(c, option.label, props).Clicked() {
				u.setPluginOverride(c, bot, r, option.override)
				return
			}
		}
	})
}

// setPluginOverride 写当前机器人的三态覆盖并提示生效口径:只影响这个
// 机器人下一次启动的进程,不动全局默认、也不重启正在跑的回合。
func (u *UI) setPluginOverride(c *mui.Context, bot *app.Bot, r pluginRow, override app.PluginOverride) {
	if u.App == nil || bot == nil {
		return
	}
	changed, err := u.App.SetBotPluginOverride(bot.ID, r.ID, override)
	if err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "保存机器人插件覆盖失败", Description: err.Error(), Type: feedback.ToastError,
		})
		return
	}
	if !changed {
		return
	}
	feedback.ShowToast(c, feedback.ToastProps{
		Title:       "机器人插件覆盖已记录",
		Description: "仅当前机器人（" + bot.Name + "），重启该机器人的进程后生效。",
		Type:        feedback.ToastInfo,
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
func (u *UI) togglePluginSlot(c *mui.Context, r pluginRow, slot string) {
	if u.App == nil || !r.Source.Has(SourceDesktop) {
		return
	}
	enabled := u.App.PluginSlotEnabled(r.ID, slot)
	changed, err := u.App.SetPluginSlotEnabled(r.ID, slot, !enabled)
	if err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "保存插件槽位设置失败", Description: err.Error(), Type: feedback.ToastError,
		})
		return
	}
	if changed {
		if u.Plugins != nil {
			u.Plugins.SyncPetWindow()
		}
		c.Invalidate()
	}
}

// togglePlugin 切换启用状态:写配置,再让对应宿主生效。
func (u *UI) togglePlugin(c *mui.Context, r pluginRow) {
	enable := !r.Enabled
	changed, err := u.App.SetPluginEnabled(r.ID, enable)
	if err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "保存插件设置失败", Description: err.Error(), Type: feedback.ToastError,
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
				feedback.ShowToast(c, feedback.ToastProps{
					Title: title, Description: description, Type: feedback.ToastError,
				})
				c.Invalidate()
				return
			}
			// 内置插件无法运行期启停(它们编译进二进制且没有来源目录):
			// 如实告知,不要假装成功。
			feedback.ShowToast(c, feedback.ToastProps{
				Title:       "已保存，但需要重启窗口才生效",
				Description: err.Error(), Type: feedback.ToastWarning,
			})
		}
	}
	if r.Source.Has(SourceBot) {
		feedback.ShowToast(c, feedback.ToastProps{
			Title:       "机器人插件已记录",
			Description: "重启该机器人的进程后生效(装配在进程启动时定死)。",
			Type:        feedback.ToastInfo,
		})
	}
	if u.Plugins != nil {
		u.Plugins.SyncPetWindow()
	}
	c.Invalidate()
}

// sourceIcon 按来源给图标:只桌面、只机器人、两侧都有。
func sourceIcon(s PluginSource) *mui.SVG {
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
func healthIconColor(tk *theme.Tokens, r pluginRow) mui.Color {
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
