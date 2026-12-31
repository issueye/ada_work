package ui

// 插件列表页的真保留式实现(mygo 迁移审计批 D 试点)。
//
// 与 旧即时模拟的共存方式(批 E 逐页重写的配方见
// docs/mygo-retained-rewrite-recipe.md):
//   - 挂载:宿主挂载 是既有 retained 挂点(插件槽/markdown 同路),
//     build 只在首次挂载跑一次;关页卸载、开页重建,页面局部信号随之
//     重生,所以跨开合要保留的状态(筛选/展开/确认)仍归宿主 UI 字段。
//   - 状态同步:宿主数据(App/插件宿主/健康快照)不是信号,宿主每帧
//     描述时把页面要读的全部数据折算成一份不可变快照推给桥;快照与
//     上一份 DeepEqual 时不下发,retained 子树零重跑。动作(OnClick)
//     回调用宿主原有方法(togglePlugin 等),写完靠 c.Invalidate 触发
//     下一帧 旧描述把新快照推回来——单向数据流,不双写。
//   - 主题:令牌不走 s.Palette 近似映射(皮肤包的 BgContainer 等不在
//     Palette 里),桥持一份令牌信号,宿主帧推当前 Tokens,样式经
//     s.Dynamic 读它;换肤/明暗切换只重跑样式绑定,不重建元素。
//   - 列表:行项目录进 ui.For(键=插件 id),未变行元素保留,变了的
//     行按 For 语义重建该行;筛选/展开等页内状态变化只影响对应行
//     项目,不整表重描。

import (
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// pluginListSnapshot 是 宿主帧推给 retained 页的全部输入:页面只读它,
// 不直接读 App/UI 字段(动作回调除外)。字段全部可 DeepEqual 比较。
type pluginListSnapshot struct {
	Meta   string
	Notice string
	// RobotPolicyNotice 是机器人模式降级明示(批2):三插件缺失/
	// 停用逐项点名失去什么,空表示全装载或未确认缺失。
	RobotPolicyNotice string
	ConsentErr        string
	SidebarOpen       bool
	BotID             int
	BotName           string
	Filter            pluginLevelFilter
	Query             string
	FilterCounts      map[pluginLevelFilter]int
	Rows              []pluginRow
	// TechOpen/ConsentConfirm/SlotEnabled 是宿主侧页内状态的拷贝:
	// 它们要跨关页保留,不能只活在 retained 信号里。
	TechOpen       map[string]bool
	TrayFocus      string
	ConsentConfirm map[string]string
	SlotEnabled    map[string]bool
	HealthState    healthPageState
	HealthSummary  string
	HealthErr      string
	HealthEmpty    bool
	HealthLoading  bool
	Sidecars       []sidecarHealthRow
	SidecarNA      bool
	Misplaced      []string
}

// pluginListBridge 是 宿主帧与 retained 子树之间的桥(rkit.Bridge:
// 快照+令牌信号+计数器)+ 动作上下文。
type pluginListBridge struct {
	*rkit.Bridge[pluginListSnapshot]
	// hostCtx/bot 是最近一帧的动作上下文:OnClick 里调宿主方法要用
	// (toast/invalidate/机器人 id),每帧刷新,不进快照比较。
	hostCtx *hostui.Context
	bot     *app.Bot
	// query 是搜索框草稿信号(与宿主 pluginListQuery 同步);
	// rowEls 记行元素供跳详情滚动揭示。
	query  *ui.Signal[string]
	rowEls map[string]ui.Element
	// rowBuilds 是 For 行函数运行次数(批 D 量化)。
	rowBuilds int
}

func (u *UI) pluginListBridge() *pluginListBridge {
	if u.pluginListRetained == nil {
		u.pluginListRetained = &pluginListBridge{Bridge: rkit.NewBridge[pluginListSnapshot](),
			query: ui.NewSignal(""), rowEls: map[string]ui.Element{}}
	}
	return u.pluginListRetained
}

// pluginListPageView 是整页入口(宿主每帧调用):折算快照推给桥,
// 再挂 retained 子树。描述成本只剩快照折算+比较,页面元素不重描。
func (u *UI) pluginListPageView(c *hostui.Context) {
	tk := theme.TokensOf(c.Beta())
	rows, bot, _ := u.pluginRows()
	u.ensurePluginHealth(bot)
	br := u.pluginListBridge()
	br.hostCtx = c
	br.bot = bot
	br.Push(u.pluginListSnapshotOf(rows, bot), tk)
	if br.query.Peek() != u.pluginListQuery {
		br.query.Set(u.pluginListQuery)
	}
	// 跳详情滚动揭示:行元素已构建时 Reveal 到可视区(等一帧
	// 布局;元素未就绪时保留待揭示,下一帧再试)。目标行
	// 始终不存在时重试有上限(批1),超限放弃不无限排帧。
	if u.pluginListReveal != "" {
		if el, ok := br.rowEls[u.pluginListReveal]; ok {
			el.Reveal(ui.Rect{X: 0, Y: 0, W: 1, H: 1})
			u.pluginListReveal = ""
			u.pluginListRevealFrames = 0
		} else if u.pluginListRevealFrames >= revealRetryLimit {
			u.pluginListReveal = ""
			u.pluginListRevealFrames = 0
		} else {
			u.pluginListRevealFrames++
			c.After(16 * time.Millisecond)
		}
	}
}

// pluginListSnapshotOf 把宿主当前状态折算成快照(纯读,不改状态)。
func (u *UI) pluginListSnapshotOf(rows []pluginRow, bot *app.Bot) *pluginListSnapshot {
	desktopCount, botCount := 0, 0
	counts := map[pluginLevelFilter]int{}
	slotEnabled := map[string]bool{}
	for _, r := range rows {
		if r.Source.Has(SourceDesktop) {
			desktopCount++
		}
		if r.Source.Has(SourceBot) {
			botCount++
		}
		for _, f := range pluginLevelFilters {
			if f.Filter.matches(r.Level) {
				counts[f.Filter]++
			}
		}
		for _, slot := range uniquePluginSlots(r.Slots) {
			slotEnabled[r.ID+"\x00"+slot.Slot] = u.App == nil || u.App.PluginSlotEnabled(r.ID, slot.Slot)
		}
	}
	// 托盘只数随窗口装载的桌面入口；这里是桌面与机器人运行时合并后的
	// 并集，因此明确写出三个口径，避免「为什么从 11 变成了 58」的困惑。
	meta := "共 " + strconv.Itoa(len(rows)) + " 项 · 桌面侧 " + strconv.Itoa(desktopCount) +
		" · 机器人侧 " + strconv.Itoa(botCount)
	snap := &pluginListSnapshot{
		Meta:   meta,
		Notice: u.pluginNoticeText,
		RobotPolicyNotice: func() string {
			if u.App == nil {
				return ""
			}
			return u.App.RobotPolicyStatusFor(bot).NoticeText()
		}(),
		ConsentErr:     u.pluginConsentErr,
		SidebarOpen:    u.sidebarOpen,
		Filter:         u.pluginLevelFilter,
		Query:          u.pluginListQuery,
		FilterCounts:   counts,
		Rows:           rows,
		TechOpen:       copyBoolMap(u.pluginTechOpen),
		TrayFocus:      u.pluginTrayFocus,
		ConsentConfirm: copyStringMap(u.pluginConsentConfirm),
		SlotEnabled:    slotEnabled,
		HealthErr:      u.pluginHealthErr,
		HealthLoading:  u.pluginHealthLoading,
	}
	if bot != nil {
		snap.BotID = bot.ID
		snap.BotName = bot.Name
		snap.Meta += "（" + bot.Name + "）"
	}
	hasData := bot != nil && u.pluginHealthBotID == bot.ID && u.pluginHealth != nil
	snap.HealthState = resolveHealthPageState(bot != nil,
		bot != nil && u.pluginHealthBotID == bot.ID && u.pluginHealthNoProcess,
		u.pluginHealthLoading, u.pluginHealthErr, hasData)
	if snap.HealthState == healthReady {
		snap.HealthSummary = healthSummary(u.pluginHealth)
		snap.HealthEmpty = len(u.pluginHealth) == 0
	}
	if sidecars := u.sidecarHealthRows(); sidecars == nil {
		snap.SidecarNA = true
	} else {
		snap.Sidecars = sidecars
	}
	for _, m := range u.cachedMisplacedPlugins(bot) {
		snap.Misplaced = append(snap.Misplaced, m.Text())
	}
	return snap
}

func copyBoolMap(in map[string]bool) map[string]bool {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func copyStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// --- retained 视图(只运行一次;变化全走信号绑定) ---

func (br *pluginListBridge) view(u *UI) {
	br.Builds++
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0),
		s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			tk := br.Tk.Get()
			attrs := []s.Attr{s.Background(tk.BgContainer)}
			if snap := br.Snap.Get(); snap != nil && snap.SidebarOpen {
				attrs = append(attrs,
					s.BorderWidth(style.Pad(0, 0, 0, 1)),
					s.BorderColor(tk.Border), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		br.header(u)
		ui.Box().Style(s.Height(1), s.NoShrink(true), br.bg(func(tk *theme.Tokens) s.Color {
			return tk.BorderSecondary
		}))
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(
				s.Padding(style.Pad(space2XL)), s.Gap(spaceLG), s.Width(s.Fill),
			).Children(func() {
				// 降级横幅升档(UED 批3):能力实际缺失比落点
				// 诊断更影响使用,同 consent 横幅档(WarningBg
				// +描边+13px),排在普通 Notice 之前不被埋。
				ui.Show(func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.RobotPolicyNotice != ""
				}, func() {
					ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
						s.Width(s.Fill), s.Radius(6),
						s.Padding(style.Pad(spaceXL, space2XL)),
						s.Dynamic(func() s.Attr {
							tk := br.Tk.Get()
							return s.Of(s.Background(tk.WarningBg),
								s.BorderWidth(style.Pad(1)),
								s.BorderColor(tk.WarningBorder),
								s.BorderStyle(s.Solid))
						})).Children(func() {
						ui.Icon(lucide.TriangleAlert()).Style(s.Width(16), s.Height(16),
							s.NoShrink(true),
							br.fg(func(tk *theme.Tokens) s.Color { return tk.WarningText }))
						ui.Text(func() string { return br.Snap.Get().RobotPolicyNotice }).Style(
							s.FontSize(13), s.LineHeight(1.5), s.Grow(1), s.MinWidth(0),
							br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
					})
				})
				ui.Show(func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.Notice != ""
				}, func() {
					ui.Text(func() string { return br.Snap.Get().Notice }).Style(
						s.FontSize(fontCaption), s.LineHeight(1.5),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
				})
				ui.Show(func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.ConsentErr != ""
				}, func() {
					ui.Text(func() string {
						return "待同意记录读取失败:" + br.Snap.Get().ConsentErr
					}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.Error }))
				})
				br.healthSection(u)
				br.misplacedSection()
				br.filterBar(u)
				ui.Show(func() bool {
					snap := br.Snap.Get()
					return snap != nil && len(filterPluginRowsQuery(snap.Rows, snap.Filter, snap.Query)) == 0
				}, func() {
					ui.Text("没有符合当前筛选/搜索的插件。").Style(
						s.FontSize(12), br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
				})
				br.table(u)
			})
		})
	})
}

// header 是与主对话标题栏同高的页头(口径同 pageHeader)。
func (br *pluginListBridge) header(u *UI) {
	ui.Row().Style(
		s.Height(chatHeaderHeight), s.NoShrink(true),
		s.Padding(style.Pad(spaceLG, space2XL)), s.Gap(spaceLG), s.Align(s.Center),
	).Children(func() {
		returnSessionButton(br.Tk, func() { u.closePluginList(br.hostCtx) })
		ui.Icon(lucide.Puzzle()).Style(s.Width(16), s.Height(16),
			br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			ui.Text("插件列表").Style(s.FontSize(16), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Meta
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
			br.hintButton()
		})
		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
			// 无事件时的手动刷新:重扫目录挂载新面板、移除已删除
			// 插件、重读待同意记录、刷新工具明细。
			rkit.Button(br.Tk, "刷新", rkit.BtnOutline, func() {
				u.refreshPlugins(br.bot)
				br.hostCtx.Invalidate()
			})
		})
	})
}

func (br *pluginListBridge) hintButton() {
	hint := "等级按当前机器人三层目录（全局/项目/机器人）扫描判定，未命中的机器人插件按内置标；全局开关是所有机器人的默认，机器人覆盖只对当前机器人、重启进程后生效。"
	rkit.FocusRing(ui.ButtonBase()).Label("查看说明").Tooltip(hint).Style(
		s.Width(28), s.Height(28), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			return s.Hover(s.Background(br.Tk.Get().FillTertiary))
		}),
	).Children(func() {
		ui.Icon(lucide.CircleAlert()).Style(s.Width(14), s.Height(14),
			br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
	})
}

// bg/fg 是令牌颜色绑定(rkit.Bg/Fg)。
func (br *pluginListBridge) bg(pick func(*theme.Tokens) s.Color) s.Attr {
	return rkit.Bg(br.Tk, pick)
}

func (br *pluginListBridge) fg(pick func(*theme.Tokens) s.Color) s.Attr {
	return rkit.Fg(br.Tk, pick)
}

func healthTagTone(state string) rkit.TagTone {
	switch state {
	case "active":
		return rkit.TagSuccess
	case "failed":
		return rkit.TagDanger
	case "pending", "loading", "unloading":
		return rkit.TagWarning
	default:
		return rkit.TagNeutral
	}
}

// healthSection 是运行健康区:内容随快照变,整区用 DynamicOn 按
// 健康相关字段的摘要键重建(区小,重建便宜;行表才需要 For 复用)。
func (br *pluginListBridge) healthSection(u *UI) {
	ui.DynamicOn(func() string {
		snap := br.Snap.Get()
		if snap == nil {
			return ""
		}
		var b strings.Builder
		b.WriteString(strconv.Itoa(int(snap.HealthState)))
		b.WriteString("\x00" + snap.HealthSummary + "\x00" + snap.HealthErr)
		b.WriteString("\x00" + strconv.FormatBool(snap.HealthEmpty))
		b.WriteString("\x00" + strconv.FormatBool(snap.HealthLoading))
		b.WriteString("\x00" + strconv.FormatBool(snap.SidecarNA))
		for _, r := range snap.Sidecars {
			b.WriteString("\x00" + r.Name + "|" + r.State + "|" + r.Detail + "|" + strconv.FormatBool(r.Bad))
		}
		return b.String()
	}, func(string) {
		snap := br.Snap.Peek()
		if snap == nil {
			return
		}
		// 行式去卡片(UI v2 批2):段与段靠发丝线分隔,不套
		// 边框盒子。插件内界面同口径归批4。
		ui.Column().Style(
			s.Gap(spaceSM), s.Padding(style.Pad(spaceLG, spaceXS, spaceXL, spaceXS)),
			s.Dynamic(func() s.Attr {
				tk := br.Tk.Get()
				return s.Of(
					s.BorderWidth(style.Pad(0, 0, 1, 0)),
					s.BorderColor(tk.BorderSecondary),
					s.BorderStyle(s.Solid))
			}),
		).Children(func() {
			ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
				ui.Icon(lucide.CheckCircle()).Style(s.Width(14), s.Height(14),
					br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
				ui.Text("运行健康").Style(s.FontSize(fontBody), s.FontWeight(s.Weight(600)),
					s.SingleLine(true), br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
				if snap.HealthState == healthReady {
					ui.Text(snap.HealthSummary).Style(s.FontSize(fontCaption), s.SingleLine(true),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
				}
				ui.Spacer()
				label := "刷新健康"
				if snap.HealthLoading {
					label = "拉取中…"
				}
				rkit.Button(br.Tk, label, rkit.BtnOutline, func() {
					if u.pluginHealthLoading {
						return
					}
					u.pluginHealthStale = true
					br.hostCtx.Invalidate()
				})
			})
			note := func(text string, danger bool) {
				pick := func(tk *theme.Tokens) s.Color { return tk.TextTertiary }
				if danger {
					pick = func(tk *theme.Tokens) s.Color { return tk.Error }
				}
				ui.Text(text).Style(s.FontSize(fontCaption), br.fg(pick))
			}
			switch snap.HealthState {
			case healthNoBot:
				note("当前对话还没有绑定机器人：选一个机器人并启动它，这里显示其 agent 进程的插件运行状态。", false)
			case healthNoProcess:
				note("当前机器人没有运行中的进程：启动机器人后点「刷新健康」，这里显示每个插件的运行状态、最近错误与重载次数。", false)
			case healthLoading:
				note("正在拉取插件健康…", false)
			case healthFailed:
				note("插件健康拉取失败："+snap.HealthErr, true)
			case healthReady:
				if snap.HealthErr != "" {
					note("刷新失败（下面是上次快照）："+snap.HealthErr, true)
				}
				if snap.HealthEmpty {
					note("agent 进程里没有任何插件实例。", false)
				}
			}
			// sidecar 与插件健康同一区:桌面侧独立进程,不随机器人
			// 进程启停,无机器人时也照常显示。
			if snap.SidecarNA {
				note("sidecar 健康不可用：插件宿主未就绪。", false)
				return
			}
			for _, r := range snap.Sidecars {
				r := r
				ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
					ui.Icon(lucide.CPU()).Style(s.Width(13), s.Height(13),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
					ui.Text(r.Name).Style(s.FontSize(fontCaption), s.SingleLine(true),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
					tone := rkit.TagNeutral
					if r.State == "运行中" {
						tone = rkit.TagSuccess
					} else if r.Bad {
						tone = rkit.TagDanger
					}
					rkit.Tag(br.Tk, r.State, tone)
					if r.Detail != "" {
						ui.Text(r.Detail).Style(s.FontSize(fontCaption),
							br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
					}
				})
			}
		})
	})
}

// misplacedSection 是落点诊断区:无误放不画(Show),有则逐条行内呈现。
func (br *pluginListBridge) misplacedSection() {
	ui.Show(func() bool {
		snap := br.Snap.Get()
		return snap != nil && len(snap.Misplaced) > 0
	}, func() {
		ui.Column().Style(
			s.Gap(spaceSM), s.Padding(style.Pad(spaceLG, spaceXL, spaceXL, spaceXL)),
			s.Dynamic(func() s.Attr {
				tk := br.Tk.Get()
				return s.Of(
					s.BorderWidth(style.Pad(0, 0, 1, 2)),
					s.BorderColor(tk.Warning),
					s.BorderStyle(s.Solid))
			}),
		).Children(func() {
			ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
				ui.Icon(lucide.TriangleAlert()).Style(s.Width(14), s.Height(14),
					br.fg(func(tk *theme.Tokens) s.Color { return tk.Warning }))
				ui.Text("落点诊断").Style(s.FontSize(fontBody), s.FontWeight(s.Weight(600)),
					s.SingleLine(true), br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
				ui.Text("以下插件不在四级扫描层内，重启桌面与机器人也看不到").
					Style(s.FontSize(fontCaption),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
			})
			ui.For(func() []string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Misplaced
				}
				return nil
			}, func(text string) string { return text }, func(text string) {
				ui.Text(text).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
					br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
			})
		})
	})
}

// filterBar 是等级筛选胶囊行:胶囊本身进 For,计数/选中变化只重建
// 对应胶囊;窄窗自动换行。
func (br *pluginListBridge) filterBar(u *UI) {
	type capsule struct {
		Filter   pluginLevelFilter
		Label    string
		Selected bool
	}
	ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
		rkit.SearchInput(br.Tk, br.query, "搜索插件", "搜索名称、id 或说明…", func() {
			u.pluginListQuery = br.query.Peek()
			br.hostCtx.Invalidate()
		})
		ui.Text("等级").Style(s.FontSize(fontCaption), s.SingleLine(true),
			br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
		ui.For(func() []capsule {
			snap := br.Snap.Get()
			if snap == nil {
				return nil
			}
			out := make([]capsule, 0, len(pluginLevelFilters))
			for _, f := range pluginLevelFilters {
				out = append(out, capsule{
					Filter:   f.Filter,
					Label:    f.Label + " " + strconv.Itoa(snap.FilterCounts[f.Filter]),
					Selected: snap.Filter == f.Filter,
				})
			}
			return out
		}, func(c capsule) pluginLevelFilter { return c.Filter }, func(c capsule) {
			rkit.ButtonState(br.Tk, c.Label, rkit.BtnOutline, c.Selected, func() {
				u.pluginLevelFilter = c.Filter
				br.hostCtx.Invalidate()
			})
		})
	})
}

// pluginTableItem 是行表的扁平项目:分组头或插件行。扁平化让 For
// 按插件 id 复用行元素——分组嵌套会让一行变化重建整组。
type pluginTableItem struct {
	Key        string
	GroupLabel string
	GroupCount int
	Row        *pluginRow
	Focused    bool
	ShowDetail bool
	Detail     string
	BotName    string
	HasBot     bool
	Confirm    string
	Slots      []pluginSlotItem
}

type pluginSlotItem struct {
	Slot    string
	Label   string
	Enabled bool
}

// table 是插件表:分组头与行同列扁平进 For。
func (br *pluginListBridge) table(u *UI) {
	// 行表发丝线分隔,行间不留卡片间距。
	ui.Column().Children(func() {
		pagedFor(br.Tk, 100, func() []pluginTableItem {
			snap := br.Snap.Get()
			if snap == nil {
				return nil
			}
			shown := filterPluginRowsQuery(snap.Rows, snap.Filter, snap.Query)
			var items []pluginTableItem
			for _, group := range groupPluginRows(shown) {
				items = append(items, pluginTableItem{
					Key:        "group:" + group.Category.Key,
					GroupLabel: group.Category.Label,
					GroupCount: len(group.Rows),
				})
				for i := range group.Rows {
					r := group.Rows[i]
					focused := snap.TrayFocus != "" && r.ID == snap.TrayFocus
					detail := pluginDetailLine(r)
					if hd := pluginHealthDetailLine(r.Health); hd != "" {
						if detail != "" {
							detail += "\n"
						}
						detail += hd
					}
					item := pluginTableItem{
						Key:     "row:" + r.ID,
						Row:     &r,
						Focused: focused,
						// 详情展开:明确点过(TechOpen 有键)以它为准,
						// 聚焦行可真正收起;没点过时聚焦行首展。
						ShowDetail: func() bool {
							if open, ok := snap.TechOpen[r.ID]; ok {
								return open
							}
							return focused
						}(),
						Detail:  detail,
						BotName: snap.BotName,
						HasBot:  snap.BotID != 0,
					}
					if r.Consent != nil {
						item.Confirm = snap.ConsentConfirm[r.Consent.PluginID+"\x00"+r.Consent.Dir]
					}
					if item.ShowDetail && r.Source.Has(SourceDesktop) {
						for _, slot := range uniquePluginSlots(r.Slots) {
							label := slot.Slot
							if slot.Component != "" {
								label += " / " + slot.Component
							}
							item.Slots = append(item.Slots, pluginSlotItem{
								Slot:    slot.Slot,
								Label:   label,
								Enabled: snap.SlotEnabled[r.ID+"\x00"+slot.Slot],
							})
						}
					}
					items = append(items, item)
				}
			}
			return items
		}, func(item pluginTableItem) string { return item.Key }, func(item pluginTableItem) {
			if item.Row == nil {
				ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center),
					s.Padding(style.Pad(spaceLG, spaceXS, spaceXS, spaceXS))).Children(func() {
					ui.Text(item.GroupLabel).Style(s.FontSize(fontCaption),
						s.FontWeight(s.Weight(600)), s.SingleLine(true),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
					ui.Text(strconv.Itoa(item.GroupCount)).Style(s.FontSize(fontCaption),
						s.SingleLine(true),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
				})
				return
			}
			br.row(u, item)
		})
	})
}

// row 是一行插件:发丝线分隔行式去卡片(UI v2 批2 设计稿
// plugins 行式);从插件面板进入的行用中性灰底+左主色线标出。
func (br *pluginListBridge) row(u *UI, item pluginTableItem) {
	br.rowBuilds++
	r := *item.Row
	br.rowEls[r.ID] = ui.Column().Style(
		s.Gap(spaceMD), s.Padding(style.Pad(spaceLG, spaceXS, spaceXL, spaceXS)),
		s.Dynamic(func() s.Attr {
			tk := br.Tk.Get()
			if item.Focused {
				return s.Of(s.Background(tk.FillTertiary),
					s.BorderWidth(style.Pad(0, 0, 1, 2)),
					s.BorderColor(tk.PrimaryText), s.BorderStyle(s.Solid))
			}
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 1, 0)),
				s.BorderColor(tk.BorderSecondary), s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Icon(rowPluginGlyph(r)).Style(s.Width(14), s.Height(14),
				s.Dynamic(func() s.Attr {
					return s.TextColor(healthIconColor(br.Tk.Get(), r))
				}))
			ui.Text(pluginDisplayName(r.ID, r.Name)).Style(s.FontSize(fontBody),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
			ui.Text("#"+r.ID).Style(s.FontSize(fontCaption), s.SingleLine(true),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
			rkit.Tag(br.Tk, r.Source.Label(), rkit.TagNeutral)
			rkit.Tag(br.Tk, "等级·"+r.Level.Label(), rkit.TagAccent)
			if r.Health != nil {
				rkit.Tag(br.Tk, healthStateLabel(r.Health.State), healthTagTone(r.Health.State))
				if r.Health.Reloads > 0 {
					rkit.Tag(br.Tk, "重载 "+strconv.Itoa(r.Health.Reloads)+" 次", rkit.TagNeutral)
				}
			}
			for _, badge := range pluginRowBadges(r, item.HasBot) {
				rkit.Tag(br.Tk, badge, rkit.TagDanger)
			}
			if r.Consent != nil {
				rkit.Tag(br.Tk, "待同意", rkit.TagWarning)
			}
			if item.Focused {
				rkit.Tag(br.Tk, "从插件面板进入", rkit.TagAccent)
			}
			ui.Spacer()
			if r.Enabled && r.Source.Has(SourceDesktop) {
				info := plugins.PluginInfo{ID: r.ID, Name: r.Name, Slots: r.Slots}
				if u.pluginEnterable(info) {
					// 列表直达:不止抽屉一条入口,行内直接打开
					// 整页/窗口/抽屉/弹窗(落点与抽屉共用)。
					rkit.ButtonEx(br.Tk, "打开", "打开插件 "+pluginDisplayName(r.ID, r.Name), rkit.BtnOutline, false, func() {
						u.enterPlugin(br.hostCtx, info)
						br.hostCtx.Invalidate()
					})
				}
			}
			if item.Detail != "" {
				label := "技术详情"
				if item.ShowDetail {
					label = "收起详情"
				}
				rkit.Button(br.Tk, label, rkit.BtnGhost, func() {
					if u.pluginTechOpen == nil {
						u.pluginTechOpen = map[string]bool{}
					}
					u.pluginTechOpen[r.ID] = !item.ShowDetail
					br.hostCtx.Invalidate()
				})
			}
			if r.Version != "" {
				ui.Text(r.Version).Style(s.FontSize(fontCaption),
					br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
			}
		})
		if r.Description != "" {
			ui.Text(r.Description).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
		}
		if r.RobotPolicyNote != "" {
			pick := func(tk *theme.Tokens) s.Color { return tk.TextTertiary }
			if r.RobotPolicyMissing {
				pick = func(tk *theme.Tokens) s.Color { return tk.Warning }
			}
			ui.Text(r.RobotPolicyNote).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				br.fg(pick))
		}
		br.consentSection(u, item)
		br.rowControls(u, item)
		if item.Detail != "" && item.ShowDetail {
			ui.Text(item.Detail).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
		}
		if len(item.Slots) > 0 {
			ui.Column().Style(s.Gap(spaceXS)).Children(func() {
				ui.Text("桌面槽位（可单独停用，不影响该插件的其它槽位）").
					Style(s.FontSize(fontCaption),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
				for _, slot := range item.Slots {
					slot := slot
					ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
						ui.Text(slot.Label).Style(s.FontSize(fontCaption), s.SingleLine(true),
							br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
						if !slot.Enabled {
							rkit.Tag(br.Tk, "槽位已停用", rkit.TagDanger)
						}
						ui.Spacer()
						label := "停用插槽"
						if !slot.Enabled {
							label = "启用插槽"
						}
						rkit.Button(br.Tk, label, rkit.BtnOutline, func() {
							u.togglePluginSlot(br.hostCtx, r, slot.Slot)
						})
					})
				}
			})
		}
	})
}

// rowControls 是行内启停控制区(不加弹窗):全局开关与当前机器人
// 覆盖分开标注生效范围,口径同旧实现。
func (br *pluginListBridge) rowControls(u *UI, item pluginTableItem) {
	r := *item.Row
	ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
		globalState := "开"
		if !r.Enabled {
			globalState = "关"
		}
		ui.Text("全局默认（所有机器人）："+globalState).Style(s.FontSize(fontCaption),
			s.SingleLine(true), br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
		if r.RobotPolicyMissing && r.Enabled {
			// 缺失原因不在全局开关(preset/清单/装配):此时点全局停用
			// 会把不存在的 id 写进停用集,agent 启动将报引用不存在。
			ui.Text("全局开关不解决缺失：先换新 presets/plugins 或改 preset").Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
		} else {
			label := "全局停用"
			if !r.Enabled {
				label = "全局启用"
			}
			rkit.Button(br.Tk, label, rkit.BtnOutline, func() {
				u.togglePlugin(br.hostCtx, r)
			})
		}
		if !item.HasBot || !overrideApplicable(r) {
			return
		}
		state := overrideState(r.Enabled, r.Override)
		effective := "开"
		if !state.EffectiveEnabled {
			effective = "关"
		}
		ui.Text("仅当前机器人（"+item.BotName+"）：当前有效 "+effective+"，重启进程后生效").
			Style(s.FontSize(fontCaption), s.SingleLine(true),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
		for _, option := range []struct {
			override app.PluginOverride
			label    string
		}{
			{app.OverrideFollow, "跟随全局"},
			{app.OverrideOn, "仅此机器人开"},
			{app.OverrideOff, "仅此机器人关"},
		} {
			option := option
			rkit.ButtonState(br.Tk, option.label, rkit.BtnOutline, r.Override == option.override, func() {
				u.setPluginOverride(br.hostCtx, br.bot, r, option.override)
			})
		}
	})
}

// consentSection 是一行内的待同意区:明细与两段式行内确认,深度 0。
func (br *pluginListBridge) consentSection(u *UI, item pluginTableItem) {
	r := *item.Row
	rec := r.Consent
	if rec == nil || !item.HasBot {
		return
	}
	key := rec.PluginID + "\x00" + rec.Dir
	ui.Column().Style(
		s.Gap(spaceSM), s.Padding(style.Pad(spaceLG, spaceXL)),
		s.Dynamic(func() s.Attr {
			tk := br.Tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 0, 2)),
				s.BorderColor(tk.Warning), s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Icon(lucide.ShieldAlert()).Style(s.Width(14), s.Height(14),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.Warning }))
			ui.Text("待同意:机器人申请激活这个插件的新增权限").Style(s.FontSize(fontBody),
				s.FontWeight(s.Weight(600)),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
		})
		note := func(text string, tertiary bool) {
			pick := func(tk *theme.Tokens) s.Color { return tk.TextSecondary }
			if tertiary {
				pick = func(tk *theme.Tokens) s.Color { return tk.TextTertiary }
			}
			ui.Text(text).Style(s.FontSize(fontCaption), s.LineHeight(1.5), br.fg(pick))
		}
		if len(rec.Expansion) > 0 {
			note("新增权限明细:", false)
			for _, expansion := range rec.Expansion {
				note("· "+consentExpansionLabel(expansion), false)
			}
		} else {
			note("新增权限明细:(记录里没有扩大条目,同意前请核对插件目录)", false)
		}
		note("落点:"+rec.Dir+"（"+consentLevel(rec.Scope).Label()+"层）", true)
		if rec.Scope == "workspace" {
			note("项目层插件的面板不会在桌面挂载(桌面不扫描项目层);同意后机器人侧工具可激活。", true)
		}
		switch item.Confirm {
		case "approve":
			ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
				note("确认同意以上权限?同意后请让机器人再次激活这个插件。", false)
				rkit.Button(br.Tk, "确认同意", rkit.BtnPrimary, func() {
					u.decidePluginConsent(br.hostCtx, br.bot, rec, true)
				})
				rkit.Button(br.Tk, "取消", rkit.BtnOutline, func() {
					delete(u.pluginConsentConfirm, key)
					br.hostCtx.Invalidate()
				})
			})
		case "reject":
			ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
				note("确认拒绝?同一权限面机器人不会再重复申请。", false)
				rkit.Button(br.Tk, "确认拒绝", rkit.BtnPrimary, func() {
					u.decidePluginConsent(br.hostCtx, br.bot, rec, false)
				})
				rkit.Button(br.Tk, "取消", rkit.BtnOutline, func() {
					delete(u.pluginConsentConfirm, key)
					br.hostCtx.Invalidate()
				})
			})
		default:
			ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
				rkit.Button(br.Tk, "同意", rkit.BtnPrimary, func() {
					if u.pluginConsentConfirm == nil {
						u.pluginConsentConfirm = map[string]string{}
					}
					u.pluginConsentConfirm[key] = "approve"
					br.hostCtx.Invalidate()
				})
				rkit.Button(br.Tk, "拒绝", rkit.BtnOutline, func() {
					if u.pluginConsentConfirm == nil {
						u.pluginConsentConfirm = map[string]string{}
					}
					u.pluginConsentConfirm[key] = "reject"
					br.hostCtx.Invalidate()
				})
			})
		}
	})
}
