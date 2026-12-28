package ui

// 能力栏真保留式内容(批 E 第二轮):停靠列/覆盖侧页的壳仍在
// caps.go(mui 布局与遮罩),壳内页头/列表/明细全部走快照+For。
// 插件 panel.right 槽位经 DrawRetained 直接挂进滚动区,槽位成员
// 变化以 SlotViewIDs 为 DynamicOn 键重建槽区。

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
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/markdown"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type capsSnapshot struct {
	HeaderH    float32
	Detail     string
	HasSlot    bool
	SlotIDs    string
	HasBot     bool
	CommitLine string
	Tab        int
	CountText  string
	Hint       string
	Note       string
	Items      []capItem
	DetailView *capsDetailSnap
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
	muiCtx    *mui.Context
	rowBuilds int
}

func (u *UI) capsBridge() *capsBridge {
	if u.capsRetained == nil {
		u.capsRetained = &capsBridge{Bridge: rkit.NewBridge[capsSnapshot]()}
	}
	return u.capsRetained
}

// capsContentView 在停靠列/侧页壳内每帧调用:排空插件 toast、
// 折算快照推桥、挂 retained 子树。
func (u *UI) capsContentView(c *mui.Context, tk *theme.Tokens, headerH float32) {
	br := u.capsBridge()
	br.muiCtx = c
	if u.Plugins != nil {
		u.Plugins.DrainToasts(c, plugin.SlotPanelRight)
	}
	br.Push(u.capsSnapshotOf(headerH), tk)
	mui.Custom(c, "caps-retained", func() {
		br.Builds++
		br.view(u)
	}).Grow(1).Basis(0).MinWidth(0).MinHeight(0)
}

func (u *UI) capsSnapshotOf(headerH float32) *capsSnapshot {
	snap := &capsSnapshot{HeaderH: headerH, Detail: u.capsDetail, Tab: u.capsTab}
	if u.hasPluginSlot(plugin.SlotPanelRight) {
		snap.HasSlot = true
		snap.SlotIDs = u.Plugins.SlotViewIDs(plugin.SlotPanelRight)
	}
	bot := u.botForSession(u.App.Current())
	if u.capsDetail != "" {
		snap.DetailView = u.capsDetailSnapshotOf(bot, u.capsDetail)
		return snap
	}
	if bot == nil {
		return snap
	}
	snap.HasBot = true
	// Caps 为 nil 表示 agent 还没报告(未启动,或对端不是 ada):显示「—」
	// 而不是 0,不然看起来像是「装配了 0 个工具」。
	tools, plugins := -1, -1
	if bot.Caps != nil {
		tools, plugins = len(bot.Caps.Tools), len(bot.Caps.Plugins)
	}
	skills := u.App.SkillsForBot(bot)
	tabs := []capsTabSpec{
		{
			label: "工具", count: tools, unit: "个工具", items: toolCapItems(bot),
			hint:  "agent 在 RPC hello 里报告的工具;机器人没启动时显示「—」",
			empty: "这个机器人还没有工具。",
		},
		{
			label: "技能", count: len(skills), unit: "个技能", items: skillItems(skills),
			hint:  "扫描工作区的 skills/、.ada/skills,以及组家目录与机器人家目录的 skills/;每个含 SKILL.md 的目录算一个",
			empty: "没有技能:工作区没有 skills/ 目录,或下面没有 SKILL.md。",
		},
		{
			label: "插件", count: plugins, unit: "个运行插件", items: pluginCapItems(bot),
			hint:  "agent 进程装配的插件(fiber);机器人没启动时显示「—」",
			empty: "这个机器人没有装配插件。",
		},
	}
	if u.capsTab < 0 || u.capsTab >= len(tabs) {
		u.capsTab = 0
		snap.Tab = 0
	}
	tab := tabs[u.capsTab]
	snap.CommitLine = runtimeCommitLine(bot.Caps, app.Commit)
	snap.Hint = tab.hint
	items := filterCapItems(tab.items, u.capsQuery)
	searching := strings.TrimSpace(u.capsQuery) != ""
	count := capsCountText(tab.count)
	if searching && tab.count >= 0 {
		count = strconv.Itoa(len(items)) + " / " + strconv.Itoa(tab.count)
	}
	if tab.count >= 0 {
		unit := tab.unit
		if unit == "" {
			unit = "个"
		}
		count += " " + unit
	}
	snap.CountText = count
	switch {
	case tab.count < 0:
		// 没报告就是未知:说明为什么未知,而不是假装 0。
		snap.Note = "机器人没报告能力:它没启动,或者对端不是 ada。"
	case searching && len(items) == 0:
		snap.Note = "没有匹配的能力。试试更短的名称、用途关键词，或清空搜索查看全部。"
	case len(items) == 0:
		snap.Note = tab.empty
	default:
		snap.Items = items
	}
	return snap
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
		addRow("插件 ID", detail.ID)
		addRow("版本", detail.Version)
		addRow("类型", detail.Kind)
		addRow("发布者", detail.Publisher)
		addRow("信任等级", detail.Trust)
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
	tk := br.Tk
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Height(s.Fill),
	).Children(func() {
		br.header(u)
		rkit.Divider(tk)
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

// header 是抽屉顶部:标题与能力动作,最后是关闭按钮。桌面不提供
// 手动新建技能:技能只由机器人/AGENT 经工具创建。
func (br *capsBridge) header(u *UI) {
	tk := br.Tk
	ui.Row().Style(
		s.NoShrink(true), s.Align(s.Center), s.Gap(spaceMD),
		s.Padding(style.Pad(spaceMD, spaceLG, spaceMD, space10)),
		s.Dynamic(func() s.Attr {
			h := float32(38)
			if snap := br.Snap.Get(); snap != nil && snap.HeaderH > 0 {
				h = snap.HeaderH
			}
			return s.Height(h)
		}),
	).Children(func() {
		ui.Icon(lucide.Boxes()).Style(s.Width(14), s.Height(14), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		ui.Text("能力").Style(s.FontSize(12), s.FontWeight(s.Weight(600)),
			s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		ui.Spacer()
		rkit.IconButton(tk, lucide.RefreshCw(), "重新扫描技能", false, func() {
			u.App.InvalidateSkills()
			br.muiCtx.Invalidate()
		})
		rkit.IconButton(tk, lucide.ShieldCheck(), "技能自检", false, func() {
			u.openSkillAuditDialog()
			br.muiCtx.Invalidate()
		})
		rkit.IconButton(tk, lucide.X(), "收起能力栏", false, func() {
			u.capsOpen = false
			u.capsDetail = ""
			u.capsQuery = ""
			br.muiCtx.Invalidate()
		})
	})
}

// list 是能力列表本体;整条抽屉共用一个滚动区域,长列表也不会把
// 下面类目顶到看不见。搜索草稿挂载期信号写回宿主字段重筛。
func (br *capsBridge) list(u *UI) {
	tk := br.Tk
	query := ui.NewSignal(u.capsQuery)
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(
			s.Gap(space2XL), s.Width(s.Fill),
			s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL)),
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
				ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill)).Children(func() {
					ui.Show(func() bool {
						snap := br.Snap.Get()
						return snap != nil && snap.CommitLine != ""
					}, func() {
						ui.Text(func() string {
							if snap := br.Snap.Get(); snap != nil {
								return snap.CommitLine
							}
							return ""
						}).Style(s.FontSize(fontCaption), s.LineHeight(1.45),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
					})
					rkit.PageTabs(tk, "能力分类", func() []rkit.TabItem {
						tab := 0
						if snap := br.Snap.Get(); snap != nil {
							tab = snap.Tab
						}
						return []rkit.TabItem{
							{Value: "0", Label: "工具", Icon: lucide.Wrench(), Selected: tab == 0},
							{Value: "1", Label: "技能", Icon: lucide.Sparkles(), Selected: tab == 1},
							{Value: "2", Label: "插件", Icon: lucide.Puzzle(), Selected: tab == 2},
						}
					}, func(v string) {
						u.capsTab, _ = strconv.Atoi(v)
						br.muiCtx.Invalidate()
					})
					// 85 个工具 / 53 个组件时只靠滚动查找成本太高;搜索
					// 常显在页签下方,即时过滤当前类目。
					rkit.SearchInput(tk, query, "搜索能力", "搜索名称、用途或标识符", func() {
						u.capsQuery = query.Peek()
						br.muiCtx.Invalidate()
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
						ui.Text(func() string {
							if snap := br.Snap.Get(); snap != nil {
								return snap.CountText
							}
							return ""
						}).Style(s.FontSize(fontCaption), s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
						ui.DynamicOn(func() string {
							if snap := br.Snap.Get(); snap != nil {
								return snap.Hint
							}
							return ""
						}, func(hint string) {
							rkit.HintTip(tk, hint)
						})
					})
					ui.Show(func() bool {
						snap := br.Snap.Get()
						return snap != nil && snap.Note != ""
					}, func() {
						ui.Text(func() string {
							if snap := br.Snap.Get(); snap != nil {
								return snap.Note
							}
							return ""
						}).Style(s.FontSize(fontCaption), s.LineHeight(1.45),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
					})
					ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
						s.Padding(style.Pad(0, spaceXS, spaceMD, 0))).Children(func() {
						ui.For(func() []capItem {
							if snap := br.Snap.Get(); snap != nil {
								return snap.Items
							}
							return nil
						}, func(it capItem) string {
							return it.DetailKey + "\x00" + it.Name
						}, func(it capItem) {
							br.itemRow(u, it)
						})
					})
				})
			})
		})
	})
}

// itemRow 画一条能力:名字、说明与查看明细/锁定动作。
func (br *capsBridge) itemRow(u *UI, it capItem) {
	br.rowBuilds++
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(it.Name).Style(s.FontSize(fontLabel), s.FontWeight(s.Weight(500)),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if it.Desc != "" {
				ui.Text(it.Desc).Style(s.FontSize(fontLabel), s.LineHeight(1.45),
					s.MaxLines(2),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			}
		})
		if it.SkillID != "" && it.HasMeta {
			icon, label := lucide.LockOpen(), "锁定后自检不会自动合并或归档"
			if it.Locked {
				icon, label = lucide.Lock(), "已锁定,点按解锁"
			}
			rkit.IconButton(tk, icon, label, false, func() {
				bot := u.botForSession(u.App.Current())
				if err := u.App.SetSkillLocked(bot, it.SkillScope, it.SkillID, !it.Locked); err != nil {
					feedback.ShowToast(br.muiCtx, feedback.ToastProps{
						Title: "锁定技能失败", Description: err.Error(), Type: feedback.ToastError})
				}
				br.muiCtx.Invalidate()
			})
		}
		if it.DetailKey != "" {
			rkit.IconButton(tk, lucide.ChevronRight(), "查看 "+it.Name+" 明细", false, func() {
				u.capsDetail = it.DetailKey
				br.muiCtx.Invalidate()
			})
		}
	})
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
				br.muiCtx.Invalidate()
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
							s.Background(t.PrimaryFillQuaternary))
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
				br.muiCtx.Invalidate()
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
			markdownRetained(tk, doc.Body, markdown.MarkdownProps{
				Variant: markdown.Chat, FontSize: 12})
		}
	})
}
