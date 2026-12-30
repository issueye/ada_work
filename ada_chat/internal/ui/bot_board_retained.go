package ui

// 单机器人看板真保留式实现(批 E,UI v2 批2)。快照折算在
// 宿主帧完成(BotBoard/plan/任务图/子代理全折成字符串与行
// 项目),retained 子树只读快照;动作回调宿主字段/方法。相对
// 时间在折算时取,每帧折算但快照等值跳过——分钟级变化自然
// 推入;有会话运行中时另排 1 秒定时帧拾取步数/活动。详情+
// 其他会话是扁平行表 ui.For 行级复用,不整区快照重建吞点击;
// 行式发丝线分隔去卡片。

import (
	"fmt"
	"reflect"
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

type boardDotTone int

const (
	boardDotGray boardDotTone = iota
	boardDotWarning
	boardDotPrimary
	boardDotSuccess
)

func boardDotToneOf(bs app.BotBoardSession) boardDotTone {
	counts := boardCounts(bs.Session)
	switch {
	case counts["blocked"] > 0:
		return boardDotWarning
	case bs.Running || counts["in_progress"] > 0:
		return boardDotPrimary
	case counts["completed"] > 0:
		return boardDotSuccess
	default:
		return boardDotGray
	}
}

type boardSnapshot struct {
	BotName     string
	Meta        string
	SidebarOpen bool
	// Tab 是看板页签:boardTabBoard/boardTabCollab(批3
	// 协作并入,名单/任务板在协作页签内)。
	Tab   int
	Empty bool
	// Narrow 窄窗:步骤行隐藏契约引用,行式不挤叠。
	Narrow  bool
	Chips   []boardChip
	Detail  *boardDetail
	Others  []boardCompact
	ShowAll bool
	// Running 表示有会话运行中或子代理活跃,宿主据此排
	// 1 秒定时帧。
	Running bool
}

type boardChip struct {
	Key       string
	Label     string
	Dot       boardDotTone
	Selected  bool
	SessionID int // 0=全部,-1=更多/收起展开钮
}

type boardCompact struct {
	SessionID int
	Title     string
	Summary   string
	Meta      string
	Dot       boardDotTone
}

type boardDetail struct {
	SessionID int
	Title     string
	Mode      string
	// Meta 会话元信息合并一行:工具健康/上下文/本轮 token/
	// 待办·进行·阻塞计数(无计划明示「暂无计划」)。
	Meta      string
	Running   bool
	SteerOpen bool
	Sections  []boardPlanSection
	// Graph 子任务任务图结构化节点行;GraphOpen 展预期/证据。
	Graph     []taskNodeSnap
	GraphOpen bool
	// Subagents 是统一投影(批2,Coarse 去秒级用时防整页
	// 每帧重建),不再拼字符串丢状态/结论。
	Subagents []SubagentView
}

type boardPlanSection struct {
	Head  string
	Steps []boardStep
}

type boardStep struct {
	Key        string
	ID         string
	Content    string
	Status     string
	BriefRefs  string
	Acceptance string
	Evidence   string
	Open       bool
}

type boardBridge struct {
	*rkit.Bridge[boardSnapshot]
	hostCtx   *hostui.Context
	rowBuilds int
}

func (u *UI) boardBridge() *boardBridge {
	if u.boardRetained == nil {
		u.boardRetained = &boardBridge{Bridge: rkit.NewBridge[boardSnapshot]()}
	}
	return u.boardRetained
}

// botBoardPageView 画看板整页(宿主每帧调用):折算快照推桥,挂子树。
// 协作页签时一并折算协作快照(名单/任务板)。
func (u *UI) botBoardPageView(c *hostui.Context, tk *theme.Tokens) {
	bot := u.App.BotByID(u.boardBotID)
	if bot == nil {
		u.boardPage = false
		u.chatPanel(c)
		return
	}
	br := u.boardBridge()
	br.hostCtx = c
	winW, _ := c.Size()
	snap := u.boardSnapshotOf(c.Now(), bot, winW < 900)
	// 运行中 1 秒定时刷新(UI v2 批2):步数/活动/相对时间
	// 不保证有事件帧,无兜底看板冻在打开那一刻;
	// boardTickAt 防重复链,无运行清零停链。
	if snap.Running {
		now := c.Now()
		if u.boardTickAt.IsZero() || !now.Before(u.boardTickAt) {
			u.boardTickAt = now.Add(bgLiveInterval)
			c.After(bgLiveInterval)
		}
	} else {
		u.boardTickAt = time.Time{}
	}
	br.Push(snap, tk)
	if u.boardTab == boardTabCollab {
		u.prepareBoardCollab(c, tk)
	}
}

func (u *UI) boardSnapshotOf(now time.Time, bot *app.Bot, narrow bool) *boardSnapshot {
	board := u.App.BotBoard(bot.ID)
	sel := -1
	if u.boardSelSession > 0 {
		for i, bs := range board {
			if bs.Session.ID == u.boardSelSession {
				sel = i
				break
			}
		}
	}
	if sel < 0 && u.boardSelSession != 0 && len(board) > 0 {
		sel = 0
	}
	snap := &boardSnapshot{
		BotName:     bot.Name,
		Meta:        strconv.Itoa(len(board)) + " 个会话",
		SidebarOpen: u.sidebarOpen,
		Tab:         u.boardTab,
		Empty:       len(board) == 0,
		Narrow:      narrow,
		ShowAll:     u.boardShowAll,
	}
	snap.Chips = append(snap.Chips, boardChip{
		Key: "all", Label: fmt.Sprintf("全部 %d", len(board)),
		Dot: boardDotGray, Selected: sel < 0,
	})
	// 会话 chips 超 4 加「更多 N 个」展开(UI v2 批2),不
	// 再静默截断;选中会话在 4 名外时自动展开保证选中可见。
	chipsExpanded := u.boardChipsExpanded || sel >= 4
	for i, bs := range board {
		if bs.Running {
			snap.Running = true
		}
		if i >= 4 && !chipsExpanded {
			continue
		}
		snap.Chips = append(snap.Chips, boardChip{
			Key:       "s" + strconv.Itoa(bs.Session.ID),
			Label:     app.Clip(boardTitle(bs.Session), 14) + " · " + boardStatusSummary(bs),
			Dot:       boardDotToneOf(bs),
			Selected:  i == sel,
			SessionID: bs.Session.ID,
		})
	}
	if len(board) > 4 {
		label := fmt.Sprintf("更多 %d 个", len(board)-4)
		if chipsExpanded {
			label = "收起"
		}
		snap.Chips = append(snap.Chips, boardChip{
			Key: "more", Label: label, Dot: boardDotGray,
			SessionID: -1,
		})
	}
	compact := func(bs app.BotBoardSession) boardCompact {
		summary := boardStatusSummary(bs)
		if u.App.EffectiveExecMode(bs.Session) == app.ExecModeAgent {
			summary = "AGENT · " + summary
		}
		return boardCompact{
			SessionID: bs.Session.ID,
			Title:     boardTitle(bs.Session),
			Summary:   summary,
			Meta:      app.RelativeTime(now, bs.Session.Updated) + " · " + botBoardMeta(bs),
			Dot:       boardDotToneOf(bs),
		}
	}
	if sel >= 0 {
		snap.Detail = u.boardDetailOf(now, board[sel])
		for _, sub := range snap.Detail.Subagents {
			if sub.Active() {
				snap.Running = true
			}
		}
		for i, bs := range board {
			if i != sel {
				snap.Others = append(snap.Others, compact(bs))
			}
		}
	} else {
		for _, bs := range board {
			snap.Others = append(snap.Others, compact(bs))
		}
	}
	return snap
}

func (u *UI) boardDetailOf(now time.Time, bs app.BotBoardSession) *boardDetail {
	sess := bs.Session
	mode := "机器人"
	if u.App.EffectiveExecMode(sess) == app.ExecModeAgent {
		mode = "AGENT"
	}
	if sess.Kind == app.SessionKindMain {
		mode += " · 主会话"
	}
	d := &boardDetail{
		SessionID: sess.ID,
		Title:     boardTitle(sess),
		Mode:      mode + " · " + app.RelativeTime(now, sess.Updated),
		Meta:      botBoardMeta(bs),
		Running:   bs.Running,
		SteerOpen: u.boardSteerSession == sess.ID,
	}
	if sess.Todo == nil || len(sess.Todo.Steps) == 0 {
		d.Meta += " · 暂无计划"
	} else {
		byStatus := map[string][]app.TodoStep{}
		for _, step := range sess.Todo.Steps {
			byStatus[step.Status] = append(byStatus[step.Status], step)
		}
		// 计划计数并入 meta 一行(设计稿),完成数看段头。
		d.Meta += fmt.Sprintf(" · 待办 %d · 进行 %d · 阻塞 %d",
			len(byStatus["pending"]), len(byStatus["in_progress"]),
			len(byStatus["blocked"]))
		for _, st := range boardStatuses {
			steps := byStatus[st.status]
			if len(steps) == 0 {
				continue
			}
			sec := boardPlanSection{Head: fmt.Sprintf("%s %d", st.label, len(steps))}
			for i, step := range steps {
				key := strconv.Itoa(sess.ID) + "/" + step.ID
				if step.ID == "" {
					key = strconv.Itoa(sess.ID) + "/#" + strconv.Itoa(i) + "/" + step.Status
				}
				bs2 := boardStep{
					Key: key, ID: step.ID, Content: step.Content, Status: step.Status,
					Acceptance: step.Acceptance, Evidence: step.Evidence,
					Open: (step.Acceptance != "" || step.Evidence != "") && u.boardStepOpen[key],
				}
				if len(step.BriefRefs) > 0 {
					bs2.BriefRefs = "契约 " + strings.Join(step.BriefRefs, "·")
				}
				sec.Steps = append(sec.Steps, bs2)
			}
			d.Sections = append(d.Sections, sec)
		}
	}
	d.Graph = taskNodeSnaps(app.SessionTaskGraph(sess))
	d.GraphOpen = u.boardGraphOpen
	for _, v := range subagentViewsOf(sess, now) {
		d.Subagents = append(d.Subagents, v.Coarse())
	}
	return d
}

func (br *boardBridge) dot(tone boardDotTone, size float32) {
	tk := br.Tk
	// 状态点带文字等价,不只靠色(UED 批5,M9)。
	label := "状态：空闲"
	switch tone {
	case boardDotWarning:
		label = "状态：需注意"
	case boardDotPrimary:
		label = "状态：运行中"
	case boardDotSuccess:
		label = "状态：已完成"
	}
	ui.Box().Label(label).Tooltip(label).Style(s.Width(size), s.Height(size), s.Radius(size/2), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			switch tone {
			case boardDotWarning:
				return s.Background(t.Warning)
			case boardDotPrimary:
				return s.Background(t.Primary)
			case boardDotSuccess:
				return s.Background(t.Success)
			default:
				return s.Background(t.TextTertiary)
			}
		}))
}

// sectionHead 是看板段头:标题加粗+发丝线(设计稿行式密度);
// action 非空时线后带右动作文字钮(预期/证据展开 ›)。
func (br *boardBridge) sectionHead(title string) {
	br.sectionHeadAction(title, "", nil)
}

func (br *boardBridge) sectionHeadAction(title, action string,
	onAction func()) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceXL), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
			s.SingleLine(true), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Box().Style(s.Height(1), s.Grow(1),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.BorderSecondary }))
		if action != "" && onAction != nil {
			textAction(tk, title+action, action, onAction)
		}
	})
}

func (br *boardBridge) view(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0),
		s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			attrs := []s.Attr{s.Background(t.BgContainer)}
			if snap := br.Snap.Get(); snap != nil && snap.SidebarOpen {
				attrs = append(attrs, s.BorderWidth(style.Pad(0, 0, 0, 1)),
					s.BorderColor(t.Border), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		ui.Row().Style(
			s.Height(chatHeaderHeight), s.NoShrink(true),
			s.Padding(style.Pad(spaceLG, space2XL)), s.Gap(spaceLG), s.Align(s.Center),
		).Children(func() {
			ui.Icon(lucide.ListTodo()).Style(s.Width(16), s.Height(16),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if snap := br.Snap.Get(); snap != nil {
						return "看板 · " + snap.BotName
					}
					return "看板"
				}).Style(s.FontSize(16), s.FontWeight(s.Weight(600)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text(func() string {
					if snap := br.Snap.Get(); snap != nil {
						return snap.Meta
					}
					return ""
				}).Style(s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
			// 协作页签动作(保存/打开 leader 会话)在页头右侧。
			ui.Show(func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.Tab == boardTabCollab
			}, func() {
				u.collabBridge().headerActions(u)
			})
			rkit.BackButton(tk, "返回对话", func() {
				u.boardPage = false
				br.hostCtx.Invalidate()
			})
		})
		br.tabRow(u)
		rkit.Divider(tk)
		// 协作页签:名单/任务板内嵌(批3),与看板内容互斥。
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Tab == boardTabCollab
		}, func() {
			u.collabMount()
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Tab == boardTabBoard && snap.Empty
		}, func() {
			ui.Column().Style(s.Grow(1), s.Padding(style.Pad(space2XL)),
				s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
				ui.Icon(lucide.ListTodo()).Style(s.Width(28), s.Height(28),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				ui.Text("还没有会话").Style(s.FontSize(20), s.FontWeight(s.Weight(600)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text("和这个机器人开始对话后,计划与工具健康会出现在这里。").
					Style(s.FontSize(fontLabel), s.LineHeight(1.6),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				rkit.Button(tk, "去对话", rkit.BtnPrimary, func() {
					u.boardPage = false
					br.hostCtx.Invalidate()
				})
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Tab == boardTabBoard && !snap.Empty
		}, func() {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				br.chips(u)
				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Gap(spaceXL), s.Padding(style.Pad(space2XL)),
						s.Width(s.Fill)).Children(func() {
						br.body(u)
					})
				})
			})
		})
	})
}

// tabRow 是看板页签行:看板/协作(批3 协作并入),选中灰底
// 圆角 6,与弹窗页签同形。语义 RoleTabList/RoleTab+
// AccessSelected/Checked,左右/Home/End 移焦点并同步选中
// (UI v2 批3);页签元素只建一次、选中态走快照绑定,
// 不再 DynamicOn 整钮重建(重建吞点击且丢键盘焦点)。
func (br *boardBridge) tabRow(u *UI) {
	tk := br.Tk
	tabs := []struct {
		id    int
		label string
	}{{boardTabBoard, "看板"}, {boardTabCollab, "协作"}}
	pick := func(id int) {
		u.boardTab = id
		if id == boardTabCollab {
			u.collabLeaderID = u.boardBotID
			u.collabDraftLeaderID = 0
		}
		br.hostCtx.Invalidate()
	}
	ui.Row().Label("看板页签").Role(ui.RoleTabList).
		FocusGroup(ui.Horizontal).Style(s.NoShrink(true), s.Gap(spaceSM),
		s.Align(s.Center),
		s.Padding(style.Pad(spaceSM, space2XL, spaceSM, space2XL)),
		s.Width(s.Fill)).Children(func() {
		for i, tab := range tabs {
			i, tab := i, tab
			selected := func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.Tab == tab.id
			}
			el := rkit.FocusRing(ui.ButtonBase().
				Label("看板页签 " + tab.label).Role(ui.RoleTab).
				AccessSelected(selected).Checked(selected).
				OnClick(func() { pick(tab.id) }))
			el.OnKey(func(ev ui.KeyEvent) bool {
				rkit.TabIndexPick(ev, len(tabs), i, func(to int) {
					pick(tabs[to].id)
				})
				return false
			})
			el.Style(
				s.MinHeight(28), s.PaddingX(space2XL), s.Radius(6),
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if selected() {
						return s.Of(
							s.Background(design.SelectedSurface(t)),
							s.TextColor(t.Text),
							s.BorderWidth(style.Pad(1)),
							s.BorderColor(t.BorderSecondary),
							s.BorderStyle(s.Solid))
					}
					return s.Of(s.TextColor(t.TextSecondary),
						s.Hover(s.Background(design.HoverSurface(t))))
				}),
			).Children(func() {
				ui.Text(tab.label).Style(s.FontSize(13),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						if selected() {
							return s.FontWeight(s.Weight(600))
						}
						return s.Attr{}
					}))
			})
		}
	})
}

func (br *boardBridge) snapTab() int {
	if snap := br.Snap.Peek(); snap != nil {
		return snap.Tab
	}
	return boardTabBoard
}

func (br *boardBridge) chips(u *UI) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceLG), s.Padding(style.Pad(spaceXL, space2XL)),
		s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.For(func() []boardChip {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Chips
			}
			return nil
		}, func(ch boardChip) string { return ch.Key }, func(ch boardChip) {
			rkit.FocusRing(ui.ButtonBase()).Label(ch.Label).Tooltip(ch.Label).
				AccessSelected(ch.Selected).Checked(ch.Selected).OnClick(func() {
				if ch.SessionID < 0 {
					u.boardChipsExpanded = !u.boardChipsExpanded
				} else {
					u.boardSelSession = ch.SessionID
					if ch.SessionID == 0 {
						u.boardShowAll = false
					}
				}
				br.hostCtx.Invalidate()
			}).Style(
				s.Direction(s.Horizontal), s.Gap(spaceMD), s.Align(s.Center),
				s.Padding(style.Pad(spaceSM, spaceXL)), s.Radius(radiusCard),
				s.NoShrink(true), s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					border := t.BorderSecondary
					if ch.Selected {
						border = t.Primary
					}
					return s.Of(s.Background(t.BgContainer),
						s.BorderWidth(style.Pad(1)), s.BorderColor(border),
						s.BorderStyle(s.Solid),
						s.Hover(s.Background(t.FillTertiary)))
				}),
			).Children(func() {
				br.dot(ch.Dot, 6)
				weight := 400
				if ch.Selected {
					weight = 600
				}
				ui.Text(ch.Label).Style(s.FontSize(fontLabel),
					s.FontWeight(s.Weight(weight)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			})
		})
	})
}

// boardDetailHead 是详情头行项目(只含头行字段,不带步骤/
// 子代理切片:那些变化不重建头行,留言输入不丢焦点)。
type boardDetailHead struct {
	SessionID int
	Title     string
	Mode      string
	Meta      string
	Running   bool
	SteerOpen bool
}

// boardBodyItem 是看板正文扁平行项目:详情头/段头/步骤/
// 任务图节点/子代理/紧凑会话/展开行同列进 ui.For,键稳定
// 未变行复用——旧整区 DynamicOn 按快照 %#v 重建,运行中
// 逐秒变化会吞「打开/证据」点击(UI v2 批2)。
// Equal:详情头/留言行只认身份——头行 Mode 带相对时间、
// Meta 带 token/计数逐秒变,若按整项等值 ui.For 每 tick
// 重建头行与留言行,留言输入框被重建丢焦点/光标、头行
// 按钮点击被吞(UED 批5,M9)。头行内容改读快照绑定原地
// 更新,留言行只带 SessionID。其余行整项等值,内容变才
// 重建本行。
func (item boardBodyItem) Equal(other boardBodyItem) bool {
	if item.Kind == "detail-head" || item.Kind == "steer" {
		return item.Key == other.Key && item.Kind == other.Kind
	}
	return reflect.DeepEqual(item, other)
}

type boardBodyItem struct {
	Key       string
	Kind      string
	Head      string
	Action    string
	Detail    boardDetailHead
	Step      boardStep
	Node      taskNodeSnap
	NodeMeta  string
	GraphOpen bool
	Sub       SubagentView
	Compact   boardCompact
	MoreLabel string
	Narrow    bool
}

// boardBodyItems 把快照扁平化为行项目(纯函数,便于守卫
// 行键稳定与展开折叠口径)。
func boardBodyItems(snap *boardSnapshot) []boardBodyItem {
	if snap == nil {
		return nil
	}
	var items []boardBodyItem
	if d := snap.Detail; d != nil {
		// 头/留言行项目只带会话坐标,内容读快照绑定
		// (见 boardBodyItem.Equal)。
		head := boardDetailHead{SessionID: d.SessionID}
		items = append(items, boardBodyItem{
			Key:  "detail:" + strconv.Itoa(d.SessionID),
			Kind: "detail-head", Detail: head,
		})
		if d.SteerOpen {
			items = append(items, boardBodyItem{
				Key:  "steer:" + strconv.Itoa(d.SessionID),
				Kind: "steer", Detail: head,
			})
		}
		for _, sec := range d.Sections {
			items = append(items, boardBodyItem{
				Key: "head:" + sec.Head, Kind: "head", Head: sec.Head,
			})
			for _, step := range sec.Steps {
				items = append(items, boardBodyItem{
					Key: "step:" + step.Key, Kind: "step",
					Step: step, Narrow: snap.Narrow,
				})
			}
		}
		if len(d.Graph) > 0 {
			action := ""
			for _, n := range d.Graph {
				if len(n.Detail) > 0 {
					action = "预期/证据展开 ›"
					if d.GraphOpen {
						action = "收起 ‹"
					}
				}
			}
			items = append(items, boardBodyItem{
				Key: "head:graph", Kind: "head",
				Head:   fmt.Sprintf("子任务任务图 · %d", len(d.Graph)),
				Action: action,
			})
			for _, n := range d.Graph {
				meta := n.Meta
				if n.Refs != "" {
					meta += " · " + n.Refs
				}
				items = append(items, boardBodyItem{
					Key: "node:" + n.ID, Kind: "node",
					Node: n, NodeMeta: meta, GraphOpen: d.GraphOpen,
				})
			}
		}
		if len(d.Subagents) > 0 {
			items = append(items, boardBodyItem{
				Key: "head:sub", Kind: "head",
				Head: fmt.Sprintf("子代理 · %d", len(d.Subagents)),
			})
			for _, sub := range d.Subagents {
				items = append(items, boardBodyItem{
					Key: "sub:" + sub.Key, Kind: "sub", Sub: sub,
				})
			}
		}
		if len(snap.Others) > 0 {
			items = append(items, boardBodyItem{
				Key: "head:others", Kind: "head", Head: "其他会话",
			})
		}
	}
	rows := snap.Others
	shown := rows
	if !snap.ShowAll && len(rows) > 4 {
		shown = rows[:4]
	}
	for _, row := range shown {
		items = append(items, boardBodyItem{
			Key:  "compact:" + strconv.Itoa(row.SessionID),
			Kind: "compact", Compact: row,
		})
	}
	if len(rows) > 4 {
		label := fmt.Sprintf("展开其余 %d 个会话", len(rows)-4)
		if snap.ShowAll {
			label = "收起"
		}
		items = append(items, boardBodyItem{
			Key: "more", Kind: "more", MoreLabel: label,
		})
	}
	return items
}

// body 是详情+其他会话扁平行表:ui.For 行级复用,未变行
// 元素保留,逐秒刷新只重建变化行,不吞点击。
func (br *boardBridge) body(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.For(func() []boardBodyItem {
			return boardBodyItems(br.Snap.Get())
		}, func(item boardBodyItem) string { return item.Key },
			func(item boardBodyItem) {
				br.rowBuilds++
				switch item.Kind {
				case "detail-head":
					br.detailHead(u, item.Detail)
				case "steer":
					br.steerRow(u, item.Detail)
				case "head":
					ui.Column().Style(s.Width(s.Fill),
						s.Padding(style.Pad(spaceXL, 0, spaceMD, 0)),
					).Children(func() {
						if item.Action != "" {
							br.sectionHeadAction(item.Head, item.Action,
								func() {
									u.boardGraphOpen = !u.boardGraphOpen
									br.hostCtx.Invalidate()
								})
						} else {
							br.sectionHead(item.Head)
						}
					})
				case "step":
					br.stepRow(u, item.Step, item.Narrow)
				case "node":
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						taskNodeRow(tk, item.Node, item.NodeMeta)
						if item.GraphOpen {
							taskNodeDetailRows(tk, item.Node)
						}
						rkit.Divider(tk)
					})
				case "sub":
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						br.subagentRow(u, item.Sub)
						rkit.Divider(tk)
					})
				case "compact":
					br.compactRow(u, item.Compact)
				case "more":
					br.moreRow(u, item.MoreLabel)
				}
			})
	})
}

// detailHead 是选中会话头行:标题+模式+留言纠偏/打开会话,
// 下一行 meta 合并单行省略。
func (br *boardBridge) detailHead(u *UI, d boardDetailHead) {
	tk := br.Tk
	headOf := func() boardDetailHead {
		if snap := br.Snap.Get(); snap != nil && snap.Detail != nil {
			dd := snap.Detail
			return boardDetailHead{
				SessionID: dd.SessionID, Title: dd.Title, Mode: dd.Mode,
				Meta: dd.Meta, Running: dd.Running, SteerOpen: dd.SteerOpen,
			}
		}
		return d
	}
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Padding(style.Pad(0, 0, spaceMD, 0))).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center), s.Wrap(true)).Children(func() {
			titleEl := ui.Text(func() string { return headOf().Title }).Style(s.FontSize(fontTitle), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if t := headOf().Title; t != "" {
				titleEl.Tooltip(t)
			}
			ui.Text(func() string { return headOf().Mode }).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			ui.Spacer()
			// 留言钮只随运行/展开态小范围重建,不随逐秒 meta。
			ui.DynamicOn(func() string {
				h := headOf()
				return strconv.FormatBool(h.Running) + strconv.FormatBool(h.SteerOpen)
			}, func(string) {
				h := headOf()
				if h.Running {
					label := "留言纠偏"
					if h.SteerOpen {
						label = "收起"
					}
					rkit.Button(tk, label, rkit.BtnOutline, func() {
						if u.boardSteerSession == d.SessionID {
							u.boardSteerSession = 0
						} else {
							u.boardSteerSession = d.SessionID
							u.boardSteerText = ""
						}
						br.hostCtx.Invalidate()
					})
				}
			})
			rkit.Button(tk, "打开会话", rkit.BtnOutline, func() {
				u.SelectConversation(d.SessionID)
				br.hostCtx.Invalidate()
			})
		})
		metaEl := ui.Text(func() string { return headOf().Meta }).Style(s.FontSize(fontCaption), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		if m := headOf().Meta; m != "" {
			metaEl.Tooltip(m)
		}
	})
}

// subagentRow 是看板子代理紧凑行(设计稿):点+名称+步数/
// 工具/用时同行,结论首句第二行截断,右侧「子会话 ›」
// (抽屉覆盖看板,关闭回看板)。
func (br *boardBridge) subagentRow(u *UI, sub SubagentView) {
	subagentCompactRow(br.Tk, sub, func() {
		u.openTaskModalByView(sub)
		br.hostCtx.Invalidate()
	})
}

func (br *boardBridge) steerRow(u *UI, d boardDetailHead) {
	tk := br.Tk
	draft := ui.NewSignal(u.boardSteerText)
	submit := func() {
		text := strings.TrimSpace(u.boardSteerText)
		if text == "" {
			hostui.ShowToast(br.hostCtx, hostui.ToastProps{
				Title: "留言为空，未注入", Type: hostui.ToastInfo})
			return
		}
		if err := u.App.InsertContext(d.SessionID, "【看板留言】"+text, "看板"); err != nil {
			hostui.ShowToast(br.hostCtx, hostui.ToastProps{
				Title: "注入失败", Description: err.Error(), Type: hostui.ToastError})
			return
		}
		u.boardSteerText = ""
		u.boardSteerSession = 0
		hostui.ShowToast(br.hostCtx, hostui.ToastProps{
			Title: "已注入,下一步生效", Type: hostui.ToastSuccess})
		br.hostCtx.Invalidate()
	}
	ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
		// Enter 注入与主输入区肌肉记忆一致;行项目只带
		// SessionID,逐秒刷新不重建本行丢焦点。
		rkit.InputSubmit(tk, draft, "看板留言", "给正在跑的回合留言纠偏…（Enter 注入）", func() {
			u.boardSteerText = draft.Peek()
		}, submit)
		rkit.Button(tk, "注入", rkit.BtnPrimary, submit)
	})
}

// stepRow 是计划步骤单行行式(设计稿完成卡改单行,去卡片化):
// ✓/状态点+id+标题省略+契约引用(窄窗隐藏)+证据 ›;
// 验收/证据页内展开,不弹窗。
func (br *boardBridge) stepRow(u *UI, step boardStep, narrow bool) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 1, 0)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		})).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill), s.PaddingY(spaceMD)).Children(func() {
			switch step.Status {
			case "completed":
				ui.Icon(lucide.Check()).Style(s.Width(14), s.Height(14),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Success
					}))
			case "in_progress":
				rowDot(tk, rowToneAmber)
			case "blocked":
				rowDot(tk, rowToneError)
			default:
				rowDot(tk, rowToneGray)
			}
			if step.ID != "" {
				ui.Text(step.ID).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
			ui.Text(step.Content).Style(s.FontSize(13),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if step.BriefRefs != "" && !narrow {
				ui.Text(step.BriefRefs).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
			if step.Acceptance != "" || step.Evidence != "" {
				label, text := "展开证据", "证据 ›"
				if step.Open {
					label, text = "收起证据", "收起 ‹"
				}
				textAction(tk, label, text, func() {
					if u.boardStepOpen == nil {
						u.boardStepOpen = map[string]bool{}
					}
					u.boardStepOpen[step.Key] = !step.Open
					br.hostCtx.Invalidate()
				})
			}
		})
		if step.Open {
			if step.Acceptance != "" {
				br.stepDetail("验收", step.Acceptance)
			}
			if step.Evidence != "" {
				br.stepDetail("证据", step.Evidence)
			}
		}
	})
}

func (br *boardBridge) stepDetail(label, text string) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceLG)).Children(func() {
		ui.Text(label).Style(s.FontSize(fontCaption), s.SingleLine(true), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Text(text).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
			s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	})
}

// moreRow 是紧凑会话展开/收起行:发丝线分隔行式,不做卡片。
func (br *boardBridge) moreRow(u *UI, label string) {
	tk := br.Tk
	rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(func() {
		u.boardShowAll = !u.boardShowAll
		br.hostCtx.Invalidate()
	}).Style(
		s.Direction(s.Horizontal), s.Width(s.Fill), s.Align(s.Center),
		s.Padding(style.Pad(spaceLG, spaceXS)),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 1, 0)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid),
				s.Hover(s.Background(design.HoverSurface(t))))
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(fontLabel), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		ui.Spacer()
		ui.Icon(lucide.ChevronRight()).Style(s.Width(14), s.Height(14),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	})
}

func (br *boardBridge) compactRows(u *UI, snap *boardSnapshot) {
	tk := br.Tk
	rows := snap.Others
	shown := rows
	if !snap.ShowAll && len(rows) > 4 {
		shown = rows[:4]
	}
	for _, row := range shown {
		br.compactRow(u, row)
	}
	if len(rows) > 4 {
		label := fmt.Sprintf("展开其余 %d 个会话", len(rows)-4)
		if snap.ShowAll {
			label = "收起"
		}
		rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(func() {
			u.boardShowAll = !u.boardShowAll
			br.hostCtx.Invalidate()
		}).Style(
			s.Direction(s.Horizontal), s.Width(s.Fill), s.Align(s.Center),
			s.Padding(style.Pad(spaceLG, spaceXL)), s.Radius(radiusCard),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgContainer),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.Hover(s.Background(t.FillTertiary)))
			}),
		).Children(func() {
			ui.Text(label).Style(s.FontSize(fontLabel), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			ui.Spacer()
			ui.Icon(lucide.ChevronRight()).Style(s.Width(14), s.Height(14),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
	}
}

// compactRow 是其他会话紧凑行:发丝线分隔行式去卡片
// (UI v2 批2),点+标题/摘要+meta+打开。
func (br *boardBridge) compactRow(u *UI, row boardCompact) {
	tk := br.Tk
	ui.Row().Style(
		s.Gap(spaceXL), s.Align(s.Center), s.Width(s.Fill),
		s.Padding(style.Pad(spaceLG, spaceXS)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 1, 0)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		br.dot(row.Dot, 7)
		// 标题/摘要/meta 整区可点打开会话,不只右侧「打开」
		// 钮(UED 批5,M9 死区);截断文本 tooltip 看全文。
		rkit.FocusRing(ui.ButtonBase()).
			Label("打开会话 "+row.Title).Tooltip(row.Title).
			OnClick(func() {
				u.SelectConversation(row.SessionID)
				br.hostCtx.Invalidate()
			}).Style(
			s.Grow(1), s.MinWidth(0), s.Radius(6),
			s.Cursor(s.CursorPointer), s.Padding(style.Pad(spaceSM, spaceSM)),
			s.Dynamic(func() s.Attr {
				return s.Hover(s.Background(tk.Get().FillTertiary))
			})).Children(func() {
			ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill)).Children(func() {
				ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
					ui.Text(row.Title).Tooltip(row.Title).Style(s.FontSize(fontLabel),
						s.FontWeight(s.Weight(600)), s.SingleLine(true), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					ui.Text(row.Summary).Tooltip(row.Summary).Style(s.FontSize(fontCaption),
						s.SingleLine(true), s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				})
				ui.Text(row.Meta).Tooltip(row.Meta).Style(s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
		})
		rkit.Button(tk, "打开", rkit.BtnOutline, func() {
			u.SelectConversation(row.SessionID)
			br.hostCtx.Invalidate()
		})
	})
}
