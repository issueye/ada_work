package ui

// 任务列表(任务三段式批1,设计稿 design-taskmodal):
// 侧栏「任务收件箱」升级为「任务」整页——跨机器人任务
// (子代理派发,同一子会话跨轮合并)与待拍板条目按
// 运行中/今天/昨天/更早分组,筛选 chips 全部/运行中/
// 已完成/失败/已中断/待拍板;侧栏徽标报运行中计数。里程碑与
// 通知控制仍在原收件箱弹窗,页头入口进入,不丢功能。
// 点击任务行开任务弹窗(批2,openTaskRow 单一入口)。
// 去 AI 味:中性灰阶、单一靛蓝、圆角≤6、零阴影、
// 字号≥12、状态带文字、键盘可达。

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

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// 任务筛选口径(chips 顺序与设计稿一致)。
const (
	taskFilterAll = iota
	taskFilterRunning
	taskFilterDone
	taskFilterFailed
	// taskFilterInterrupted 单列超时/中断:用户主动停止
	// 或超时不是失败,旧版并入「失败」筛选与计数,与行内
	// 「已中断/已超时」标签矛盾(UED 批5,M11)。
	taskFilterInterrupted
	taskFilterDecision
)

var taskFilterLabels = []string{"全部", "运行中", "已完成", "失败", "已中断", "待拍板"}

// taskRow 是一条跨机器人任务的列表投影:子代理派发或
// 待拍板条目。坐标供点击回调回查,不持指针。
type taskRow struct {
	Key         string
	Decision    bool // 待拍板条目(收件箱 decision)
	Filter      int  // 归属筛选(全部之外)
	StatusLabel string
	Tone        int // 0 灰/1 靛蓝运行/2 红失败/3 琥珀待拍板排队
	Title       string
	Sub         string
	TimeLabel   string
	At          time.Time
	Active      bool
	BotName     string
	SessionID   int
	TurnID      int
	CallID      string
	EntryID     int // 待拍板条目 id
}

// Equal 是 ui.For 的行复用判定:只认身份不认内容。运行中
// 行的副行每秒带新用时,若按整行等值判定,For 每 tick
// 销毁重建整行元素——按下与抬起之间元素被替换,点击丢失
// (运行中任务要点很多次才弹窗),焦点/hover 同样被打断。
// 内容更新走 rowView 内读快照的反应式 Text/Dynamic,不靠
// 重建行。
func (r taskRow) Equal(other taskRow) bool { return r.Key == other.Key }

// taskGroup 是列表一节(运行中/今天/昨天/更早)。
type taskGroup struct {
	Title string
	Rows  []taskRow
}

// Equal 同 taskRow:节只认标题身份,节内行变化不重建整节
// (否则运行中节每秒整节销毁,行复用无从谈起)。
func (g taskGroup) Equal(other taskGroup) bool { return g.Title == other.Title }

// collectTaskRows 折算全部机器人任务:遍历全部会话的
// subagent 工具卡(同一子会话跨轮/跨会话合并,最新卡
// 为准),再并入收件箱待拍板条目。now 折算用时与日期
// 分组。排序:运行中在前(最近派发在前),其余按时刻
// 倒序。
func (u *UI) collectTaskRows(now time.Time) []taskRow {
	type merged struct {
		view  SubagentView
		msgAt time.Time
		botID int
	}
	byKey := map[string]*merged{}
	var order []string
	for _, sess := range u.App.Sessions {
		if sess == nil {
			continue
		}
		for _, msg := range sess.Messages {
			for _, v := range subagentViewsOfMessage(sess.ID, msg, now) {
				m, seen := byKey[v.Key]
				if !seen {
					m = &merged{}
					byKey[v.Key] = m
					order = append(order, v.Key)
				}
				m.view = v
				m.msgAt = msg.At
				m.botID = sess.BotID
				m.view.ParentRunning = sess.Running()
			}
		}
	}
	var rows []taskRow
	for _, key := range order {
		m := byKey[key]
		v := m.view
		at := v.EndedAt
		if v.Active() || at.IsZero() {
			at = v.StartedAt
		}
		if at.IsZero() {
			at = m.msgAt
		}
		row := taskRow{
			Key: "sub:" + v.Key, StatusLabel: v.StatusLabel(),
			Tone: v.Tone(), Title: v.Title(), At: at,
			Active: v.Active(), SessionID: v.SessionID,
			TurnID: v.TurnID, CallID: v.CallID,
		}
		switch v.Status {
		case SubagentQueued, SubagentRunning:
			row.Filter = taskFilterRunning
		case SubagentDone:
			row.Filter = taskFilterDone
		case SubagentTimeout, SubagentStopped:
			row.Filter = taskFilterInterrupted
		default:
			row.Filter = taskFilterFailed
		}
		if bot := u.App.BotByID(m.botID); bot != nil {
			row.BotName = bot.Name
		}
		row.Sub = taskRowSub(v, row.BotName)
		row.TimeLabel = taskTimeLabel(at, now)
		rows = append(rows, row)
	}
	for _, e := range u.App.Inbox {
		if e == nil || e.Kind != app.InboxDecision {
			continue
		}
		row := taskRow{
			Key: fmt.Sprintf("decision:%d", e.ID), Decision: true,
			Filter: taskFilterDecision, StatusLabel: "待拍板",
			Tone: 3, Title: strings.TrimSpace(e.Title),
			At: e.At, SessionID: e.SessionID, TurnID: e.Turn,
			CallID: e.ToolID, EntryID: e.ID,
		}
		if row.Title == "" {
			row.Title = "待拍板事项"
		}
		if bot := u.App.BotByID(e.BotID); bot != nil {
			row.BotName = bot.Name
		}
		parts := []string{}
		if row.BotName != "" {
			parts = append(parts, row.BotName)
		}
		if d := strings.TrimSpace(e.Detail); d != "" {
			parts = append(parts, app.Clip(firstLineOf(d), 60))
		}
		row.Sub = strings.Join(parts, " · ")
		row.TimeLabel = taskTimeLabel(e.At, now)
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Active != rows[j].Active {
			return rows[i].Active
		}
		return rows[i].At.After(rows[j].At)
	})
	return rows
}

// taskRowSub 折算行第二行:运行中报机器人·已用时·当前
// 活动,已结束报工具/失败/产出/用时(有数据才报,不编造)。
func taskRowSub(v SubagentView, botName string) string {
	var parts []string
	if v.Active() {
		if botName != "" {
			parts = append(parts, botName)
		}
		if v.Elapsed > 0 {
			parts = append(parts, "已用时 "+formatElapsed(v.Elapsed))
		}
		if v.Activity != "" {
			parts = append(parts, v.Activity)
		}
		return strings.Join(parts, " · ")
	}
	if m := v.MetricsShort(); m != "" {
		parts = append(parts, m)
	}
	if v.Error != "" {
		parts = append(parts, app.Clip(firstLineOf(v.Error), 60))
	} else if v.ConclusionFirst != "" {
		parts = append(parts, app.Clip(v.ConclusionFirst, 60))
	}
	if botName != "" {
		parts = append(parts, botName)
	}
	return strings.Join(parts, " · ")
}

// taskTimeLabel 折算行右时刻:今天 HH:MM、昨天 HH:MM、
// 更早 MM-DD HH:MM;无时刻明示 —。
func taskTimeLabel(at, now time.Time) string {
	if at.IsZero() {
		return "—"
	}
	loc := now.Local().Location()
	local, today := at.In(loc), now.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	nowDay := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
	switch {
	case day.Equal(nowDay):
		if now.Sub(at) < time.Minute && !at.After(now) {
			return "刚刚"
		}
		return local.Format("15:04")
	case day.Equal(nowDay.AddDate(0, 0, -1)):
		return "昨天 " + local.Format("15:04")
	default:
		return local.Format("01-02 15:04")
	}
}

// groupTaskRows 按筛选与日期分组:运行中恒在首节(不按
// 日期拆),其余今天/昨天/更早;空节不出。
func groupTaskRows(rows []taskRow, filter int, now time.Time) []taskGroup {
	buckets := map[string][]taskRow{}
	var order []string
	add := func(title string, row taskRow) {
		if _, seen := buckets[title]; !seen {
			order = append(order, title)
		}
		buckets[title] = append(buckets[title], row)
	}
	loc := now.Local().Location()
	today := now.In(loc)
	nowDay := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
	for _, row := range rows {
		if filter != taskFilterAll && row.Filter != filter {
			continue
		}
		if row.Active {
			add("运行中", row)
			continue
		}
		local := row.At.In(loc)
		day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
		switch {
		case !day.Before(nowDay):
			add("今天", row)
		case day.Equal(nowDay.AddDate(0, 0, -1)):
			add("昨天", row)
		default:
			add("更早", row)
		}
	}
	// 节序固定:运行中/今天/昨天/更早(不按首次出现)。
	var groups []taskGroup
	for _, title := range []string{"运行中", "今天", "昨天", "更早"} {
		if rs := buckets[title]; len(rs) > 0 {
			groups = append(groups, taskGroup{Title: title, Rows: rs})
		}
	}
	return groups
}

// taskRunningCount 是侧栏「任务」徽标口径:排队+运行中
// 的子代理任务数(跨机器人)。与 collectTaskRows 同合并
// 口径(跨会话按 Key 合并、最新卡定状态),但只数不建行:
// 不拼行文案、不排序、不查机器人名;卡解码走按卡缓存
// (批1),每帧只剩指针遍历与状态判定。
func (u *UI) taskRunningCount(now time.Time) int {
	if u.taskCountScratch == nil {
		u.taskCountScratch = map[string]bool{}
	}
	latest := u.taskCountScratch
	clear(latest)
	for _, sess := range u.App.Sessions {
		if sess == nil {
			continue
		}
		for _, msg := range sess.Messages {
			if msg == nil {
				continue
			}
			for _, call := range msg.Tools {
				if call == nil ||
					!strings.EqualFold(call.Name, "subagent") {
					continue
				}
				dec := decodeSubagentCard(call)
				status := subagentStatusOfDec(msg, call, dec)
				latest[subagentKeyOf(dec, msg.ID, call.ID)] =
					status == SubagentQueued ||
						status == SubagentRunning
			}
		}
	}
	n := 0
	for _, active := range latest {
		if active {
			n++
		}
	}
	return n
}

// openTaskPage 打开任务整页(侧栏入口):清其它整页,
// 打开即标记收件箱已读(原收件箱入口口径)。进入前记下
// 当前会话作返回目标;已在任务页时重复点入口不覆盖来源。
func (u *UI) openTaskPage() {
	u.noteReturnSessionSource()
	u.closeHostPages()
	u.taskPage = true
	u.userMenu = false
	u.App.MarkInboxRead()
}

// OpenTaskPage 是托盘等宿主入口的导出包装:打开任务整页。
func (u *UI) OpenTaskPage() {
	if u == nil || u.App == nil {
		return
	}
	u.openTaskPage()
}

// TrayTaskCounts 是托盘状态摘要的轻量计数:运行中子代理
// (与侧栏徽标同口径,只数不建行)+收件箱待拍板条数。
// 调用方负责节流(打开快照+1 秒刷新),禁止每帧调用。
func (u *UI) TrayTaskCounts(now time.Time) (running, decision int) {
	if u == nil || u.App == nil {
		return 0, 0
	}
	running = u.taskRunningCount(now)
	for _, e := range u.App.Inbox {
		if e != nil && e.Kind == app.InboxDecision {
			decision++
		}
	}
	return running, decision
}

// openTaskRow 是任务行点击的单一入口(批2 起开任务
// 弹窗;待拍板无子代理坐标时开同一弹窗的待拍板形态)。
func (u *UI) openTaskRow(row taskRow) {
	if row.Decision && row.CallID == "" {
		u.openTaskDecision(row.EntryID)
		return
	}
	u.openTaskModal(row.SessionID, row.TurnID, row.CallID)
}

// —— 整页 retained ——

type taskPageSnapshot struct {
	Filter  int
	Groups  []taskGroup
	Counts  []int // 各筛选计数(下标同 taskFilterLabels)
	Unread  int
	Running int
	// Flat 是节头+任务行扁平表(批5 ui.List 虚拟化):只挂载
	// 视口行,旧口径全量任务行进 For 建节点无上限。
	Flat []taskFlatItem
	// RowsByKey 供行绑定 O(1) 回查最新行(旧口径每绑定扫全表)。
	RowsByKey map[string]taskRow
}

// taskFlatItem 是扁平表一项:节头或任务行。
type taskFlatItem struct {
	Key    string
	Header bool
	Title  string // 节头标题
	Count  int    // 节头行数
	Row    taskRow
}

// Equal 只认身份:内容更新走行绑定读快照,不重建行(同 taskRow)。
func (it taskFlatItem) Equal(other taskFlatItem) bool { return it.Key == other.Key }

type taskPageBridge struct {
	*rkit.Bridge[taskPageSnapshot]
	hostCtx *hostui.Context
	list    *ui.ListElement[taskFlatItem, string]
	// rowBuilds 统计行元素构建次数(虚拟化守卫:长列表首帧
	// 只应建视口行)。
	rowBuilds int
}

func (u *UI) taskPageBridge() *taskPageBridge {
	if u.taskPageRetained == nil {
		u.taskPageRetained = &taskPageBridge{Bridge: rkit.NewBridge[taskPageSnapshot]()}
	}
	return u.taskPageRetained
}

func (br *taskPageBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

// taskPageView 是任务整页帧入口:折算快照推桥;有运行中
// 任务时排 1 秒定时帧拾取用时/活动。
func (u *UI) taskPageView(c *hostui.Context, tk *theme.Tokens) {
	br := u.taskPageBridge()
	br.hostCtx = c
	now := c.Now()
	rows := u.collectTaskRows(now)
	snap := &taskPageSnapshot{
		Filter: u.taskFilter, Unread: u.App.InboxUnread(),
		Groups: groupTaskRows(rows, u.taskFilter, now),
		Counts: make([]int, len(taskFilterLabels)),
	}
	for _, row := range rows {
		snap.Counts[taskFilterAll]++
		snap.Counts[row.Filter]++
		if row.Active {
			snap.Running++
		}
	}
	for _, g := range snap.Groups {
		snap.Flat = append(snap.Flat, taskFlatItem{
			Key: "header:" + g.Title, Header: true,
			Title: g.Title, Count: len(g.Rows),
		})
		for _, row := range g.Rows {
			snap.Flat = append(snap.Flat, taskFlatItem{Key: row.Key, Row: row})
			if snap.RowsByKey == nil {
				snap.RowsByKey = map[string]taskRow{}
			}
			snap.RowsByKey[row.Key] = row
		}
	}
	if snap.Running > 0 {
		c.MarkSpinnerActive()
		u.wantLiveTick(c)
	}
	br.Push(snap, tk)
}

func (br *taskPageBridge) view(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0),
		s.Width(s.Fill), s.Height(s.Fill),
		s.Dynamic(func() s.Attr {
			return s.Background(tk.Get().BgContainer)
		})).Children(func() {
		// 页头+筛选固定在列表上方(批5):旧口径整页一滚,
		// 长任务列表滚下去筛选够不着;现只列表区滚动。
		ui.Column().Style(
			s.Padding(style.Pad(space2XL, space3XL, spaceLG, space3XL)),
			s.Gap(spaceLG), s.Width(s.Fill), s.Justify(s.Start),
			s.NoShrink(true),
		).Children(func() {
			br.header(u)
			br.filters(u)
		})
		br.groups(u)
	})
}

func (br *taskPageBridge) header(u *UI) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceLG), s.Align(s.Start), s.Wrap(true),
		s.Width(s.Fill)).Children(func() {
		// 返回会话:回进入任务页前的会话(Esc 同路);窄窗
		// header 换行时按钮仍在首行左侧可达,不被标题挤掉。
		returnSessionButton(tk, func() {
			u.backToReturnSession()
			br.inv()
		})
		ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0),
			s.Justify(s.Start)).Children(func() {
			ui.Text("任务").Style(s.FontSize(17),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text("全部机器人的任务与子代理执行记录，点击查看大步骤与全量过程").
				Style(s.FontSize(13), s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
		})
		// 里程碑/通知控制入口(原任务收件箱弹窗):未读
		// 计数在此明示,不因徽标改运行中计数而丢提示。
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			return strconv.Itoa(v.Unread)
		}, func(string) {
			label := "通知与里程碑"
			if v := br.Snap.Peek(); v != nil && v.Unread > 0 {
				label += "（未读 " + strconv.Itoa(v.Unread) + "）"
			}
			rkit.Button(tk, label, rkit.BtnOutline, func() {
				u.inboxUp = true
				u.App.MarkInboxRead()
				br.inv()
			})
		})
	})
}

// filters 是筛选 chips:选中实心、计数恒显(含 0)。
// 语义 radiogroup/radio+AccessSelected/Checked 绑定快照,
// 计数进无障碍名——旧版选中只靠实心底,读屏听不出当前
// 筛选(UED 批5,M11)。
func (br *taskPageBridge) filters(u *UI) {
	tk := br.Tk
	ui.Row().Label("任务筛选").Role(ui.RoleRadioGroup).
		FocusGroup(ui.Horizontal).Style(s.Gap(spaceMD), s.Align(s.Center),
		s.Wrap(true), s.Width(s.Fill)).Children(func() {
		for filter, label := range taskFilterLabels {
			filter := filter
			selected := func() bool {
				v := br.Snap.Get()
				return v != nil && v.Filter == filter
			}
			rkit.FocusRing(ui.ButtonBase().
				Label(func() string {
					n := 0
					if v := br.Snap.Get(); v != nil && filter < len(v.Counts) {
						n = v.Counts[filter]
					}
					return "任务筛选·" + label + "·" + strconv.Itoa(n) + " 条"
				}).Role(ui.RoleRadio).
				AccessSelected(selected).Checked(selected).
				OnClick(func() {
					u.taskFilter = filter
					br.inv()
				})).Style(
				s.MinHeight(28), s.PaddingX(spaceXL), s.Radius(6),
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Justify(s.Center), s.Gap(spaceSM),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					v := br.Snap.Get()
					if v != nil && v.Filter == filter {
						return s.Of(s.Background(t.Text),
							s.TextColor(t.BgContainer),
							s.BorderWidth(style.Pad(1)),
							s.BorderColor(t.Text), s.BorderStyle(s.Solid))
					}
					return s.Of(s.TextColor(t.TextSecondary),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.BorderSecondary),
						s.BorderStyle(s.Solid),
						s.Hover(s.Background(design.HoverSurface(t))))
				})).Children(func() {
				ui.Text(label).Style(s.FontSize(13), s.SingleLine(true))
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil &&
						filter < len(v.Counts) {
						return strconv.Itoa(v.Counts[filter])
					}
					return "0"
				}).Style(s.FontSize(fontCaption), s.SingleLine(true))
			})
		}
	})
}

func (br *taskPageBridge) groups(u *UI) {
	tk := br.Tk
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && len(v.Groups) == 0
	}, func() {
		ui.Text(func() string {
			v := br.Snap.Get()
			if v != nil && v.Filter != taskFilterAll {
				return "没有" + taskFilterLabels[v.Filter] +
					"的任务。切换筛选或在对话里派发新任务。"
			}
			return "暂无任务。在对话里派发子代理后，执行记录会出现在这里。"
		}).Style(s.FontSize(13), s.LineHeight(1.5),
			s.Padding(style.Pad(0, space3XL, space3XL, space3XL)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
	})
	// ui.List 虚拟化(批5):节头粘性置顶(Header),任务行只
	// 挂载视口±overscan;行高估算 52 与行 MinHeight 一致。
	list := ui.List(func() []taskFlatItem {
		if v := br.Snap.Get(); v != nil {
			return v.Flat
		}
		return nil
	}, func(it taskFlatItem) string { return it.Key },
		func(it taskFlatItem, _ ui.ListRow) {
			if it.Header {
				br.groupHeader(u, it)
				return
			}
			br.rowBuilds++
			br.rowView(u, it.Row)
		})
	list.Header(func(it taskFlatItem) bool { return it.Header })
	list.EstimatedRowHeight(52).Overscan(4)
	// 不设 RowLabel:任务行内已带无障碍标签,重复设会双份读出。
	list.RowStyle(s.Padding(style.Pad(0, space3XL, 0, space3XL)))
	list.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	br.list = list
}

// groupHeader 是粘性节头:标题+行数,底色不透明防行透出。
func (br *taskPageBridge) groupHeader(u *UI, it taskFlatItem) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			return s.Background(tk.Get().BgContainer)
		})).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill),
			s.Padding(style.Pad(spaceXL, spaceSM, spaceMD, spaceSM)),
		).Children(func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					for _, gg := range v.Groups {
						if gg.Title == it.Title {
							return gg.Title
						}
					}
				}
				return it.Title
			}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					for _, gg := range v.Groups {
						if gg.Title == it.Title {
							return strconv.Itoa(len(gg.Rows))
						}
					}
				}
				return "0"
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		rkit.Divider(tk)
	})
}

// rowView 是一条任务行:状态图标框+标题/副行+右侧状态
// 文字与时刻,整行可点开任务弹窗。
func (br *taskPageBridge) rowView(u *UI, r taskRow) {
	tk := br.Tk
	key := r.Key
	rowOf := func() (taskRow, bool) {
		if v := br.Snap.Get(); v != nil {
			row, ok := v.RowsByKey[key]
			return row, ok
		}
		return taskRow{}, false
	}
	rkit.FocusRing(ui.ButtonBase().
		Label(func() string {
			if row, ok := rowOf(); ok {
				return "任务·" + row.Title + "·" + row.StatusLabel
			}
			return "任务"
		}).
		OnClick(func() {
			if row, ok := rowOf(); ok {
				u.openTaskRow(row)
			}
			br.inv()
		})).Style(
		s.Width(s.Fill), s.MinHeight(52),
		s.Padding(style.Pad(spaceLG, spaceMD)),
		s.Gap(spaceXL), s.Direction(s.Horizontal),
		s.Align(s.Start), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 1, 0)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid),
				s.Hover(s.Background(design.HoverSurface(t))))
		})).Children(func() {
		ui.Box().Style(s.Width(28), s.Height(28), s.Radius(6),
			s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				// 行复用后捕获的 r 是旧快照:色调读最新行,
				// 状态变化(运行→完成/失败)原地更新不重建。
				tone := r.Tone
				if row, ok := rowOf(); ok {
					tone = row.Tone
				}
				return s.Of(s.Background(t.BgContainerSecondary),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.TextColor(taskToneColor(t, tone)))
			})).Children(func() {
			ui.DynamicOn(func() string {
				if row, ok := rowOf(); ok {
					return row.StatusLabel
				}
				return ""
			}, func(string) {
				row, _ := rowOf()
				icon := lucide.Check()
				switch {
				case row.Decision:
					icon = lucide.CircleHelp()
				case row.Active:
					icon = lucide.LoaderCircle()
				case row.Filter == taskFilterFailed:
					icon = lucide.TriangleAlert()
				}
				ui.Icon(icon).Style(s.Width(14), s.Height(14),
					s.NoShrink(true))
			})
		})
		ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0),
			s.Justify(s.Start)).Children(func() {
			titleEl := ui.Text(func() string {
				if row, ok := rowOf(); ok {
					return row.Title
				}
				return ""
			}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if r.Title != "" {
				// 同名任务截断后靠 tooltip 区分全文。
				titleEl.Tooltip(r.Title)
			}
			ui.Text(func() string {
				if row, ok := rowOf(); ok {
					return row.Sub
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		ui.Column().Style(s.Gap(spaceXS), s.NoShrink(true),
			s.Align(s.End), s.Justify(s.Start)).Children(func() {
			ui.Text(func() string {
				if row, ok := rowOf(); ok {
					return row.StatusLabel
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					tone := r.Tone
					if row, ok := rowOf(); ok {
						tone = row.Tone
					}
					return s.TextColor(taskToneColor(tk.Get(), tone))
				}))
			ui.Text(func() string {
				if row, ok := rowOf(); ok {
					return row.TimeLabel
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
	})
}

// taskToneColor 是任务状态文字色:运行靛蓝、失败红、
// 待拍板/排队琥珀、完成绿(状态恒带文字,不只靠色)。
func taskToneColor(t *theme.Tokens, tone int) s.Color {
	switch tone {
	case 1:
		return t.PrimaryText
	case 2:
		return t.ErrorText
	case 3:
		return t.WarningText
	}
	return t.SuccessText
}
