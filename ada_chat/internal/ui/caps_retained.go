package ui

// 能力弹窗真保留式内容:可用能力汇总行+记忆块/刷新/
// 自检、consent 待确认横幅(无申请不占行)、搜索框、
// 技能/工具/插件三分类计数页签、计数行、带标签行清单
// (技能锁定钮/插件三态开关/明细箭头),旧能力栏页头
// (标题/关闭)在弹窗标题行。插件
// panel.right 槽位经 DrawRetained 直接挂进滚动区,槽位
// 成员变化以 SlotViewIDs 为 DynamicOn 键重建槽区。

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type capsSnapshot struct {
	Detail  string
	BotID   int
	HasSlot bool
	SlotIDs string
	HasBot  bool
	// Summary 是汇总行(研究员可用能力 · 技能 N · 工具 N ·
	// 插件 N,未报告类目显「—」不假装 0);TabCounts 是三
	// 分类页签计数(技能/工具/插件,-1 未报告)。
	Summary   string
	TabCounts [3]int
	Tab       int
	// Consent 是待确认权限申请横幅条目;无申请为空不占行。
	// ConsentErr 是记录读取失败明示(不静默当没有申请)。
	Consent    []capsConsentSnap
	ConsentErr string
	// CountText/CountRight 是计数行左右文案(12 个技能 /
	// 2 / 85 个工具 · 清空搜索);Searching 时右文案是可点
	// 的清空搜索。NoteTitle/Note 是空状态标题与下一步;
	// Footnote 是清单下说明行(技能无开关/开关口径等)。
	CountText  string
	CountRight string
	Searching  bool
	NoteTitle  string
	Note       string
	Footnote   string
	Items      []capItem
	DetailView *capsDetailSnap
}

// capsConsentSnap 是一条待确认申请的横幅折算:正文说清
// 申请扩大什么权限面,明细展开看条目与落点。决定走
// decidePluginConsent(与插件管理页同一真相源)。
type capsConsentSnap struct {
	Key      string
	PluginID string
	Dir      string
	Body     string
	Detail   string
	Open     bool
}

type capsDetailSnap struct {
	Heading  string
	Subtitle string
	Rows     []capsKV
	Params   []capsKV
	Skills   []capsKV
	Doc      *capsDocSnap
	Notes    []string
}

type capsKV struct {
	Label string
	Value string
}

type capsDocSnap struct {
	Key     string
	Heading string
	Body    string
	Source  bool
}

type capsBridge struct {
	*rkit.Bridge[capsSnapshot]
	hostCtx   *hostui.Context
	rowBuilds int
}

func (u *UI) capsBridge() *capsBridge {
	if u.capsRetained == nil {
		u.capsRetained = &capsBridge{Bridge: rkit.NewBridge[capsSnapshot]()}
	}
	return u.capsRetained
}

// capsContentView 在能力弹窗打开时每帧调用:折算快照
// 推桥(插件 toast 经 ada_tsx 原生 toast 直达)。
func (u *UI) capsContentView(c *hostui.Context, tk *theme.Tokens) {
	br := u.capsBridge()
	br.hostCtx = c
	br.Push(u.capsSnapshotOf(), tk)
}

// capsConsentSnaps 折算待确认横幅条目:正文点名插件与
// 扩大的权限面条目(人话标签),明细展开给落点/层级/申请
// 时间。同一权限面不会重复申请、同意前不挂载的口径与
// 插件管理页一致。
func (u *UI) capsConsentSnaps(bot *app.Bot) []capsConsentSnap {
	var out []capsConsentSnap
	for _, rec := range u.cachedPluginConsent(bot) {
		key := rec.PluginID + "\x00" + rec.Dir
		labels := make([]string, 0, len(rec.Expansion))
		for _, exp := range rec.Expansion {
			labels = append(labels, consentExpansionLabel(exp))
		}
		body := "插件 " + rec.PluginID + " 申请扩大权限面"
		if len(labels) > 0 {
			body += "：" + strings.Join(labels, "、")
		}
		body += "。同意前不挂载面板，同一权限面不会重复申请。"
		detail := "落点：" + rec.Dir + "（" + consentLevel(rec.Scope).Label() + "层）"
		if rec.PluginVersion != "" {
			detail += " · 版本 " + rec.PluginVersion
		}
		if rec.RequestedAt != "" {
			detail += " · 申请于 " + rec.RequestedAt
		}
		if len(labels) > 0 {
			detail += "\n扩大条目：" + strings.Join(labels, "；")
		}
		out = append(out, capsConsentSnap{
			Key: key, PluginID: rec.PluginID, Dir: rec.Dir,
			Body: body, Detail: detail,
			Open: u.capsConsentOpen != nil && u.capsConsentOpen[key],
		})
	}
	return out
}

func (u *UI) capsSnapshotOf() *capsSnapshot {
	snap := &capsSnapshot{Detail: u.capsDetail, Tab: u.capsTab,
		TabCounts: [3]int{-1, -1, -1}}
	if u.hasPluginSlot(plugin.SlotPanelRight) {
		snap.HasSlot = true
		snap.SlotIDs = u.Plugins.SlotViewIDs(plugin.SlotPanelRight)
	}
	bot := u.botForSession(u.App.Current())
	if bot != nil {
		snap.BotID = bot.ID
	}
	if u.capsDetail != "" {
		snap.DetailView = u.capsDetailSnapshotOf(bot, u.capsDetail)
		return snap
	}
	if bot == nil {
		return snap
	}
	snap.HasBot = true
	snap.Consent = u.capsConsentSnaps(bot)
	snap.ConsentErr = u.pluginConsentErr
	skills := u.App.SkillsForBot(bot)
	pluginItems := u.pluginCapItems(bot)
	// Caps 为 nil 表示 agent 还没报告(未启动,或对端不是
	// ada):工具/插件计数显示「—」而不是 0,不然看起来像
	// 是「装配了 0 个」。插件有覆盖/待同意记录时仍列出
	// (拨回/去确认不依赖进程在跑),计数认清单条数。
	tools, plugins := -1, -1
	if bot.Caps != nil {
		tools = len(bot.Caps.Tools)
		plugins = len(pluginItems)
	} else if len(pluginItems) > 0 {
		plugins = len(pluginItems)
	}
	snap.TabCounts = [3]int{len(skills), tools, plugins}
	snap.Summary = bot.Name + "可用能力 · 技能" + capsCountText(len(skills)) +
		" · 工具" + capsCountText(tools) + " · 插件" + capsCountText(plugins)
	if u.winWidth > 0 && u.winWidth <= 760 {
		// 窄窗汇总只留名,三计数在分类页签上恒显,不挤截断。
		snap.Summary = bot.Name + "可用能力"
	}
	pluginUnit := "个运行插件"
	if bot.Caps == nil || len(pluginItems) != len(bot.Caps.Plugins) {
		// 清单含待确认/覆盖关掉未装配的,不全是运行中。
		pluginUnit = "个插件"
	}
	tabs := []capsTabSpec{
		{
			label: "技能", count: len(skills), unit: "个技能", items: skillItems(skills),
			hint:     "扫描 skills/ 与机器人家目录",
			empty:    "还没有技能",
			emptySub: "工作区没有 skills/ 目录，或下面没有 SKILL.md。让机器人在对话里创建或安装技能后会出现在这里。",
			footnote: "技能无启用开关：靠作用域装配，锁定只防自检自动合并 / 归档。桌面不手动新建技能。",
		},
		{
			label: "工具", count: tools, unit: "个工具", items: toolCapItems(bot),
			hint:     "agent 在 RPC hello 里报告",
			empty:    "还没有工具",
			emptySub: "这个机器人还没有报告工具。启动机器人后，agent 装配的工具会出现在这里。",
			footnote: "工具由 agent 在 RPC hello 里报告；机器人没启动时计数显示「—」，不假装 0。工具无禁用开关。",
		},
		{
			label: "插件", count: plugins, unit: pluginUnit, items: pluginItems,
			hint:     "开关只改当前机器人",
			empty:    "还没有插件",
			emptySub: "这个机器人没有装配插件。插件激活或有权限申请后会出现在这里。",
			footnote: capsPluginFootnote(bot),
		},
	}
	if u.capsTab < 0 || u.capsTab >= len(tabs) {
		u.capsTab = 0
		snap.Tab = 0
	}
	tab := tabs[u.capsTab]
	snap.Footnote = tab.footnote
	items := filterCapItems(tab.items, u.capsQuery)
	searching := strings.TrimSpace(u.capsQuery) != ""
	snap.Searching = searching
	count := capsCountText(tab.count)
	if searching && tab.count >= 0 {
		count = strconv.Itoa(len(items)) + " / " + strconv.Itoa(tab.count)
	}
	if tab.count >= 0 {
		count += " " + tab.unit
	}
	snap.CountText = count
	if searching {
		snap.CountRight = "清空搜索"
	} else {
		snap.CountRight = tab.hint
	}
	switch {
	case tab.count < 0:
		// 没报告就是未知:说明为什么未知,而不是假装 0。
		snap.NoteTitle = "机器人没报告能力"
		snap.Note = "它没启动，或者对端不是 ada。启动机器人后这里会列出它装配的" +
			tab.label + "；技能来自工作区扫描，不受影响。"
	case searching && len(items) == 0:
		snap.NoteTitle = "没有匹配"
		snap.Note = "试试更短的名称、用途关键词，或清空搜索查看全部 " +
			strconv.Itoa(tab.count) + " " + tab.unit + "。"
	case searching:
		snap.Items = items
		snap.NoteTitle = "没有更多匹配"
		snap.Note = "试试更短的名称、用途关键词，或清空搜索查看全部 " +
			strconv.Itoa(tab.count) + " " + tab.unit + "。"
	case len(items) == 0:
		snap.NoteTitle = tab.empty
		snap.Note = tab.emptySub
	default:
		snap.Items = items
	}
	return snap
}

// capsPluginFootnote 是插件分类说明行:运行时版本/提交
// 核对(runtimeCommitLine 口径)+开关三态覆盖口径。未
// 报告时只说开关口径,不编造运行时版本。
func capsPluginFootnote(bot *app.Bot) string {
	line := runtimeCommitLine(bot.Caps, app.Commit)
	if line != "" {
		// 桌面提交未知(本地构建)时不宣称与桌面一致。
		if app.Commit != "" && bot.Caps != nil &&
			bot.Caps.RuntimeCommit == app.Commit {
			return line + "，与桌面一致。开关写当前机器人三态覆盖，不改全局默认。"
		}
		return line + "。开关写当前机器人三态覆盖，不改全局默认。"
	}
	return "开关写当前机器人三态覆盖（跟随全局 / 仅此机器人开 / 仅此机器人关），不改全局默认，重启该机器人进程后生效。"
}

// capsDetailSnapshotOf 把工具/技能/插件明细折算成快照;读盘只走
// 既有 SkillDetail,折算本身不造大 map。
func (u *UI) capsDetailSnapshotOf(bot *app.Bot, key string) *capsDetailSnap {
	d := &capsDetailSnap{}
	addRow := func(label, value string) {
		if strings.TrimSpace(value) != "" {
			d.Rows = append(d.Rows, capsKV{label, value})
		}
	}
	switch {
	case strings.HasPrefix(key, "tool:"):
		name := strings.TrimPrefix(key, "tool:")
		detail, found := u.findToolCap(bot, name)
		if !found {
			detail = app.CapTool{Name: name}
		}
		d.Heading, d.Subtitle = detail.Name, "工具"
		addRow("说明", detail.Summary)
		readOnly := "否"
		if detail.ReadOnly {
			readOnly = "是"
		}
		addRow("只读", readOnly)
		if detail.TimeoutMs > 0 {
			addRow("超时", fmt.Sprintf("%s（%d ms）", time.Duration(detail.TimeoutMs)*time.Millisecond, detail.TimeoutMs))
		}
		addRow("来源", detail.Source)
		if len(detail.Tags) > 0 {
			addRow("标签", strings.Join(detail.Tags, " · "))
		}
		props, required := capSchemaProperties(detail.Input)
		if len(props) == 0 {
			if found && detail.Input == nil {
				d.Notes = append(d.Notes, "这个工具没有声明参数结构。")
			} else if !found {
				d.Notes = append(d.Notes, "旧版 agent 只报告了工具名，没有返回说明与参数 schema。")
			}
			return d
		}
		names := make([]string, 0, len(props))
		for name := range props {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			meta := props[name]
			title := name
			if required[name] {
				title += "（必填）"
			}
			if typ := capSchemaType(meta["type"]); typ != "" {
				title += " · " + typ
			}
			d.Params = append(d.Params, capsKV{title, capSchemaString(meta["description"])})
		}
	case strings.HasPrefix(key, "plugin:"):
		id := strings.TrimPrefix(key, "plugin:")
		detail, found := u.findPluginCap(bot, id)
		if !found {
			detail = app.CapPlugin{ID: id}
		}
		name := detail.Name
		if name == "" {
			name = id
		}
		d.Heading, d.Subtitle = name, "机器人插件 · "+id
		addRow("说明", detail.Description)
		// 等级/覆盖/consent 与插件管理页同一真相源
		// (pluginRows 折算),明细里也能核对开关写的是哪一层。
		if rows, rowBot, _ := u.pluginRows(); bot != nil &&
			rowBot != nil && rowBot.ID == bot.ID {
			for _, r := range rows {
				if r.ID != id {
					continue
				}
				addRow("等级", r.Level.Label())
				global := "开"
				if !r.Enabled {
					global = "关（全局已停用）"
				}
				addRow("全局默认", global)
				addRow("本机器人覆盖", overrideState(r.Enabled, r.Override).label())
				if r.Consent != nil {
					addRow("权限申请", "待确认，同意前不挂载；开启后仍需先同意权限申请")
				}
				break
			}
		}
		addRow("插件 ID", detail.ID)
		addRow("版本", detail.Version)
		addRow("类型", detail.Kind)
		addRow("发布者", detail.Publisher)
		addRow("信任等级", capsTrustLabel(detail.Trust))
		if len(detail.Caps) > 0 {
			addRow("能力", strings.Join(detail.Caps, " · "))
		}
		if len(detail.Provide) > 0 {
			addRow("提供服务", strings.Join(detail.Provide, " · "))
		}
		if len(detail.Requires) > 0 {
			addRow("必需依赖", strings.Join(detail.Requires, " · "))
		}
		if len(detail.Optional) > 0 {
			addRow("可选依赖", strings.Join(detail.Optional, " · "))
		}
		if len(detail.Tools) > 0 {
			addRow(fmt.Sprintf("工具（%d）", len(detail.Tools)), strings.Join(detail.Tools, " · "))
		}
		for _, sk := range detail.Skills {
			d.Skills = append(d.Skills, capsKV{sk.Name, sk.Description})
		}
		if strings.TrimSpace(detail.Readme) != "" {
			d.Doc = u.capsDocSnapshotOf("plugin:"+id+"/readme", "README.md", detail.Readme)
		}
		if !found || (detail.Name == "" && detail.Version == "" && detail.Description == "" &&
			detail.Kind == "" && detail.Publisher == "" && detail.Trust == "" &&
			len(detail.Caps) == 0 && len(detail.Provide) == 0 && len(detail.Requires) == 0 && len(detail.Optional) == 0 &&
			len(detail.Tools) == 0 && len(detail.Skills) == 0 && detail.Readme == "") {
			d.Notes = append(d.Notes, "当前 agent 只报告了插件 id，没有返回版本、描述等明细；升级 agent 后可查看。")
		}
	case strings.HasPrefix(key, "skill:"):
		rest := strings.TrimPrefix(key, "skill:")
		scope, id, ok := strings.Cut(rest, "/")
		if !ok {
			d.Heading = "技能"
			d.Notes = append(d.Notes, "技能明细参数不完整。")
			return d
		}
		detail, err := u.App.SkillDetail(bot, scope, id)
		if err != nil {
			d.Heading, d.Subtitle = id, "技能"
			d.Notes = append(d.Notes, err.Error())
			return d
		}
		d.Heading, d.Subtitle = detail.Name, "技能 · "+detail.ID
		addRow("说明", detail.Description)
		version := detail.Version
		if version == "" {
			version = "未标注"
		}
		addRow("版本", version)
		addRow("作用域", skillScopeLabel(detail.Scope))
		addRow("来源", skillOriginLabel(detail.Origin))
		if detail.UsageCount > 0 {
			addRow("使用", fmt.Sprintf("%d 次", detail.UsageCount))
		}
		if !detail.LastUsedAt.IsZero() {
			addRow("最近使用", detail.LastUsedAt.Format("2006-01-02 15:04"))
		}
		if detail.HasMeta {
			if detail.Locked {
				addRow("锁定", "已锁定（自检不会自动合并或归档）")
			} else {
				addRow("锁定", "未锁定")
			}
		}
		addRow("目录", detail.Dir)
		d.Doc = u.capsDocSnapshotOf("skill:"+scope+"/"+id, "SKILL.md 正文", detail.Body)
		if detail.Truncated {
			d.Notes = append(d.Notes, "正文过长，界面只展示前 128 KiB；完整内容请用 skill_show 读取。")
		}
	default:
		d.Heading = "能力明细"
		d.Notes = append(d.Notes, "找不到这项能力的明细。")
	}
	return d
}

func (u *UI) capsDocSnapshotOf(key, heading, body string) *capsDocSnap {
	return &capsDocSnap{
		Key: key, Heading: heading, Body: body,
		Source: u.capsDocSource != nil && u.capsDocSource[key],
	}
}

func (br *capsBridge) view(u *UI) {
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Height(s.Fill),
	).Children(func() {
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Detail != ""
		}, func() {
			br.detail(u)
		}, func() {
			br.list(u)
		})
	})
}

// summaryRow 是能力页汇总行(批8 设计稿):左「研究员可用
// 能力 · 技能 N · 工具 N · 插件 N」,右记忆块入口+重新
// 扫描/技能自检图标。标题与关闭在弹窗标题行,不
// 再重复。桌面不提供手动新建技能:技能只由机器人/AGENT
// 经工具创建。320 窄档汇总单行省略,不挤右侧动作。
func (br *capsBridge) summaryRow(u *UI) {
	tk := br.Tk
	ui.Row().Style(
		s.NoShrink(true), s.Align(s.Center), s.Gap(spaceSM),
		s.Padding(style.Pad(spaceMD, space2XL, 0, space2XL)),
	).Children(func() {
		ui.Text(func() string {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Summary
			}
			return ""
		}).Style(s.FontSize(fontCaption), s.SingleLine(true),
			s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.BotID != 0
		}, func() {
			// 紧凑文字钮:汇总行三计数+记忆块+双图标在 400
			// 抽屉同行,常规内边距会把汇总挤截断。
			rkit.FocusRing(ui.ButtonBase().Label("记忆块 ›").OnClick(func() {
				if snap := br.Snap.Peek(); snap != nil {
					u.openMemoryPageForBot(snap.BotID)
				}
				br.hostCtx.Invalidate()
			})).Style(
				s.MinHeight(28), s.PaddingX(spaceSM), s.Radius(6),
				s.NoShrink(true), s.Direction(s.Horizontal),
				s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.TextColor(t.TextSecondary),
						s.Hover(s.Background(t.FillTertiary)))
				}),
			).Children(func() {
				ui.Text("记忆块 ›").Style(s.FontSize(fontCaption),
					s.SingleLine(true))
			})
		})
		rkit.IconButton(tk, lucide.RefreshCw(), "重新扫描技能", false, func() {
			u.App.InvalidateSkills()
			br.hostCtx.Invalidate()
		})
		rkit.IconButton(tk, lucide.ShieldCheck(), "技能自检", false, func() {
			u.openSkillAuditDialog()
			br.hostCtx.Invalidate()
		})
	})
}

// consentBanner 是待确认权限申请横幅(批8):无申请不占
// 行;有申请琥珀描边框内逐条说清扩大什么权限面,同意并
// 记录/拒绝走 decidePluginConsent(与插件管理页同一真
// 相源),看申请明细行内展开落点与条目(弹窗深度 0)。
// 同意后需对话再次激活的下一步恒明示,不假装同意即挂载。
func (br *capsBridge) consentBanner(u *UI) {
	tk := br.Tk
	ui.Show(func() bool {
		snap := br.Snap.Get()
		return snap != nil && (len(snap.Consent) > 0 || snap.ConsentErr != "")
	}, func() {
		ui.Column().Style(
			s.Gap(spaceLG), s.Width(s.Fill), s.Radius(6),
			s.Padding(style.Pad(spaceXL, space2XL)),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(
					s.Background(t.WarningBg),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.WarningBorder),
					s.BorderStyle(s.Solid))
			}),
		).Children(func() {
			ui.Text(func() string {
				snap := br.Snap.Get()
				if snap == nil {
					return ""
				}
				if snap.ConsentErr != "" && len(snap.Consent) == 0 {
					return "待同意记录读取失败"
				}
				return fmt.Sprintf("● %d 项权限申请待确认", len(snap.Consent))
			}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Show(func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.ConsentErr != ""
			}, func() {
				ui.Text(func() string {
					if snap := br.Snap.Get(); snap != nil {
						return snap.ConsentErr
					}
					return ""
				}).Style(s.FontSize(fontCaption), s.LineHeight(1.45),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.WarningText }))
			})
			ui.For(func() []capsConsentSnap {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Consent
				}
				return nil
			}, func(c capsConsentSnap) string { return c.Key },
				func(c capsConsentSnap) { br.consentItem(u, c) })
			ui.Text("同意后需在对话里让机器人再次激活，面板才会挂载。").
				Style(s.FontSize(fontCaption), s.LineHeight(1.45),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
	})
}

// consentItem 是一条申请:正文+同意并记录/拒绝/看申请
// 明细,明细展开在本条内。决定时现读记录(横幅折算后
// 记录可能已被管理页处理,不拿旧拷贝写回)。
func (br *capsBridge) consentItem(u *UI, c capsConsentSnap) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
		ui.Text(c.Body).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		ui.Show(func() bool { return c.Open }, func() {
			ui.Text(c.Detail).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(spaceLG), s.Wrap(true)).Children(func() {
			rkit.Button(tk, "同意并记录", rkit.BtnPrimary, func() {
				br.decideConsent(u, c, true)
			})
			rkit.Button(tk, "拒绝", rkit.BtnOutline, func() {
				br.decideConsent(u, c, false)
			})
			label := "看申请明细 ›"
			if c.Open {
				label = "收起申请明细"
			}
			plainTextButtonRetained(tk, label, func() {
				if u.capsConsentOpen == nil {
					u.capsConsentOpen = map[string]bool{}
				}
				u.capsConsentOpen[c.Key] = !u.capsConsentOpen[c.Key]
				br.hostCtx.Invalidate()
			})
		})
	})
}

// decideConsent 按插件 id+落点现读待同意记录再写决定;
// 记录已不在(管理页先处理)明示刷新,不静默。
func (br *capsBridge) decideConsent(u *UI, c capsConsentSnap, approve bool) {
	bot := u.botForSession(u.App.Current())
	if bot == nil {
		return
	}
	for _, rec := range u.cachedPluginConsent(bot) {
		if rec.PluginID == c.PluginID && rec.Dir == c.Dir {
			record := rec
			u.decidePluginConsent(br.hostCtx, bot, &record, approve)
			return
		}
	}
	hostui.ShowToast(br.hostCtx, hostui.ToastProps{
		Title:       "这项申请已处理",
		Description: "待同意记录里已没有插件 " + c.PluginID + " 的申请，列表已刷新。",
		Type:        hostui.ToastInfo,
	})
	u.pluginConsentLoaded = false
	br.hostCtx.Invalidate()
}

// categoryTabs 是三分类等宽分段(批8 设计稿:技能 12 /
// 工具 85 / 插件 8,未报告显「—」):选中抬升面+发丝边,
// RoleTab 语义与方向键同弹窗页签口径,计数进无障碍名。
func (br *capsBridge) categoryTabs(u *UI) {
	tk := br.Tk
	labels := []string{"技能", "工具", "插件"}
	units := []string{"个技能", "个工具", "个插件"}
	ui.Row().Label("能力分类").Role(ui.RoleTabList).
		FocusGroup(ui.Horizontal).Style(s.NoShrink(true),
		s.Align(s.Center), s.Gap(spaceXS), s.Radius(6),
		s.Padding(style.Pad(spaceXS)), s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			return s.Background(tk.Get().BgLayout)
		})).Children(func() {
		for i, label := range labels {
			i, label := i, label
			selected := func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.Tab == i
			}
			count := func() string {
				if snap := br.Snap.Get(); snap != nil {
					return capsCountText(snap.TabCounts[i])
				}
				return "—"
			}
			aria := func() string {
				if c := count(); c != "—" {
					return label + "（" + c + " " + units[i] + "）"
				}
				return label + "（未报告）"
			}
			el := rkit.FocusRing(ui.ButtonBase().Label(aria).Role(ui.RoleTab).
				AccessSelected(selected).Checked(selected).
				OnClick(func() {
					u.capsTab = i
					br.hostCtx.Invalidate()
				}))
			el.OnKey(func(ev ui.KeyEvent) bool {
				items := func() []rkit.TabItem {
					out := make([]rkit.TabItem, len(labels))
					for j := range labels {
						out[j] = rkit.TabItem{Value: strconv.Itoa(j),
							Label: labels[j], Selected: j == i}
					}
					return out
				}
				rkit.TabKeyPick(ev, items, strconv.Itoa(i), func(v string) {
					u.capsTab, _ = strconv.Atoi(v)
					br.hostCtx.Invalidate()
				})
				return false
			})
			el.Style(
				s.Grow(1), s.MinWidth(0), s.Height(30), s.Radius(6),
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Justify(s.Center), s.Gap(spaceMD),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if selected() {
						return s.Of(s.Background(t.BgContainer),
							s.TextColor(t.Text),
							s.BorderWidth(style.Pad(1)),
							s.BorderColor(t.BorderSecondary),
							s.BorderStyle(s.Solid))
					}
					return s.Of(s.TextColor(t.TextSecondary),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(s.Transparent),
						s.BorderStyle(s.Solid),
						s.Hover(s.TextColor(t.Text)))
				}),
			).Children(func() {
				ui.Text(label).Style(s.FontSize(13), s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						if selected() {
							return s.FontWeight(s.Weight(600))
						}
						return s.FontWeight(s.Weight(400))
					}))
				ui.Text(count).Style(s.FontSize(12), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
		}
	})
}

// list 是能力列表本体;整条抽屉共用一个滚动区域,长列表
// 也不会把下面类目顶到看不见。顺序(批8 设计稿):汇总
// 行、consent 横幅、搜索框、三分类分段、计数行、行清
// 单、空状态、说明行。搜索草稿挂载期信号写回宿主字段。
func (br *capsBridge) list(u *UI) {
	tk := br.Tk
	query := ui.NewSignal(u.capsQuery)
	clearSearch := func() {
		query.Set("")
		u.capsQuery = ""
		br.hostCtx.Invalidate()
	}
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(
			s.Gap(spaceXL), s.Width(s.Fill),
			s.Padding(style.Pad(0, space2XL, space2XL, space2XL)),
		).Children(func() {
			// panel.right 插件槽:成员变化整区重建,等值帧零重跑。
			ui.DynamicOn(func() string {
				if snap := br.Snap.Get(); snap != nil && snap.HasSlot {
					return snap.SlotIDs
				}
				return ""
			}, func(ids string) {
				if ids != "" && u.Plugins != nil {
					u.Plugins.DrawRetained(plugin.SlotPanelRight)
				}
			})
			ui.Show(func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.HasBot
			}, func() {
				ui.Column().Style(s.Gap(spaceXL), s.Width(s.Fill)).Children(func() {
					br.summaryRow(u)
					br.consentBanner(u)
					// 搜索常显在分类上方,即时过滤当前类目;有词
					// 时右侧清空钮(设计稿 ✕),计数行另有清空搜索。
					ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM),
						s.Width(s.Fill)).Children(func() {
						rkit.SearchInput(tk, query, "搜索能力",
							"搜索名称、用途或标识符…", func() {
								u.capsQuery = query.Peek()
								br.hostCtx.Invalidate()
							})
						ui.Show(func() bool {
							snap := br.Snap.Get()
							return snap != nil && snap.Searching
						}, func() {
							rkit.IconButton(tk, lucide.X(), "清空搜索", false,
								clearSearch)
						})
					})
					br.categoryTabs(u)
					// 计数行:N 个技能/工具/插件,搜索时 N / 总数;
					// 右侧类目口径或可点的清空搜索。
					ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM),
						s.Width(s.Fill)).Children(func() {
						ui.Text(func() string {
							if snap := br.Snap.Get(); snap != nil {
								return snap.CountText
							}
							return ""
						}).Style(s.FontSize(fontCaption), s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
						ui.Spacer()
						ui.Show(func() bool {
							snap := br.Snap.Get()
							return snap != nil && snap.Searching
						}, func() {
							plainTextButtonRetained(tk, "清空搜索", clearSearch)
						}, func() {
							ui.Text(func() string {
								if snap := br.Snap.Get(); snap != nil {
									return snap.CountRight
								}
								return ""
							}).Style(s.FontSize(fontCaption), s.SingleLine(true),
								s.MinWidth(0),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
						})
					})
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						pagedFor(tk, 100, func() []capItem {
							if snap := br.Snap.Get(); snap != nil {
								return snap.Items
							}
							return nil
						}, func(it capItem) string {
							return it.DetailKey + "\x00" + it.Name
						}, func(it capItem) {
							br.itemRow(u, it)
							rkit.Divider(tk)
						})
					})
					ui.Show(func() bool {
						snap := br.Snap.Get()
						return snap != nil && snap.NoteTitle != ""
					}, func() {
						ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
							s.Padding(style.Pad(spaceMD, 0))).Children(func() {
							ui.Text(func() string {
								if snap := br.Snap.Get(); snap != nil {
									return snap.NoteTitle
								}
								return ""
							}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
							ui.Text(func() string {
								if snap := br.Snap.Get(); snap != nil {
									return snap.Note
								}
								return ""
							}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
						})
					})
					ui.Text(func() string {
						if snap := br.Snap.Get(); snap != nil {
							return snap.Footnote
						}
						return ""
					}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				})
			})
		})
	})
}

// itemRow 画一条能力(批8+UED 批3):名字+标签行、说明行、
// 插件 consent 提示行;有明细时名字/说明整区可点进明细
// (不再只有右侧 32px chevron,chevron 降为视觉提示不占
// Tab 位),锁定钮/开关/「去确认」是独立控件不嵌套进整行
// 按钮。320 窄档名字单行省略、标签不挤开关与箭头。
func (br *capsBridge) itemRow(u *UI, it capItem) {
	br.rowBuilds++
	tk := br.Tk
	nameDesc := func() {
		ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
				s.Wrap(true), s.Width(s.Fill)).Children(func() {
				ui.Text(it.Name).Style(s.FontSize(fontLabel),
					s.FontWeight(s.Weight(600)), s.SingleLine(true),
					s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				for _, tag := range it.Tags {
					tone := rkit.TagNeutral
					if tag.Warn {
						tone = rkit.TagWarning
					}
					rkit.Tag(tk, tag.Label, tone)
				}
			})
			if it.Desc != "" {
				ui.Text(it.Desc).Style(s.FontSize(fontCaption),
					s.LineHeight(1.45), s.MaxLines(2),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			}
		})
	}
	ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center), s.Width(s.Fill),
		s.Padding(style.Pad(spaceLG, 0))).Children(func() {
		ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0),
			s.Justify(s.Start)).Children(func() {
			if it.DetailKey != "" {
				rkit.FocusRing(ui.ButtonBase()).
					Label("查看 "+it.Name+" 明细").
					Tooltip("查看 "+it.Name+" 明细").
					OnClick(func() {
						u.capsDetail = it.DetailKey
						br.hostCtx.Invalidate()
					}).Style(
					s.Width(s.Fill), s.Radius(6), s.Cursor(s.CursorPointer),
					s.Padding(style.Pad(spaceSM, spaceSM)),
					s.Direction(s.Horizontal), s.Align(s.Center),
					s.Dynamic(func() s.Attr {
						return s.Hover(s.Background(tk.Get().FillTertiary))
					}),
				).Children(nameDesc)
			} else {
				ui.Box().Style(s.Padding(style.Pad(spaceSM, spaceSM)),
					s.Width(s.Fill)).Children(nameDesc)
			}
			if it.Note != "" {
				ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
					s.Wrap(true), s.Padding(style.Pad(0, spaceSM))).Children(func() {
					ui.Text(it.Note).Style(s.FontSize(fontCaption),
						s.LineHeight(1.45),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.WarningText }))
					plainTextButtonRetained(tk, "去确认", func() {
						// 去确认:展开横幅里该插件的申请明细(横幅
						// 在本页顶部,同一真相源决定)。
						bot := u.botForSession(u.App.Current())
						if bot != nil {
							if u.capsConsentOpen == nil {
								u.capsConsentOpen = map[string]bool{}
							}
							for _, rec := range u.cachedPluginConsent(bot) {
								if rec.PluginID == it.PluginID {
									u.capsConsentOpen[rec.PluginID+"\x00"+rec.Dir] = true
								}
							}
						}
						br.hostCtx.Invalidate()
					})
				})
			}
		})
		if it.SkillID != "" && it.HasMeta {
			icon, label := lucide.LockOpen(), "锁定技能 "+it.Name+"（锁定后自检不会自动合并或归档）"
			if it.Locked {
				icon, label = lucide.Lock(), "解锁技能 "+it.Name+"（已锁定）"
			}
			rkit.IconButton(tk, icon, label, false, func() {
				bot := u.botForSession(u.App.Current())
				if err := u.App.SetSkillLocked(bot, it.SkillScope, it.SkillID, !it.Locked); err != nil {
					hostui.ShowToast(br.hostCtx, hostui.ToastProps{
						Title: "锁定技能失败", Description: err.Error(), Type: hostui.ToastError})
				}
				br.hostCtx.Invalidate()
			})
		}
		if it.HasSwitch {
			rkit.Switch(tk, "启用 "+it.Name+"（只改当前机器人）", true,
				func() bool {
					// 有效态现读快照:覆盖改完下一帧折算,开关
					// 跟随;行重建时闭包认插件 id 不认旧拷贝。
					if snap := br.Snap.Get(); snap != nil {
						for _, cur := range snap.Items {
							if cur.PluginID == it.PluginID {
								return cur.SwitchOn
							}
						}
					}
					return it.SwitchOn
				}, func(wantOn bool) {
					br.togglePluginSwitch(u, it.PluginID, wantOn)
				})
		}
		if it.DetailKey != "" {
			ui.Icon(lucide.ChevronRight()).Style(s.Width(16), s.Height(16),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		}
	})
}

// togglePluginSwitch 拨动能力页插件开关:写回三态覆盖
// (pluginSwitchOverride 折算)走 setPluginOverride,与
// 插件管理页同一真相源——改一处另一处同步。全局默认
// 现读 pluginRows,不拿行拷贝猜。
func (br *capsBridge) togglePluginSwitch(u *UI, pluginID string, wantOn bool) {
	rows, bot, _ := u.pluginRows()
	if bot == nil {
		return
	}
	for _, r := range rows {
		if r.ID != pluginID {
			continue
		}
		u.setPluginOverride(br.hostCtx, bot, r,
			pluginSwitchOverride(r.Enabled, wantOn))
		return
	}
}

// detail 是能力明细:返回按钮保留在明细上方,不靠关闭整个抽屉
// 才能回到能力列表。整区 DynamicOn 按明细键+文档查看方式重建。
func (br *capsBridge) detail(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(
			s.Height(38), s.NoShrink(true), s.Align(s.Center), s.Gap(spaceLG),
			s.Padding(style.Pad(0, space10, 0, spaceXL)),
		).Children(func() {
			rkit.BackButton(tk, "返回能力列表", func() {
				u.capsDetail = ""
				br.hostCtx.Invalidate()
			})
			ui.Text("能力明细").Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
		rkit.Divider(tk)
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.DynamicOn(func() string {
				snap := br.Snap.Get()
				if snap == nil || snap.DetailView == nil {
					return ""
				}
				src := false
				if snap.DetailView.Doc != nil {
					src = snap.DetailView.Doc.Source
				}
				return snap.Detail + "\x00" + strconv.FormatBool(src)
			}, func(string) {
				snap := br.Snap.Peek()
				if snap == nil || snap.DetailView == nil {
					return
				}
				br.detailBody(u, snap.DetailView)
			})
		})
	})
}

func (br *capsBridge) detailBody(u *UI, d *capsDetailSnap) {
	tk := br.Tk
	ui.Column().Style(
		s.Gap(spaceXL), s.Width(s.Fill),
		s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL)),
	).Children(func() {
		ui.Column().Style(s.Gap(spaceXS)).Children(func() {
			ui.Text(d.Heading).Style(s.FontSize(17), s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if d.Subtitle != "" {
				ui.Text(d.Subtitle).Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			}
		})
		for _, row := range d.Rows {
			br.detailRow(row)
		}
		if len(d.Params) > 0 {
			ui.Text("参数").Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			for _, p := range d.Params {
				ui.Column().Style(
					s.Gap(spaceXS), s.Width(s.Fill),
					s.Padding(style.Pad(spaceLG, space10)),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						return s.Of(s.Radius(t.BorderRadiusSM),
							s.Background(t.FillTertiary))
					}),
				).Children(func() {
					ui.Text(p.Label).Style(s.FontSize(12), s.FontWeight(s.Weight(500)),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					if p.Value != "" {
						ui.Text(p.Value).Style(s.FontSize(fontCaption), s.LineHeight(1.45),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
					}
				})
			}
		}
		if len(d.Skills) > 0 {
			ui.Column().Style(s.Gap(spaceXS)).Children(func() {
				ui.Text(fmt.Sprintf("技能（%d）", len(d.Skills))).Style(
					s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				for _, sk := range d.Skills {
					ui.Column().Style(s.Gap(spaceXS)).Children(func() {
						ui.Text(sk.Label).Style(s.FontSize(12), s.FontWeight(s.Weight(500)),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
						if sk.Value != "" {
							ui.Text(sk.Value).Style(s.FontSize(fontCaption), s.LineHeight(1.45),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
						}
					})
				}
			})
		}
		if d.Doc != nil {
			br.doc(u, d.Doc)
		}
		for _, note := range d.Notes {
			ui.Text(note).Style(s.FontSize(fontCaption), s.LineHeight(1.45),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		}
	})
}

func (br *capsBridge) detailRow(row capsKV) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceXS)).Children(func() {
		ui.Text(row.Label).Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Text(row.Value).Style(s.FontSize(12), s.LineHeight(1.5),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
	})
}

// doc 画 README.md / SKILL.md 的标题、查看方式切换与正文。默认
// Markdown 视图,切到「源码查看」原样显示;选择按文档 key 记住。
func (br *capsBridge) doc(u *UI, doc *capsDocSnap) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Text(doc.Heading).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			ui.Spacer()
			rkit.Segmented(tk, "文档查看方式", func() []rkit.TabItem {
				return []rkit.TabItem{
					{Value: "view", Label: "视图查看", Selected: !doc.Source},
					{Value: "source", Label: "源码查看", Selected: doc.Source},
				}
			}, func(v string) {
				if u.capsDocSource == nil {
					u.capsDocSource = map[string]bool{}
				}
				u.capsDocSource[doc.Key] = v == "source"
				br.hostCtx.Invalidate()
			})
		})
		switch {
		case strings.TrimSpace(doc.Body) == "":
			ui.Text("(没有正文)").Style(s.FontSize(fontCaption), s.LineHeight(1.45),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		case doc.Source:
			ui.Text(doc.Body).Style(s.FontSize(12), s.LineHeight(1.55),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		default:
			markdownRetained(tk, doc.Body, markdownProps{
				Variant: markdownChat, FontSize: 12})
		}
	})
}
