package main

import (
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"time"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// 自绘托盘面板与 Linux 原生菜单使用的行数据。布局按
// 2026-12-31 设计稿:页头状态、主操作、任务/队列入口、
// 新建双模式、最近对话两行式、页脚三列。
const (
	trayPanelWidth     float32 = 320
	panelRowHeight     float32 = 34
	panelSessionH      float32 = 46
	panelDualH         float32 = 36
	panelFooterH       float32 = 36
	panelHintH         float32 = 20
	panelPad           float32 = 8
	panelHeaderH       float32 = 52
	panelSectionH      float32 = 28
	panelRuleH         float32 = 9
	trayRecentSessions         = 5
)

// trayPanelEntry 是一行(或并排组里的一枚按钮)。Group 非空
// 的相邻条目在面板里并排渲染(新建双模式/页脚三列),
// Linux 原生菜单里拆成独立行,顺序与 ID 不变。
type trayPanelEntry struct {
	ID    string
	Label string // 面板文案;Linux 无 NativeLabel 时也用它
	// NativeLabel 是 Linux 单行降级文案(带后缀区分同名项)。
	NativeLabel string
	Sub         string // 两行式第二行(最近对话元信息)
	Hint        string // 右侧文案(计数/时间/Enter)
	Icon        *ui.SVG
	Checked     bool
	Radio       bool
	Running     bool // 最近对话运行中(右侧状态点)
	Unread      int
	Disabled    bool
	Sep         bool
	Section     bool // 段标题;带 Act 时右侧出「全部 ›」
	Group       string
	Primary     bool // 并排组里的实心主按钮(机器人模式)
	Warn        bool // 琥珀明示(待拍板/审批)
	Act         func()
}

// trayCounts 是托盘状态摘要计数快照。打开时取一次、打开
// 期间 1 秒刷新;禁止每帧全量收集(卡顿批1 教训)。
type trayCounts struct {
	Running, Decision, Queue, Approvals int
	ApprovalLeft                        int // 剩余秒,-1 无倒计时/无审批
}

func (a *trayApp) trayCountsNow() trayCounts {
	if !a.panelCountsAt.IsZero() && time.Since(a.panelCountsAt) < time.Second {
		return a.panelCounts
	}
	c := trayCounts{ApprovalLeft: -1}
	if a.state != nil {
		if a.view != nil {
			c.Running, c.Decision = a.view.TrayTaskCounts(time.Now())
		} else {
			for _, e := range a.state.Inbox {
				if e != nil && e.Kind == app.InboxDecision {
					c.Decision++
				}
			}
		}
		// 队列全机器人汇总(与任务跨机器人口径一致):
		// pending 待消费 + dead 待处理,增量计数 O(机器人)。
		for _, b := range a.state.Bots {
			if b == nil {
				continue
			}
			st := a.state.MailboxStats(b.ID)
			c.Queue += st.Pending + st.Dead
		}
		c.Approvals = len(a.state.Approvals)
		if c.Approvals > 0 {
			c.ApprovalLeft = approvalLeftSeconds(a.state.Approvals[0], time.Now())
		}
	}
	a.panelCounts, a.panelCountsAt = c, time.Now()
	return c
}

// approvalLeftSeconds 折算审批剩余秒(向上取整,下限 0);
// 无超时返回 -1。与 ui.approvalRemaining 同口径。
func approvalLeftSeconds(ap app.Approval, now time.Time) int {
	if ap.Timeout <= 0 {
		return -1
	}
	if ap.ArrivedAt.IsZero() {
		return int(ap.Timeout.Round(time.Second) / time.Second)
	}
	left := ap.Timeout - now.Sub(ap.ArrivedAt)
	if left <= 0 {
		return 0
	}
	return int((left + time.Second - 1) / time.Second)
}

// trayStatusLine 是页头第二行状态摘要;全零显示空闲。
func trayStatusLine(c trayCounts) string {
	if c.Running == 0 && c.Decision == 0 && c.Queue == 0 && c.Approvals == 0 {
		return "空闲"
	}
	var parts []string
	if c.Running > 0 {
		parts = append(parts, fmt.Sprintf("运行中 %d", c.Running))
	}
	if c.Decision > 0 {
		parts = append(parts, fmt.Sprintf("待拍板 %d", c.Decision))
	}
	if c.Queue > 0 {
		parts = append(parts, fmt.Sprintf("队列 %d", c.Queue))
	}
	if c.Approvals > 0 {
		parts = append(parts, fmt.Sprintf("审批 %d", c.Approvals))
	}
	return strings.Join(parts, " · ")
}

// trayPanelEntries 按状态生成条目,面板和原生菜单共用。
// 计数走 1 秒快照缓存,不随帧全量收集。
func (a *trayApp) trayPanelEntries() []trayPanelEntry {
	counts := a.trayCountsNow()
	botID := a.trayTargetBotID()
	botName := ""
	if a.state != nil {
		if b := a.state.BotByID(botID); b != nil {
			botName = b.Name
		}
	}
	noBot := a.state == nil || len(a.state.Bots) == 0
	entries := []trayPanelEntry{
		{ID: "show", Label: "显示主窗口", Hint: "Enter", Icon: lucide.AppWindow(), Act: a.showMainWindow},
	}
	// 状态与入口:任务/队列计数直达,待拍板琥珀双明示。
	taskHint := fmt.Sprintf("运行中 %d ›", counts.Running)
	if counts.Decision > 0 {
		taskHint = fmt.Sprintf("运行中 %d · 待拍板 %d ›", counts.Running, counts.Decision)
	}
	entries = append(entries,
		trayPanelEntry{ID: "tasks", Label: "任务", Hint: taskHint, Warn: counts.Decision > 0,
			Icon: lucide.ListTodo(), Act: a.openTrayTasks},
		trayPanelEntry{ID: "queue", Label: "队列", Hint: fmt.Sprintf("待消费 %d ›", counts.Queue),
			Icon: lucide.Inbox(), Act: a.openTrayQueue},
	)
	if counts.Approvals > 0 {
		label := fmt.Sprintf("审批待处理 %d 条", counts.Approvals)
		if counts.ApprovalLeft >= 0 {
			label += fmt.Sprintf(" · 剩余 %d 秒", counts.ApprovalLeft)
		}
		entries = append(entries, trayPanelEntry{
			ID: "approval", Label: label, Hint: "›", Warn: true,
			Icon: lucide.Hourglass(), Act: a.showMainWindow,
		})
	}
	entries = append(entries, trayPanelEntry{Sep: true})
	// 新建双模式:段标题写目标机器人,点前明示定性。
	newTitle := "新建对话"
	if botName != "" {
		newTitle += " · " + botName
	}
	if noBot {
		newTitle = "新建对话 · 先新建机器人"
	}
	entries = append(entries,
		trayPanelEntry{Section: true, Label: newTitle},
		trayPanelEntry{ID: "new-robot", Label: "机器人", NativeLabel: "新建机器人对话",
			Group: "new", Primary: true, Disabled: noBot, Icon: lucide.Bot(),
			Act: func() { a.newConversationMode(app.ExecModeRobot) }},
		trayPanelEntry{ID: "new-agent", Label: "AGENT", NativeLabel: "新建 AGENT 对话",
			Group: "new", Disabled: noBot, Icon: lucide.SquareTerminal(),
			Act: func() { a.newConversationMode(app.ExecModeAgent) }},
		trayPanelEntry{Sep: true},
		trayPanelEntry{Section: true, Label: "最近对话", Hint: "全部 ›",
			ID: "all-chats", NativeLabel: "全部对话", Act: a.showMainWindow},
	)
	active := 0
	var sessions []*app.Session
	if a.state != nil {
		if cur := a.state.Current(); cur != nil {
			active = cur.ID
		}
		for _, sess := range a.state.Sessions {
			if sess == nil || sess.Archived || sess.BotID == 0 {
				continue
			}
			sessions = append(sessions, sess)
		}
	}
	sessions = recentTraySessions(sessions, active, trayRecentSessions)
	if len(sessions) == 0 {
		entries = append(entries, trayPanelEntry{Label: "还没有对话", Disabled: true, Icon: lucide.MessageSquare()})
	}
	now := time.Now()
	for _, sess := range sessions {
		sess := sess
		label := strings.TrimSpace(sess.Title)
		if label == "" {
			label = "新对话"
		}
		meta := a.traySessionMeta(sess)
		hint := traySessionTime(sess.Updated, now)
		native := label + " — " + meta + " " + hint
		if sess.ID == active {
			native += " ✓"
		}
		entries = append(entries, trayPanelEntry{
			ID: "session:" + fmt.Sprint(sess.ID), Label: label, Sub: meta,
			NativeLabel: native, Hint: hint, Icon: lucide.MessageSquare(),
			Checked: sess.ID == active, Radio: true,
			Running: sess.Running(), Unread: sess.Unread,
			Act: func() { a.selectConversation(sess.ID) },
		})
	}
	entries = append(entries,
		trayPanelEntry{Sep: true},
		trayPanelEntry{ID: "settings", Label: "设置", Group: "footer",
			Icon: lucide.Settings(), Act: a.openSettingsWindow},
		trayPanelEntry{ID: "hide", Label: "隐藏", NativeLabel: "隐藏到托盘", Group: "footer",
			Disabled: a.win == nil, Icon: lucide.Minimize2(), Act: a.hideMainWindowToTray},
		trayPanelEntry{ID: "quit", Label: "退出", Group: "footer",
			Icon: lucide.Power(), Act: a.quit},
	)
	return entries
}

// traySessionMeta 折算最近对话元信息行:机器人 · 模式 · 主/旁聊。
func (a *trayApp) traySessionMeta(sess *app.Session) string {
	var parts []string
	if a.state != nil {
		if b := a.state.BotByID(sess.BotID); b != nil && b.Name != "" {
			parts = append(parts, b.Name)
		}
	}
	mode := "AGENT"
	if a.state != nil && a.state.EffectiveExecMode(sess) == app.ExecModeRobot {
		mode = "机器人"
	}
	parts = append(parts, mode)
	if sess.IsMainSession() {
		parts = append(parts, "主会话")
	} else {
		parts = append(parts, "旁聊")
	}
	return strings.Join(parts, " · ")
}

// traySessionTime 折算相对时间:今天 HH:MM / 昨天 / M月D日。
func traySessionTime(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	loc := now.Local().Location()
	local, today := at.In(loc), now.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	nowDay := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
	switch {
	case day.Equal(nowDay):
		return local.Format("15:04")
	case day.Equal(nowDay.AddDate(0, 0, -1)):
		return "昨天"
	default:
		return fmt.Sprintf("%d月%d日", int(local.Month()), local.Day())
	}
}

// recentTraySessions 按更新时间倒序，把正在看的对话放在前面并限制行数。
func recentTraySessions(sessions []*app.Session, activeID, limit int) []*app.Session {
	if len(sessions) == 0 || limit <= 0 {
		return nil
	}
	out := append([]*app.Session(nil), sessions...)
	sort.SliceStable(out, func(i, j int) bool {
		ti, tj := out[i].Updated, out[j].Updated
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return out[i].ID > out[j].ID
	})
	if activeID != 0 {
		for i, sess := range out {
			if sess.ID == activeID {
				if i != 0 {
					out = append([]*app.Session{sess}, append(append([]*app.Session(nil), out[:i]...), out[i+1:]...)...)
				}
				break
			}
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// trayEntryHeight 是单条目在面板里的高度;并排组只由首枚计高。
func trayEntryHeight(e trayPanelEntry, groupSeen map[string]bool) float32 {
	switch {
	case e.Sep:
		return panelRuleH
	case e.Section:
		return panelSectionH
	case e.Group != "":
		if groupSeen[e.Group] {
			return 0
		}
		groupSeen[e.Group] = true
		if e.Group == "footer" {
			return panelFooterH
		}
		return panelDualH
	case e.Sub != "":
		return panelSessionH
	default:
		return panelRowHeight
	}
}

func (a *trayApp) trayPanelHeight() int {
	h := panelPad*2 + panelHeaderH + panelHintH
	groupSeen := map[string]bool{}
	for _, e := range a.trayPanelEntries() {
		h += trayEntryHeight(e, groupSeen)
	}
	return int(h)
}

// trayActionable 判断条目是否可键盘选中:普通行、并排按钮、
// 带动作的段标题(全部 ›)。
func trayActionable(e trayPanelEntry) bool {
	if e.Sep || e.Disabled {
		return false
	}
	if e.Section {
		return e.Act != nil
	}
	return true
}

func trayPanelRowCount(entries []trayPanelEntry) int {
	count := 0
	for _, e := range entries {
		if trayActionable(e) {
			count++
		}
	}
	return count
}

func trayPanelRowIndex(entries []trayPanelEntry, n int) int {
	count := 0
	for i, e := range entries {
		if !trayActionable(e) {
			continue
		}
		if count == n {
			return i
		}
		count++
	}
	return -1
}

func (a *trayApp) moveTrayPanelSelection(delta int) {
	entries := a.trayPanelEntries()
	n := trayPanelRowCount(entries)
	if n == 0 {
		return
	}
	a.panelSel = ((a.panelSel+delta)%n + n) % n
	if a.panel != nil {
		a.panel.Invalidate()
	}
}

// moveTrayPanelHorizontal 是并排组内左右切换:当前项在组内
// 且相邻同组才移动,不跨组跳行。
func (a *trayApp) moveTrayPanelHorizontal(delta int) {
	entries := a.trayPanelEntries()
	i := trayPanelRowIndex(entries, a.panelSel)
	if i < 0 || entries[i].Group == "" {
		return
	}
	j := trayPanelRowIndex(entries, a.panelSel+delta)
	if j < 0 || entries[j].Group != entries[i].Group {
		return
	}
	a.panelSel += delta
	if a.panel != nil {
		a.panel.Invalidate()
	}
}

func (a *trayApp) activateTrayPanelSelection() {
	entries := a.trayPanelEntries()
	i := trayPanelRowIndex(entries, a.panelSel)
	if i < 0 {
		return
	}
	entry := entries[i]
	a.dismissTrayPanel()
	if entry.Act != nil {
		entry.Act()
	}
}

func (a *trayApp) applyTrayTheme(c *hostui.Context) {
	switch {
	case a != nil && a.state != nil && a.state.Prefs.Theme == "light":
		c.SetTheme(theme.Default().Theme(false))
	case a != nil && a.state != nil && a.state.Prefs.Theme == "dark":
		c.SetTheme(theme.Default().Theme(true))
	default:
		c.SetThemes(theme.Themes())
	}
}

// trayPanelItem 是面板一行的快照(动作不进快照,点击按下标回查
// 帧内最新 entries)。并排组折成一枚带 Children 的 item。
type trayPanelItem struct {
	ID, Label, Sub, Hint string
	Icon                 *ui.SVG
	Checked, Radio       bool
	Running              bool
	Unread               int
	Disabled, Sep        bool
	Section, Selected    bool
	Primary, Warn        bool
	Group                string
	Children             []trayPanelItem
	Index                int
	Key                  string
}

type trayPanelSnapshot struct {
	Items      []trayPanelItem
	Version    string
	Status     string
	StatusLive bool
	Bg         s.Color
	Border     s.Color
	Text       s.Color
	Muted      s.Color
	Accent     s.Color
	AccentText s.Color
	Hover      s.Color
	SelectedBg s.Color
	SolidBg    s.Color
	SolidText  s.Color
	Warn       s.Color
	Radius     float32
	Pad        float32
	Gap        float32

	TitleSize, VersionSize, SectionSize, RowSize, HintSize, IconSize float32
}

type trayPanelBridge struct {
	snap   *ui.Signal[*trayPanelSnapshot]
	builds int
	pushes int
	skips  int
}

func (a *trayApp) trayBridge() *trayPanelBridge {
	if a.panelBridge == nil {
		a.panelBridge = &trayPanelBridge{
			snap: ui.NewSignalFunc[*trayPanelSnapshot](nil, func(x, y *trayPanelSnapshot) bool {
				return reflect.DeepEqual(x, y)
			}),
		}
	}
	return a.panelBridge
}

// trayRoot 是 flyout 的宿主根:帧折算快照,Build 挂 retained 面板。
func (a *trayApp) trayRoot() hostui.Root {
	return hostui.Root{
		Frame: a.trayPanelFrame,
		Build: func(c *hostui.Context) {
			a.trayBridge().builds++
			a.trayPanelMount()
		},
	}
}

// trayPanelFrame 是 flyout 帧:应用主题、折算条目快照推桥;
// 键盘 ↑↓←→/Enter/Esc 帧内处理。
func (a *trayApp) trayPanelFrame(c *hostui.Context) {
	a.applyTrayTheme(c)
	t := c.Theme()
	tk := theme.TokensOf(c.Beta())
	bg := tk.BgContainer
	c.SetRootBackground(bg)
	entries := a.trayPanelEntries()
	a.panelEntries = entries
	n := trayPanelRowCount(entries)
	if a.panelSel >= n {
		a.panelSel = n - 1
	}
	if a.panelSel < 0 {
		a.panelSel = 0
	}
	counts := a.trayCountsNow()
	snap := &trayPanelSnapshot{
		Version: trayVersionLabel(), Status: trayStatusLine(counts),
		StatusLive: counts.Running > 0 || counts.Approvals > 0,
		Bg:         bg, Border: t.Border,
		Text: t.Text, Muted: t.TextMuted, Accent: t.Accent,
		AccentText: t.AccentText, Hover: t.SurfaceHover,
		SelectedBg: tk.FillSecondary, SolidBg: tk.BgSolid,
		SolidText: tk.TextLightSolid, Warn: tk.WarningText,
		Radius: t.Space(2.5), Pad: t.Space(2), Gap: t.Space(1.5),
		TitleSize: t.Rem(.95), VersionSize: t.Rem(.7),
		SectionSize: t.Rem(.7), RowSize: t.Rem(.85),
		HintSize: t.Rem(.7), IconSize: t.Rem(.9),
	}
	row := 0
	for i := 0; i < len(entries); {
		e := entries[i]
		if e.Group != "" {
			item := trayPanelItem{Group: e.Group, Index: -1,
				Key: fmt.Sprintf("group-%s-%d", e.Group, i)}
			for i < len(entries) && entries[i].Group == e.Group {
				child := trayItemOf(entries[i], i, &row, a.panelSel)
				item.Children = append(item.Children, child)
				i++
			}
			snap.Items = append(snap.Items, item)
			continue
		}
		snap.Items = append(snap.Items, trayItemOf(e, i, &row, a.panelSel))
		i++
	}
	br := a.trayBridge()
	if reflect.DeepEqual(br.snap.Peek(), snap) {
		br.skips++
	} else {
		br.pushes++
		br.snap.Set(snap)
	}
	c.OnShortcut(0, ui.KeyUp, func() { a.moveTrayPanelSelection(-1) })
	c.OnShortcut(0, ui.KeyDown, func() { a.moveTrayPanelSelection(1) })
	c.OnShortcut(0, ui.KeyLeft, func() { a.moveTrayPanelHorizontal(-1) })
	c.OnShortcut(0, ui.KeyRight, func() { a.moveTrayPanelHorizontal(1) })
	c.OnShortcut(0, ui.KeyEnter, a.activateTrayPanelSelection)
	c.OnShortcut(0, ui.KeyEscape, a.dismissTrayPanel)
}

func trayItemOf(e trayPanelEntry, i int, row *int, sel int) trayPanelItem {
	item := trayPanelItem{
		ID: e.ID, Label: e.Label, Sub: e.Sub, Hint: e.Hint, Icon: e.Icon,
		Checked: e.Checked, Radio: e.Radio, Running: e.Running,
		Unread: e.Unread, Disabled: e.Disabled, Sep: e.Sep,
		Section: e.Section, Primary: e.Primary, Warn: e.Warn,
		Group: e.Group, Index: -1, Key: fmt.Sprintf("item-%d", i),
	}
	if trayActionable(e) {
		item.Index = *row
		item.Selected = *row == sel
		*row++
	}
	return item
}

// trayPanelMount 挂 retained 面板:页头(标题+状态)+条目+键盘提示。
func (a *trayApp) trayPanelMount() {
	br := a.trayBridge()
	snap := br.snap
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Padding(panelPad),
		s.Dynamic(func() s.Attr {
			v := snap.Get()
			attrs := []s.Attr{s.Background(v.Bg)}
			if runtime.GOOS != "windows" {
				attrs = append(attrs, s.Radius(v.Radius),
					s.BorderWidth(1), s.BorderColor(v.Border), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(panelHeaderH),
			s.Dynamic(func() s.Attr {
				v := snap.Get()
				return s.Of(s.PaddingX(v.Pad), s.Gap(2))
			})).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center),
				s.Dynamic(func() s.Attr { return s.Gap(snap.Get().Gap) })).Children(func() {
				ui.Text(appTitle).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						v := snap.Get()
						return s.Of(s.FontSize(v.TitleSize), s.FontWeight(700), s.TextColor(v.Text))
					}))
				ui.Text(func() string { return snap.Get().Version }).Style(
					s.Dynamic(func() s.Attr {
						v := snap.Get()
						return s.Of(s.FontSize(v.VersionSize), s.TextColor(v.Muted))
					}))
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center),
				s.Dynamic(func() s.Attr { return s.Gap(snap.Get().Gap) })).Children(func() {
				ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						v := snap.Get()
						dot := v.Muted
						if v.StatusLive {
							dot = v.Accent
						}
						return s.Of(s.Background(dot), s.Radius(4))
					}))
				ui.Text(func() string { return snap.Get().Status }).Style(
					s.Grow(1), s.MinWidth(0), s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						v := snap.Get()
						return s.Of(s.FontSize(v.HintSize), s.TextColor(v.Muted))
					}))
			})
		})
		ui.For(func() []trayPanelItem { return snap.Get().Items },
			func(it trayPanelItem) string { return it.Key },
			func(it trayPanelItem) { a.trayPanelRowMount(snap, it) })
		ui.Row().Style(s.Width(s.Fill), s.Height(panelHintH), s.Align(s.Center),
			s.Dynamic(func() s.Attr { return s.PaddingX(snap.Get().Pad) })).Children(func() {
			ui.Text("↑↓ 选择 · Enter 打开 · Esc 关闭").Style(
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					return s.Of(s.FontSize(v.HintSize), s.TextColor(v.Muted))
				}))
		})
	})
}

func (a *trayApp) trayPanelActivate(index int) {
	if index < 0 {
		return
	}
	a.panelSel = index
	a.dismissTrayPanel()
	if i := trayPanelRowIndex(a.panelEntries, index); i >= 0 && a.panelEntries[i].Act != nil {
		a.panelEntries[i].Act()
	}
}

func (a *trayApp) trayPanelRowMount(snap *ui.Signal[*trayPanelSnapshot], it trayPanelItem) {
	switch {
	case it.Sep:
		ui.Box().Style(s.Width(s.Fill), s.Height(1),
			s.Dynamic(func() s.Attr {
				v := snap.Get()
				return s.Of(s.Background(v.Border),
					s.Margin(style.Pad(v.Gap*0.67, v.Pad, v.Gap*0.67, v.Pad)))
			}))
	case it.Group != "":
		h := panelDualH
		if it.Group == "footer" {
			h = panelFooterH
		}
		ui.Row().Style(s.Width(s.Fill), s.Height(h), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				v := snap.Get()
				return s.Of(s.Gap(v.Gap), s.PaddingX(v.Pad))
			})).Children(func() {
			for _, child := range it.Children {
				a.trayGroupButtonMount(snap, child)
			}
		})
	case it.Section:
		ui.Row().Style(s.Width(s.Fill), s.Height(panelSectionH), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				v := snap.Get()
				return s.Of(s.PaddingX(v.Pad), s.Gap(v.Gap))
			})).Children(func() {
			ui.Text(it.Label).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					return s.Of(s.FontSize(v.SectionSize), s.FontWeight(700), s.TextColor(v.Muted))
				}))
			if it.Hint != "" && it.Index >= 0 {
				btn := ui.ButtonBase().Label(it.Hint).Role(ui.RoleMenuItem)
				btn.OnClick(func() { a.trayPanelActivate(it.Index) }).Style(
					s.Cursor(s.CursorPointer), s.Radius(4),
					s.Dynamic(func() s.Attr {
						v := snap.Get()
						attrs := []s.Attr{s.PaddingX(v.Gap), s.Hover(s.Background(v.Hover))}
						if it.Selected {
							attrs = append(attrs, s.Background(v.SelectedBg))
						}
						return s.Of(attrs...)
					})).Children(func() {
					ui.Text(it.Hint).Style(s.Dynamic(func() s.Attr {
						v := snap.Get()
						return s.Of(s.FontSize(v.HintSize), s.TextColor(v.Muted))
					}))
				})
			}
		})
	default:
		a.trayRowButtonMount(snap, it)
	}
}

// trayRowButtonMount 是普通行/两行式会话行:选中态中性灰底
// +左侧靛蓝条,hover 浅灰底,不再整行黑底。
func (a *trayApp) trayRowButtonMount(snap *ui.Signal[*trayPanelSnapshot], it trayPanelItem) {
	role := ui.RoleMenuItem
	if it.Radio {
		role = ui.RoleMenuItemRadio
	}
	h := panelRowHeight
	if it.Sub != "" {
		h = panelSessionH
	}
	btn := ui.ButtonBase().Label(it.Label).Role(role).Checked(it.Checked)
	if it.Disabled {
		btn.Disabled(true)
	}
	btn.OnClick(func() {
		if !it.Disabled {
			a.trayPanelActivate(it.Index)
		}
	}).Style(
		s.Width(s.Fill), s.Height(h), s.Align(s.Center),
		s.Direction(s.Horizontal), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			v := snap.Get()
			attrs := []s.Attr{s.Gap(v.Gap), s.PaddingEnd(v.Gap), s.Radius(v.Gap)}
			if it.Selected {
				attrs = append(attrs, s.Background(v.SelectedBg))
			} else {
				attrs = append(attrs, s.Hover(s.Background(v.Hover)))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		// 左侧选中条:恒占 3px,未选中透明,行内容不跳动。
		ui.Box().Style(s.Width(3), s.Height(18), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				v := snap.Get()
				bar := v.Bg.Alpha(0)
				if it.Selected {
					bar = v.Accent
				}
				return s.Of(s.Background(bar), s.Radius(2))
			}))
		if it.Icon != nil {
			ui.Icon(it.Icon).Style(s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					return s.Of(s.Width(v.IconSize), s.Height(v.IconSize), s.TextColor(v.Muted))
				}))
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(it.Label).Style(s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					fg := v.Text
					if it.Disabled {
						fg = v.Muted
					}
					return s.Of(s.FontSize(v.RowSize), s.TextColor(fg))
				}))
			if it.Sub != "" {
				ui.Text(it.Sub).Style(s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						v := snap.Get()
						return s.Of(s.FontSize(v.HintSize), s.TextColor(v.Muted))
					}))
			}
		})
		// 右侧状态优先级:当前✓ > 运行中● > 未读徽标 > 时间。
		switch {
		case it.Checked:
			ui.Icon(lucide.Check()).Style(s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					return s.Of(s.Width(v.HintSize+2), s.Height(v.HintSize+2), s.TextColor(v.Accent))
				}))
		case it.Running:
			ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					return s.Of(s.Background(v.Accent), s.Radius(4))
				}))
		case it.Unread > 0:
			ui.Text(fmt.Sprint(it.Unread)).Style(s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					return s.Of(s.FontSize(v.HintSize), s.FontWeight(700),
						s.TextColor(v.AccentText), s.Background(v.Accent),
						s.Radius(8), s.PaddingX(6))
				}))
		case it.Hint != "":
			ui.Text(it.Hint).Style(s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					fg := v.Muted
					if it.Warn {
						fg = v.Warn
					}
					return s.Of(s.FontSize(v.HintSize), s.TextColor(fg))
				}))
		}
		if it.Warn && it.Hint == "" {
			// 琥珀行无右侧文案时标签本身已带计数,不再加饰。
		}
	})
}

// trayGroupButtonMount 是并排组按钮:新建双模式(实心/描边)
// 与页脚三列(文本钮)。选中态描边靛蓝+灰底。
func (a *trayApp) trayGroupButtonMount(snap *ui.Signal[*trayPanelSnapshot], it trayPanelItem) {
	btn := ui.ButtonBase().Label(it.Label).Role(ui.RoleMenuItem)
	if it.Disabled {
		btn.Disabled(true)
	}
	btn.OnClick(func() {
		if !it.Disabled {
			a.trayPanelActivate(it.Index)
		}
	}).Style(
		s.Grow(1), s.MinWidth(0), s.Height(30), s.Align(s.Center),
		s.Direction(s.Horizontal), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			v := snap.Get()
			attrs := []s.Attr{s.Gap(v.Gap * 0.67), s.Radius(v.Gap)}
			switch {
			case it.Primary && !it.Disabled:
				attrs = append(attrs, s.Background(v.SolidBg))
			case it.Selected:
				attrs = append(attrs, s.Background(v.SelectedBg),
					s.BorderWidth(1), s.BorderColor(v.Accent), s.BorderStyle(s.Solid))
			default:
				attrs = append(attrs, s.Hover(s.Background(v.Hover)))
				if it.Group == "new" {
					attrs = append(attrs, s.BorderWidth(1),
						s.BorderColor(v.Border), s.BorderStyle(s.Solid))
				}
			}
			if it.Primary && it.Selected && !it.Disabled {
				attrs = append(attrs, s.BorderWidth(2),
					s.BorderColor(v.Accent), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		if it.Icon != nil {
			ui.Icon(it.Icon).Style(s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					fg := v.Muted
					if it.Primary && !it.Disabled {
						fg = v.SolidText
					}
					return s.Of(s.Width(v.IconSize), s.Height(v.IconSize), s.TextColor(fg))
				}))
		}
		ui.Text(it.Label).Style(s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				v := snap.Get()
				fg := v.Text
				switch {
				case it.Disabled:
					fg = v.Muted
				case it.Primary:
					fg = v.SolidText
				}
				return s.Of(s.FontSize(v.RowSize), s.TextColor(fg))
			}))
	})
}
