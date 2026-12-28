package ui

// 插件列表页的真保留式实现(mygo 迁移审计批 D 试点)。
//
// 与 mui 即时模拟的共存方式(批 E 逐页重写的配方见
// docs/mygo-retained-rewrite-recipe.md):
//   - 挂载:mui.Custom 是既有 retained 挂点(插件槽/markdown 同路),
//     build 只在首次挂载跑一次;关页卸载、开页重建,页面局部信号随之
//     重生,所以跨开合要保留的状态(筛选/展开/确认)仍归宿主 UI 字段。
//   - 状态同步:宿主数据(App/插件宿主/健康快照)不是信号,mui 每帧
//     描述时把页面要读的全部数据折算成一份不可变快照推给桥;快照与
//     上一份 DeepEqual 时不下发,retained 子树零重跑。动作(OnClick)
//     回调用宿主原有方法(togglePlugin 等),写完靠 c.Invalidate 触发
//     下一帧 mui 描述把新快照推回来——单向数据流,不双写。
//   - 主题:令牌不走 s.Palette 近似映射(皮肤包的 BgContainer 等不在
//     Palette 里),桥持一份令牌信号,mui 帧推当前 Tokens,样式经
//     s.Dynamic 读它;换肤/明暗切换只重跑样式绑定,不重建元素。
//   - 列表:行项目录进 ui.For(键=插件 id),未变行元素保留,变了的
//     行按 For 语义重建该行;筛选/展开等页内状态变化只影响对应行
//     项目,不整表重描。

import (
	"reflect"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
)

// pluginListSnapshot 是 mui 帧推给 retained 页的全部输入:页面只读它,
// 不直接读 App/UI 字段(动作回调除外)。字段全部可 DeepEqual 比较。
type pluginListSnapshot struct {
	Meta         string
	Notice       string
	ConsentErr   string
	SidebarOpen  bool
	BotID        int
	BotName      string
	Filter       pluginLevelFilter
	FilterCounts map[pluginLevelFilter]int
	Rows         []pluginRow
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

// pluginListBridge 是 mui 帧与 retained 子树之间的桥:信号 + 动作上下文。
type pluginListBridge struct {
	snap *ui.Signal[*pluginListSnapshot]
	tk   *ui.Signal[*theme.Tokens]
	// muiCtx/bot 是最近一帧的动作上下文:OnClick 里调宿主方法要用
	// (toast/invalidate/机器人 id),每帧刷新,不进快照比较。
	muiCtx *mui.Context
	bot    *app.Bot
	// 计数器(批 D 量化):builds 是 retained 视图函数运行次数,
	// pushes/pushSkips 是快照下发/等值跳过次数,rowBuilds 是
	// For 行函数运行次数。只在 UI 线程写,测试读。
	builds    int
	pushes    int
	pushSkips int
	rowBuilds int
}

func (u *UI) pluginListBridge() *pluginListBridge {
	if u.pluginListRetained == nil {
		u.pluginListRetained = &pluginListBridge{
			snap: ui.NewSignalFunc[*pluginListSnapshot](nil, func(a, b *pluginListSnapshot) bool {
				return reflect.DeepEqual(a, b)
			}),
			tk: ui.NewSignalFunc[*theme.Tokens](nil, func(a, b *theme.Tokens) bool {
				return reflect.DeepEqual(a, b)
			}),
		}
	}
	return u.pluginListRetained
}

// pluginListPageView 是整页入口(mui 每帧调用):折算快照推给桥,
// 再挂 retained 子树。描述成本只剩快照折算+比较,页面元素不重描。
func (u *UI) pluginListPageView(c *mui.Context) {
	tk := theme.TokensOf(c)
	rows, bot, _ := u.pluginRows()
	u.ensurePluginHealth(bot)
	br := u.pluginListBridge()
	br.muiCtx = c
	br.bot = bot
	snap := u.pluginListSnapshotOf(rows, bot)
	if reflect.DeepEqual(br.snap.Peek(), snap) {
		br.pushSkips++
	} else {
		br.pushes++
		br.snap.Set(snap)
	}
	if !reflect.DeepEqual(br.tk.Peek(), tk) {
		br.tk.Set(tk)
	}
	mui.Custom(c, "plugin-list-retained", func() {
		br.view(u)
	}).Grow(1).Basis(0).MinWidth(0).MinHeight(0)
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
		Meta:           meta,
		Notice:         u.pluginNoticeText,
		ConsentErr:     u.pluginConsentErr,
		SidebarOpen:    u.sidebarOpen,
		Filter:         u.pluginLevelFilter,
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
	br.builds++
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0),
		s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			tk := br.tk.Get()
			attrs := []s.Attr{s.Background(tk.BgContainer)}
			if snap := br.snap.Get(); snap != nil && snap.SidebarOpen {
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
				ui.Show(func() bool {
					snap := br.snap.Get()
					return snap != nil && snap.Notice != ""
				}, func() {
					ui.Text(func() string { return br.snap.Get().Notice }).Style(
						s.FontSize(fontCaption), s.LineHeight(1.5),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
				})
				ui.Show(func() bool {
					snap := br.snap.Get()
					return snap != nil && snap.ConsentErr != ""
				}, func() {
					ui.Text(func() string {
						return "待同意记录读取失败:" + br.snap.Get().ConsentErr
					}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.Error }))
				})
				br.healthSection(u)
				br.misplacedSection()
				br.filterBar(u)
				ui.Show(func() bool {
					snap := br.snap.Get()
					return snap != nil && len(filterPluginRows(snap.Rows, snap.Filter)) == 0
				}, func() {
					ui.Text("没有符合当前等级筛选的插件。").Style(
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
		ui.Icon(lucide.Puzzle()).Style(s.Width(16), s.Height(16),
			br.fg(func(tk *theme.Tokens) s.Color { return tk.TextSecondary }))
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			ui.Text("插件列表").Style(s.FontSize(15), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
			ui.Text(func() string {
				if snap := br.snap.Get(); snap != nil {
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
			br.smallButton("刷新", btnOutline, func() {
				u.refreshPlugins(br.bot)
				br.muiCtx.Invalidate()
			})
			br.backButton(u)
		})
	})
}

func (br *pluginListBridge) hintButton() {
	hint := "等级按当前机器人四层目录（全局/编排/项目/机器人）扫描判定，未命中的机器人插件按内置标；全局开关是所有机器人的默认，机器人覆盖只对当前机器人、重启进程后生效。"
	ui.ButtonBase().Label("查看说明").Tooltip(hint).Style(
		s.Width(18), s.Height(18), s.Radius(9), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			return s.Hover(s.Background(br.tk.Get().PrimaryFillQuaternary))
		}),
	).Children(func() {
		ui.Icon(lucide.CircleAlert()).Style(s.Width(14), s.Height(14),
			br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
	})
}

func (br *pluginListBridge) backButton(u *UI) {
	ui.ButtonBase().Label("返回对话").OnClick(func() {
		u.closePluginList(br.muiCtx)
	}).Style(
		s.Height(28), s.PaddingX(design.Space10), s.Gap(spaceMD), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			tk := br.tk.Get()
			return s.Of(
				s.Radius(tk.BorderRadius),
				s.Background(tk.PrimaryBg),
				s.BorderWidth(style.Pad(1)), s.BorderColor(tk.PrimaryBorder),
				s.BorderStyle(s.Solid),
				s.Hover(s.Background(tk.PrimaryBgHover), s.BorderColor(tk.PrimaryBorderHover)),
				s.Pressed(s.Background(tk.PrimaryBgHover), s.BorderColor(tk.PrimaryBorderHover)),
			)
		}),
	).Children(func() {
		ui.Icon(lucide.ArrowLeft()).Style(s.Width(14), s.Height(14), s.NoShrink(true),
			br.fg(func(tk *theme.Tokens) s.Color { return tk.PrimaryText }))
		ui.Text("返回对话").Style(s.FontSize(design.FontLabel), s.FontWeight(s.Weight(600)),
			s.SingleLine(true), br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
	})
}

// bg/fg 是令牌颜色绑定:样式属性经 s.Dynamic 读令牌信号,换肤只
// 重跑绑定。颜色选择函数在绑定内求值,不在视图主体里读信号。
func (br *pluginListBridge) bg(pick func(*theme.Tokens) s.Color) s.Attr {
	return s.Dynamic(func() s.Attr { return s.Background(pick(br.tk.Get())) })
}

func (br *pluginListBridge) fg(pick func(*theme.Tokens) s.Color) s.Attr {
	return s.Dynamic(func() s.Attr { return s.TextColor(pick(br.tk.Get())) })
}

type retainedBtnVariant int

const (
	btnOutline retainedBtnVariant = iota
	btnPrimary
	btnGhost
)

// smallButton 是 kit.Button(Small) 的 retained 对应件:几何与颜色
// 口径与 onevra Button 一致,悬停/按下走 s.Hover/s.Pressed 状态
// 属性,不再每帧 Hovered() 轮询重描。
func (br *pluginListBridge) smallButton(label string, variant retainedBtnVariant, onClick func()) {
	br.smallButtonState(label, variant, false, onClick)
}

// smallButtonState 的 selected 只用于筛选/三态胶囊的选中态(主色实心
// 与 btnPrimary 同外观,但语义是「当前选中」不是「主操作」)。
func (br *pluginListBridge) smallButtonState(label string, variant retainedBtnVariant, selected bool, onClick func()) {
	if selected {
		variant = btnPrimary
	}
	ui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Height(28), s.PaddingX(10), s.Gap(4), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			tk := br.tk.Get()
			switch variant {
			case btnPrimary:
				// BgSolid 明暗反转(明色近黑/暗色近白),前景用
				// BgContainer 跟着反转;TextLightSolid 恒白在深色
				// 下白字压浅底不可读(composer 发送键同口径)。
				return s.Of(
					s.Background(tk.BgSolid), s.TextColor(tk.BgContainer),
					s.Hover(s.Background(tk.BgSolidHover)),
					s.Pressed(s.Background(tk.BgSolidActive)),
				)
			case btnGhost:
				return s.Of(
					s.TextColor(tk.TextSecondary),
					s.Hover(s.Background(tk.PrimaryFillQuaternary), s.TextColor(tk.Text)),
				)
			default:
				return s.Of(
					s.Background(tk.BgLayout), s.TextColor(tk.Text),
					s.BorderWidth(style.Pad(1)), s.BorderColor(design.ControlBorder(tk)),
					s.BorderStyle(s.Solid),
					s.Hover(s.Background(tk.PrimaryFillQuaternary)),
				)
			}
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true))
	})
}

type retainedTagTone int

const (
	tagNeutral retainedTagTone = iota
	tagAccent
	tagDanger
	tagWarning
	tagSuccess
)

// tag 是 kit.Tag 的 retained 对应件(onevra Badge 几何/色口径)。
func (br *pluginListBridge) tag(label string, tone retainedTagTone) {
	ui.Row().Style(
		s.Align(s.Center), s.Gap(4), s.PaddingX(6), s.Height(20), s.Radius(4),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			tk := br.tk.Get()
			fg, bg := tk.TextSecondary, tk.PrimaryFillQuaternary
			switch tone {
			case tagDanger:
				fg, bg = tk.ErrorText, tk.ErrorBg
			case tagWarning:
				fg, bg = tk.WarningText, tk.WarningBg
			case tagSuccess:
				fg, bg = tk.SuccessText, tk.SuccessBg
			case tagAccent:
				fg, bg = tk.InfoText, tk.InfoBg
			}
			return s.Of(s.Background(bg), s.TextColor(fg))
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.SingleLine(true))
	})
}

func healthTagTone(state string) retainedTagTone {
	switch state {
	case "active":
		return tagSuccess
	case "failed":
		return tagDanger
	case "pending", "loading", "unloading":
		return tagWarning
	default:
		return tagNeutral
	}
}

// healthSection 是运行健康区:内容随快照变,整区用 DynamicOn 按
// 健康相关字段的摘要键重建(区小,重建便宜;行表才需要 For 复用)。
func (br *pluginListBridge) healthSection(u *UI) {
	ui.DynamicOn(func() string {
		snap := br.snap.Get()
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
		snap := br.snap.Peek()
		if snap == nil {
			return
		}
		ui.Column().Style(
			s.Gap(spaceSM), s.Padding(style.Pad(spaceXL, space2XL)),
			s.Radius(design.RadiusCard),
			s.Dynamic(func() s.Attr {
				tk := br.tk.Get()
				return s.Of(s.Background(tk.BgContainer),
					s.BorderWidth(style.Pad(1)), s.BorderColor(tk.BorderSecondary),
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
				br.smallButton(label, btnOutline, func() {
					if u.pluginHealthLoading {
						return
					}
					u.pluginHealthStale = true
					br.muiCtx.Invalidate()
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
					tone := tagNeutral
					if r.State == "运行中" {
						tone = tagSuccess
					} else if r.Bad {
						tone = tagDanger
					}
					br.tag(r.State, tone)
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
		snap := br.snap.Get()
		return snap != nil && len(snap.Misplaced) > 0
	}, func() {
		ui.Column().Style(
			s.Gap(spaceSM), s.Padding(style.Pad(spaceXL, space2XL)),
			s.Radius(design.RadiusCard),
			s.Dynamic(func() s.Attr {
				tk := br.tk.Get()
				return s.Of(s.Background(tk.BgContainer),
					s.BorderWidth(style.Pad(1)), s.BorderColor(tk.Warning),
					s.BorderStyle(s.Solid))
			}),
		).Children(func() {
			ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
				ui.Icon(lucide.TriangleAlert()).Style(s.Width(14), s.Height(14),
					br.fg(func(tk *theme.Tokens) s.Color { return tk.Warning }))
				ui.Text("落点诊断").Style(s.FontSize(fontBody), s.FontWeight(s.Weight(600)),
					s.SingleLine(true), br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
				ui.Text("以下插件不在五级扫描层内，重启桌面与机器人也看不到").
					Style(s.FontSize(fontCaption),
						br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
			})
			ui.For(func() []string {
				if snap := br.snap.Get(); snap != nil {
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
		ui.Text("等级").Style(s.FontSize(fontCaption), s.SingleLine(true),
			br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
		ui.For(func() []capsule {
			snap := br.snap.Get()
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
			br.smallButtonState(c.Label, btnOutline, c.Selected, func() {
				u.pluginLevelFilter = c.Filter
				br.muiCtx.Invalidate()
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
	ui.Column().Style(s.Gap(space2XL)).Children(func() {
		ui.For(func() []pluginTableItem {
			snap := br.snap.Get()
			if snap == nil {
				return nil
			}
			shown := filterPluginRows(snap.Rows, snap.Filter)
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
						Key:        "row:" + r.ID,
						Row:        &r,
						Focused:    focused,
						ShowDetail: focused || snap.TechOpen[r.ID],
						Detail:     detail,
						BotName:    snap.BotName,
						HasBot:     snap.BotID != 0,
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

// row 是一张插件卡片:从插件面板进入的行用强调淡底+描边标出。
func (br *pluginListBridge) row(u *UI, item pluginTableItem) {
	br.rowBuilds++
	r := *item.Row
	ui.Column().Style(
		s.Gap(spaceMD), s.Padding(style.Pad(spaceXL, space2XL)),
		s.Radius(design.RadiusCard),
		s.Dynamic(func() s.Attr {
			tk := br.tk.Get()
			bg, border := tk.BgContainer, tk.BorderSecondary
			if item.Focused {
				bg, border = tk.PrimaryBg, tk.PrimaryText
			}
			return s.Of(s.Background(bg),
				s.BorderWidth(style.Pad(1)), s.BorderColor(border), s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Icon(sourceIcon(r.Source)).Style(s.Width(14), s.Height(14),
				s.Dynamic(func() s.Attr {
					return s.TextColor(healthIconColor(br.tk.Get(), r))
				}))
			ui.Text(pluginDisplayName(r.ID, r.Name)).Style(s.FontSize(fontBody),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.Text }))
			ui.Text("#"+r.ID).Style(s.FontSize(fontCaption), s.SingleLine(true),
				br.fg(func(tk *theme.Tokens) s.Color { return tk.TextTertiary }))
			br.tag(r.Source.Label(), tagNeutral)
			br.tag("等级·"+r.Level.Label(), tagAccent)
			if r.Health != nil {
				br.tag(healthStateLabel(r.Health.State), healthTagTone(r.Health.State))
				if r.Health.Reloads > 0 {
					br.tag("重载 "+strconv.Itoa(r.Health.Reloads)+" 次", tagNeutral)
				}
			}
			for _, badge := range pluginRowBadges(r, item.HasBot) {
				br.tag(badge, tagDanger)
			}
			if r.Consent != nil {
				br.tag("待同意", tagWarning)
			}
			if item.Focused {
				br.tag("从插件面板进入", tagAccent)
			}
			ui.Spacer()
			if item.Detail != "" {
				label := "技术详情"
				if item.ShowDetail {
					label = "收起详情"
				}
				br.smallButton(label, btnGhost, func() {
					if u.pluginTechOpen == nil {
						u.pluginTechOpen = map[string]bool{}
					}
					u.pluginTechOpen[r.ID] = !item.ShowDetail
					br.muiCtx.Invalidate()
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
							br.tag("槽位已停用", tagDanger)
						}
						ui.Spacer()
						label := "停用插槽"
						if !slot.Enabled {
							label = "启用插槽"
						}
						br.smallButton(label, btnOutline, func() {
							u.togglePluginSlot(br.muiCtx, r, slot.Slot)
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
		label := "全局停用"
		if !r.Enabled {
			label = "全局启用"
		}
		br.smallButton(label, btnOutline, func() {
			u.togglePlugin(br.muiCtx, r)
		})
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
			br.smallButtonState(option.label, btnOutline, r.Override == option.override, func() {
				u.setPluginOverride(br.muiCtx, br.bot, r, option.override)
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
		s.Radius(design.RadiusCard),
		s.Dynamic(func() s.Attr {
			tk := br.tk.Get()
			return s.Of(s.Background(tk.BgContainer),
				s.BorderWidth(style.Pad(1)), s.BorderColor(tk.Warning), s.BorderStyle(s.Solid))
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
				br.smallButton("确认同意", btnPrimary, func() {
					u.decidePluginConsent(br.muiCtx, br.bot, rec, true)
				})
				br.smallButton("取消", btnOutline, func() {
					delete(u.pluginConsentConfirm, key)
					br.muiCtx.Invalidate()
				})
			})
		case "reject":
			ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
				note("确认拒绝?同一权限面机器人不会再重复申请。", false)
				br.smallButton("确认拒绝", btnPrimary, func() {
					u.decidePluginConsent(br.muiCtx, br.bot, rec, false)
				})
				br.smallButton("取消", btnOutline, func() {
					delete(u.pluginConsentConfirm, key)
					br.muiCtx.Invalidate()
				})
			})
		default:
			ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
				br.smallButton("同意", btnPrimary, func() {
					if u.pluginConsentConfirm == nil {
						u.pluginConsentConfirm = map[string]string{}
					}
					u.pluginConsentConfirm[key] = "approve"
					br.muiCtx.Invalidate()
				})
				br.smallButton("拒绝", btnOutline, func() {
					if u.pluginConsentConfirm == nil {
						u.pluginConsentConfirm = map[string]string{}
					}
					u.pluginConsentConfirm[key] = "reject"
					br.muiCtx.Invalidate()
				})
			})
		}
	})
}
