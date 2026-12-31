package ui

// 对话消息流真保留式(批 E 第五轮):消息行进 ui.List 虚拟化
// (卡顿修复批5,键=消息 id),只挂载视口±overscan 行——旧口径
// 尾部 300 行窗口+「显示更早」逐页展开无上限不回缩,300 行
// 全量建节点。现全量行进快照(行缓存指针命中,折算廉价),
// List 只建可见行;带待操作 A2UI/流式行经 Keep 常驻挂载,
// 滚出视口不丢表单状态。流式尾段正文走信号(markdown
// Stream 增量揭示),增量只更新信号不重跑行。宿主帧只折算
// 快照推送,动作回调宿主原有方法写回宿主状态。

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// partSnap 是一轮回答里一个内容块的快照。
type partSnap struct {
	Kind       int
	Index      int
	Text       string
	Detail     string
	ToolID     string
	Open       bool
	StreamTail bool
}

// compactSnap 是摘要卡的快照。
type compactSnap struct {
	State         string
	Title         string
	Text          string
	Open          bool
	CanOriginal   bool
	OriginalCount int
	Original      []string
}

// continueSnap 是统一继续行的快照。
type continueSnap struct {
	Kind         string
	Detail       string
	Label        string
	DismissLabel string
	Degraded     bool
	Busy         bool
}

// messageSnap 是一条消息行的全部展示数据(行项目)。
type messageSnap struct {
	ID    int
	Label string
	// Mode: user/compact/robot/collapsed/body。
	Mode           string
	UserName       string
	AssistantName  string
	TimeLabel      string
	Streaming      bool
	StreamingLabel string
	BotIcon        string
	BotColor       string
	HasBot         bool

	Text       string
	StreamTail bool
	// RouteNote 是用户发送记录投影行的去向标记(已插话
	// 当前轮/发给子代理「x」·已送达/排队中…),气泡时间
	// 行旁展示;真 RoleUser 消息为空。
	RouteNote string
	Images    []imageSnap
	Parts     []partSnap
	Tools     []toolSnap

	ProcessLabel string
	ProcessTone  int // 0 灰/1 琥珀/2 红
	ProcessIcon  string
	ProcessOpen  bool
	FinalText    string
	HasFinal     bool
	TailLoading  bool
	SpinOnly     bool

	Ack         string
	BubbleLines []string
	StatusLabel string
	Report      *reportSnap
	// NoticeLabel 是机器人轮次失败/无产出的极简一行(详情在
	// 轮次详情弹窗);正常完成为空。
	NoticeLabel string

	Compact    *compactSnap
	AgentCheck *foldSnap
	Continue   *continueSnap
	RetryLabel string

	FooterSlot string
	// A2UISig 是本轮待内联渲染 A2UI 界面的 id 签名,随快照下发
	// 让 DynamicOn 感知 pending 出现/消失(直接读 App 不会被 br.Snap 通知)。
	A2UISig     string
	ShowActions bool
	// 复制正文不进快照(批2:长文进快照让等值判定每帧深扫),
	// 复制动作按行 ID 回查消息原文。
	// Confirm 是动作行内联确认态:"regen"/"delete"/""。
	Confirm string
}

type transcriptSnapshot struct {
	SessionID  int
	Empty      bool
	EmptyTitle string
	EmptyDesc  string
	// Rows 是行指针:未变行跨帧同一指针(行缓存),桥等值与
	// ui.For 复用都走指针比较。
	Rows []*messageSnap
}

type transcriptBridge struct {
	*rkit.Bridge[transcriptSnapshot]
	hostCtx *hostui.Context
	// list 是虚拟化消息列表元素(批5):回到底部/摘要定位/
	// scrollAway 判定走它,不再有 ScrollState。
	list        *ui.ListElement[*messageSnap, int]
	streamSrc   *ui.Signal[string]
	streamDone  *ui.Signal[bool]
	rowBuilds   int
	changeCache map[string]toolChangeCacheEntry
	// rowCache/sentCache 是消息行/UserSent 投影行缓存(批2)。
	rowCache  map[*app.Message]*rowCacheEntry
	sentCache map[sentKey]*sentCacheEntry
}

func (u *UI) transcriptBridge() *transcriptBridge {
	if u.transcriptRetained == nil {
		u.transcriptRetained = &transcriptBridge{
			Bridge:      rkit.NewBridge[transcriptSnapshot](),
			streamSrc:   ui.NewSignal(""),
			streamDone:  ui.NewSignal(false),
			changeCache: map[string]toolChangeCacheEntry{},
		}
	}
	return u.transcriptRetained
}

func (br *transcriptBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

// chatInv 给消息区 retained 组件(图片点击等)一个统一的
// 重绘入口:任一已挂载的对话桥的 宿主上下文都可失效本帧。
func (u *UI) chatInv() {
	if u.transcriptRetained != nil {
		u.transcriptRetained.inv()
		return
	}
	if u.chatHeaderRetained != nil {
		u.chatHeaderRetained.inv()
	}
}

// prepareTranscript 折算消息流快照、更新流式信号(视图由
// 对话骨架挂载)。滚动/分页/摘要完成定位语义同旧 旧 List。
func (u *UI) prepareTranscript(c *hostui.Context, tk *theme.Tokens) {
	sess := u.App.Current()
	if sess == nil {
		return
	}
	u.resetListIfSwitched()
	br := u.transcriptBridge()
	br.hostCtx = c
	msgs := sess.Messages
	// 摘要压缩完成:卡从末尾移到顶部、列表骤短,滚到摘要处;
	// 不处理的话滚动偏移还停在旧位置,消息区空白一片。
	for _, m := range msgs {
		if m.Compact != nil && m.Compact.State == app.CompactRunning {
			u.compactWatchID = m.ID
		}
	}
	if u.compactWatchID != 0 && len(msgs) > 0 && msgs[0].ID == u.compactWatchID &&
		msgs[0].Compact != nil && msgs[0].Compact.State == app.CompactDone {
		u.compactWatchID = 0
		if br.list != nil {
			br.list.ScrollTo(0, s.Start)
		}
	}
	snap, streamText, streaming := u.transcriptSnapshotOf(c, sess)
	if br.streamSrc.Peek() != streamText {
		br.streamSrc.Set(streamText)
	}
	if br.streamDone.Peek() == streaming {
		br.streamDone.Set(!streaming)
	}
	if streaming {
		c.MarkSpinnerActive()
	}
	br.Push(snap, tk)
	if u.chatScrollEndPending && br.list != nil {
		// 切换会话:新列表从末尾开始,不带上一条的滚动位置。
		u.chatScrollEndPending = false
		br.list.ScrollToEnd()
	}
	// 「回到底部」只在列表被滚离末尾时出现(批5:List AtEnd
	// 读上一帧布局;FollowEnd 跟随中恒在末尾)。
	u.scrollAway = len(msgs) > 0 && br.list != nil && !br.list.AtEnd()
}

// transcriptSnapshotOf 折算消息流快照:只折分页窗口内的行,
// 流式尾段正文单独返回(走信号,不进快照)。
//
// 用户发送记录(sess.UserSent,插话/steer/续聊/排队等不落
// RoleUser 消息的去向)按 AnchorTurnID 投影成带去向标记
// 的用户行,排在锚点消息行之后、记录原序;行 ID 用负数
// (-记录 id)与真消息避碰撞。分页窗口外锚点不投影(展开
// 更早才出现,不串位到窗口首行);锚点为 0 附尾部。锚点
// 消息已不在会话里(压缩/重新生成/删消息)时:已消费的
// 旧气泡随锚点段一起消失,不附尾部重现(压缩折叠标记
// Folded 同口径);待投递/未送达仍附尾部,气泡不丢、
// 可操作。存量已压缩会话靠已消费判定自愈,不等再压缩。
func (u *UI) transcriptSnapshotOf(c *hostui.Context, sess *app.Session) (
	*transcriptSnapshot, string, bool) {
	msgs := sess.Messages
	snap := &transcriptSnapshot{SessionID: sess.ID}
	ctx := u.newRowFoldCtx(c, sess)
	if len(msgs) == 0 {
		for _, rec := range sess.UserSent {
			if rec.ID > 0 && !rec.Folded &&
				(rec.AnchorTurnID == 0 ||
					!u.App.UserSentConsumed(sess, rec)) {
				snap.Rows = append(snap.Rows,
					u.userSentRowCached(ctx, rec))
			}
		}
		if len(snap.Rows) == 0 {
			snap.Empty = true
			snap.EmptyTitle, snap.EmptyDesc = u.emptyChatText(sess)
		}
		return snap, "", false
	}
	// 批5 虚拟化:全量行进快照,List 只挂载可见行,不再有
	// 300 行窗口/显示更早分页。
	start := 0
	// UserSent 一趟分组(批2:旧口径每行扫全部记录 O(行×记录),
	// 且每帧按全部消息建 allIDs 表)。锚窗口内消息的记录进
	// 对应组;tail 记录(锚点 0/未消费孤儿)并入最新消息组——
	// 同一趟按记录原序追加,尾部与锚最新消息的记录原序合并
	// 不乱序。已消费孤儿(锚点被压缩/删除)与 Folded 记录不
	// 投影,不在尾部重现。allIDs 只在确有窗口外锚点时才建。
	var sentByAnchor map[int][]app.UserSentRecord
	if len(sess.UserSent) > 0 {
		windowIDs := make(map[int]bool, len(msgs)-start)
		for _, m := range msgs[start:] {
			if m != nil {
				windowIDs[m.ID] = true
			}
		}
		lastID := msgs[len(msgs)-1].ID
		var allIDs map[int]bool
		sentByAnchor = map[int][]app.UserSentRecord{}
		for _, rec := range sess.UserSent {
			if rec.ID <= 0 || rec.Folded {
				continue
			}
			switch {
			case windowIDs[rec.AnchorTurnID]:
				sentByAnchor[rec.AnchorTurnID] = append(
					sentByAnchor[rec.AnchorTurnID], rec)
			case rec.AnchorTurnID == 0:
				sentByAnchor[lastID] = append(sentByAnchor[lastID], rec)
			default:
				// 窗口外锚点:锚点还在会话里(更早分页)不投影;
				// 锚点已不在且未消费才附尾部。
				if allIDs == nil {
					allIDs = make(map[int]bool, len(msgs))
					for _, m := range msgs {
						if m != nil {
							allIDs[m.ID] = true
						}
					}
				}
				if !allIDs[rec.AnchorTurnID] &&
					!u.App.UserSentConsumed(sess, rec) {
					sentByAnchor[lastID] = append(
						sentByAnchor[lastID], rec)
				}
			}
		}
	}
	streamText := ""
	streaming := false
	snap.Rows = make([]*messageSnap, 0, len(msgs)-start)
	for i := start; i < len(msgs); i++ {
		m := msgs[i]
		row, tail, isStreaming := u.messageRowOf(ctx, i, m)
		if isStreaming {
			streaming = true
			streamText = tail
		}
		snap.Rows = append(snap.Rows, row)
		for _, rec := range sentByAnchor[m.ID] {
			snap.Rows = append(snap.Rows, u.userSentRowCached(ctx, rec))
		}
	}
	return snap, streamText, streaming
}

func (u *UI) emptyChatText(sess *app.Session) (string, string) {
	bot := u.botForSession(sess)
	title, desc := "开始一次对话", "消息会交给这个工作目录里的机器人进程。"
	if sess != nil && sess.IsSideSession() {
		title = "旁聊"
		desc = "支线对话:不带主会话上下文,不动主线 plan;结论可带回主会话,也可转正或丢弃。"
	} else if bot != nil {
		title = "和 " + bot.Name + " 对话"
		desc = "它运行在 " + u.App.EffectiveWorkspace(bot) + "，第一句话会发到那个进程。"
	}
	return title, desc
}

// foldMessageRow 折算一条消息行(缓存未命中/不可缓存时)。
// 返回流式尾段正文与是否流式。整帧同值量读 ctx 预计算,
// 易变量口径同 overlayRow。
func (u *UI) foldMessageRow(ctx *rowFoldCtx, index int,
	m *app.Message) (*messageSnap, string, bool) {
	sess := ctx.sess
	row := &messageSnap{
		ID: m.ID, Streaming: m.Streaming,
		UserName: ctx.userName, AssistantName: ctx.assistantName,
		TimeLabel: app.RelativeTime(ctx.now, m.At),
	}
	name := row.AssistantName
	if m.Role == app.RoleUser {
		name = row.UserName
	}
	row.Label = name + ": " + app.Clip(m.Text, 80)
	if n := len(m.Tools); n > 0 {
		row.Label = name + "（" + strconv.Itoa(n) + " 个工具）：" +
			app.Clip(m.Text, 80)
	}
	if m.Role == app.RoleUser {
		row.Mode = "user"
		row.Text = m.Text
		row.Images = u.imageSnapsOf(m.Images, 300, 240)
		return row, "", false
	}
	row.HasBot = ctx.hasBot
	row.BotIcon = ctx.botIcon
	row.BotColor = ctx.botColor
	if m.Streaming {
		row.StreamingLabel = ctx.view.streamingLabel()
		if m.Retry != nil {
			row.StreamingLabel = "正在重试"
		}
	}
	streamText := ""
	// 工具快照只折展示需要的:过程折起时不折(只留汇总行)。
	needTools := false
	switch {
	case m.Compact != nil:
		row.Mode = "compact"
		row.Compact = u.compactSnapOf(m)
	case u.robotTurn(sess, m):
		// 批1 极简:对话区只先回复(执行中)/状态一行/结论+
		// 待办+风险;过程/核对/验证/用量不折进对话快照,
		// 全量在轮次详情弹窗按轮次查看。
		row.Mode = "robot"
		row.Ack = strings.TrimSpace(m.Ack)
		row.BubbleLines = ctx.bubbleLines[m.ID]
		if m.Streaming {
			row.StatusLabel = robotStatusLabel(sess, m)
		} else if m.Report != nil {
			row.Report = u.reportSnapOf(ctx, m)
		} else {
			row.FinalText, row.HasFinal = finalTextOf(m)
		}
		if !m.Streaming {
			switch {
			case m.Failed:
				row.NoticeLabel = "本轮失败 · 过程与原因见对话菜单「轮次详情」"
			case m.Report == nil && !row.HasFinal && len(m.Tools) > 0:
				row.NoticeLabel = "本轮无产出 · 过程见对话菜单「轮次详情」"
			}
		}
	case len(m.Parts) > 0 || len(m.Tools) > 0:
		if !m.Streaming && hasCollapsibleProcess(m) {
			row.Mode = "collapsed"
			row.ProcessLabel = processSummaryLabel(m)
			row.ProcessTone, row.ProcessIcon = processToneIcon(m)
			row.ProcessOpen = u.processOpen[m.ID]
			row.FinalText, row.HasFinal = finalTextOf(m)
			needTools = row.ProcessOpen
		} else {
			row.Mode = "body"
			needTools = true
		}
	default:
		row.Mode = "body"
	}
	if needTools {
		br := u.transcriptBridge()
		for _, call := range m.Tools {
			row.Tools = append(row.Tools,
				u.toolSnapOf(m, call, false, br.changeCache))
		}
	}
	// Parts 折算:流式尾段(最后一段文本/思考)正文走信号。
	if row.Mode == "body" || row.ProcessOpen {
		for i, part := range m.Parts {
			ps := partSnap{
				Kind: int(part.Kind), Index: i, Text: part.Text,
				Detail: part.Detail, ToolID: part.ToolID, Open: part.Open,
			}
			if m.Streaming && i == len(m.Parts)-1 &&
				(part.Kind == app.PartText || part.Kind == app.PartReasoning) {
				ps.StreamTail = true
				streamText = part.Text
				ps.Text = ""
			}
			row.Parts = append(row.Parts, ps)
		}
	}
	if row.Mode == "body" && len(m.Parts) == 0 {
		switch {
		case m.Text == "" && m.Streaming && len(m.Tools) == 0:
			row.SpinOnly = true
		case m.Text != "":
			if m.Streaming {
				row.StreamTail = true
				streamText = m.Text
			} else {
				row.Text = m.Text
			}
		}
	}
	if row.Mode == "body" && m.Streaming && m.Retry == nil &&
		!tailReasoning(m) && len(m.Parts) > 0 {
		row.TailLoading = true
	}
	// AGENT 轻核对:异常时一条折叠核对行,正常静默;
	// 机器人轮次走汇报不在此重复(app 层判定)。
	if check := u.App.AgentTurnCheck(sess, m); check != nil {
		tone := reportToneAmber
		if check.Failed {
			tone = reportToneError
		}
		row.AgentCheck = &foldSnap{
			Section: "agent-check", Title: "核对",
			Summary: check.Summary, Tone: tone,
			Open: ctx.checkOpen[m.ID], Lines: check.Lines,
		}
	}
	if plan := u.App.ContinuePlanForSuperseded(sess, m,
		ctx.superseded[index]); plan.Kind != app.ContinueNone {
		row.Continue = &continueSnap{
			Kind: string(plan.Kind), Detail: plan.Detail, Label: plan.Label,
			DismissLabel: plan.DismissLabel, Degraded: plan.Degraded,
			Busy: ctx.busy,
		}
	}
	if m.Retry != nil {
		row.RetryLabel = retryLabelOf(m.Retry)
	}
	row.A2UISig = ctx.a2uiSigs[m.ID]
	// 空 review 不挂载(批5):槽位只有 review-row 时,无回顾
	// 结果/机器人轮次整块不渲染,不逐行建实例(共享 session
	// 后仍省组件挂载与节点)。有第三方 renderer 恒挂载。
	reviewHidden := ctx.slotOnlyReview &&
		(m.Review == nil || app.NormalizeExecMode(m.ExecMode) == app.ExecModeRobot ||
			(app.NormalizeExecMode(m.ExecMode) == "" && ctx.effMode == app.ExecModeRobot))
	if ctx.hasSlot && !m.Streaming && !reviewHidden {
		row.FooterSlot = ctx.slotIDs +
			"\x00" + strconv.Itoa(m.ID) + "\x00" +
			fmt.Sprintf("%v|%s|%s", m.Review, m.ExecMode, sess.Kind)
	}
	row.ShowActions = !m.Streaming && m.Compact == nil
	row.Confirm = u.rowConfirm(sess.ID, m.ID)
	return row, streamText, m.Streaming
}

func finalTextOf(m *app.Message) (string, bool) {
	if idx := lastTextPartIndex(m); idx >= 0 {
		return m.Parts[idx].Text, true
	}
	if len(m.Parts) == 0 && strings.TrimSpace(m.Text) != "" {
		return m.Text, true
	}
	return "", false
}

func processToneIcon(m *app.Message) (int, string) {
	tone, icon := 0, "check-circle"
	if noTurnOutput(m) && m.Report == nil {
		tone, icon = 1, "alert"
	}
	if m.Failed {
		tone, icon = 2, "alert"
	} else if strings.Contains(m.Text, "（已停止生成）") {
		icon = "circle-x"
	}
	return tone, icon
}

func retryLabelOf(r *app.RetryState) string {
	label := fmt.Sprintf("连接中断，正在重试（%d/%d）", r.Attempt, r.Max)
	if reason := strings.TrimSpace(r.Reason); reason != "" {
		label += " · " + app.Clip(reason, 60)
	}
	return label
}

// robotStatusLabel 是对话内执行条一行口径(UI v2 批2
// 状态只报一处):活动/已用时/停止归头部下状态条主报,
// 本行降为入口+计数——只报子代理活跃/排队计数(无子
// 代理时只剩详情入口名),任务计数归浮卡收缩条,不再
// 重复「后台运行中」与任务进度文案。
func robotStatusLabel(sess *app.Session, m *app.Message) string {
	active, queued := 0, 0
	for _, v := range subagentViewsOfMessage(0, m, time.Now()) {
		switch v.Status {
		case SubagentRunning:
			active++
		case SubagentQueued:
			queued++
		}
	}
	var parts []string
	if active > 0 {
		parts = append(parts, fmt.Sprintf("子代理 %d 活跃", active))
	}
	if queued > 0 {
		parts = append(parts, fmt.Sprintf("排队 %d", queued))
	}
	if len(parts) == 0 {
		return "运行详情"
	}
	return strings.Join(parts, " · ")
}

func (u *UI) compactSnapOf(m *app.Message) *compactSnap {
	info := m.Compact
	if info == nil {
		return nil
	}
	snap := &compactSnap{
		State: info.State, Text: m.Text, Open: u.compactOpen[m.ID],
	}
	switch info.State {
	case app.CompactRunning:
		snap.Title = fmt.Sprintf(
			"摘要（压缩当前会话）生成中：将把较早 %d 条替换为摘要，保留最近 %d 条原文与 plan/契约；生成成功前原文不动",
			info.OriginalCount, info.KeptCount)
	case app.CompactDone:
		snap.Title = fmt.Sprintf(
			"已压缩：较早 %d 条 → 摘要 · 保留最近 %d 条原文 · plan/契约未动",
			info.OriginalCount, info.KeptCount)
		snap.CanOriginal = len(info.Original) > 0
		snap.OriginalCount = len(info.Original)
		if snap.Open {
			for _, orig := range info.Original {
				if orig == nil {
					continue
				}
				role := "助手"
				if orig.Role == app.RoleUser {
					role = "用户"
				}
				text := strings.TrimSpace(orig.Text)
				if orig.Report != nil &&
					strings.TrimSpace(orig.Report.Conclusion) != "" {
					text = strings.TrimSpace(orig.Report.Conclusion)
				}
				if text == "" {
					text = "（无正文）"
				}
				snap.Original = append(snap.Original,
					role+"："+app.Clip(text, 600))
			}
		}
	default:
		snap.Title = "摘要压缩失败，原文未改动"
		if info.Error != "" {
			snap.Title += "：" + info.Error
		}
	}
	return snap
}

// --- 宿主状态写回(动作回调) ---

func (u *UI) messageByID(id int) (*app.Session, *app.Message) {
	sess := u.App.Current()
	if sess == nil {
		return nil, nil
	}
	for _, m := range sess.Messages {
		if m.ID == id {
			return sess, m
		}
	}
	return sess, nil
}

// holdChatPlace 展开/收起行内折叠时让对话 List 停在原地
// (批5 虚拟化):FollowEnd 否则把末尾行长高当新内容跟到底,
// 被点的展开/收起按钮滚出视口。滚回末尾后自动恢复跟随。
func (u *UI) holdChatPlace() {
	if u.transcriptRetained != nil && u.transcriptRetained.list != nil {
		u.transcriptRetained.list.HoldPlace()
	}
}

func (u *UI) toggleToolOpen(msgID int, toolID, toolName string) {
	u.holdChatPlace()
	_, m := u.messageByID(msgID)
	if m == nil {
		return
	}
	for _, call := range m.Tools {
		if call.ID == toolID && (toolID != "" || call.Name == toolName) {
			call.Open = !call.Open
			return
		}
	}
}

func (u *UI) togglePartOpen(msgID, index int) {
	u.holdChatPlace()
	_, m := u.messageByID(msgID)
	if m == nil || index < 0 || index >= len(m.Parts) {
		return
	}
	m.Parts[index].Open = !m.Parts[index].Open
}

func (u *UI) toggleProcessOpen(msgID int) {
	u.holdChatPlace()
	if u.processOpen == nil {
		u.processOpen = map[int]bool{}
	}
	u.processOpen[msgID] = !u.processOpen[msgID]
}

func (u *UI) toggleReportOpen(msgID int, section string) {
	u.holdChatPlace()
	if u.reportOpen == nil {
		u.reportOpen = map[string]bool{}
	}
	key := fmt.Sprintf("%d:%s", msgID, section)
	u.reportOpen[key] = !u.reportOpen[key]
}

func (u *UI) openTaskModalFromTool(msgID int, toolID string) {
	sess, m := u.messageByID(msgID)
	if sess == nil || m == nil {
		return
	}
	for _, call := range m.Tools {
		if call.ID == toolID {
			// 排队中 details 还没回来也开弹窗:头部状态/身份
			// 读投影(参数认人),过程区明示等待启动。坐标认
			// 消息所属会话,不认当前活跃会话(同 call id
			// 跨会话撞号时活跃会话坐标会串到别人的卡)。
			u.openTaskModal(sess.ID, m.ID, call.ID)
			return
		}
	}
}

// --- retained 视图 ---

func (br *transcriptBridge) view(u *UI) {
	br.Builds++
	tk := br.Tk
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	).Children(func() {
		// 顶部浮卡避让(批5):固定 spacer 占位,List 视口在其
		// 下——旧口径内边距在滚动内容里,内容会滚到浮卡下;
		// 现内容不进浮卡区,FollowEnd 不受影响。
		ui.Box().Style(s.Width(s.Fill), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				top := float32(space2XL) + floatTopInset(u.statusCardsBridge().Snap.Get())
				return s.Height(top)
			}))
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.Empty
		}, func() {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
				s.Justify(s.Center),
				s.Padding(style.Pad(0, space3XL, spaceLG, space3XL)),
			).Children(func() {
				ui.DynamicOn(func() string {
					v := br.Snap.Get()
					if v == nil {
						return ""
					}
					return strconv.Itoa(v.SessionID) + "\x00" + v.EmptyTitle + "\x00" + v.EmptyDesc
				}, func(string) {
					rkit.EmptyState(tk, lucide.MessageSquare(),
						br.snapTitle(), br.snapDesc(), nil)
				})
			})
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v == nil || !v.Empty
		}, func() {
			list := ui.List(func() []*messageSnap {
				if v := br.Snap.Get(); v != nil {
					return v.Rows
				}
				return nil
			}, func(row *messageSnap) int { return row.ID },
				func(row *messageSnap, _ ui.ListRow) {
					br.rowBuilds++
					br.messageRowRetained(u, *row)
				})
			list.FollowEnd().EstimatedRowHeight(120).Overscan(4)
			// Keep:待操作 A2UI 表单与流式行滚出视口也常驻
			// 挂载,表单填写/流式揭示状态不丢;其余行回收。
			list.Keep(func() []int {
				v := br.Snap.Peek()
				if v == nil {
					return nil
				}
				var keep []int
				for i, row := range v.Rows {
					if row.A2UISig != "" || row.Streaming {
						keep = append(keep, i)
					}
				}
				return keep
			})
			// 不设 RowLabel:行内 Row 已带无障碍标签,重复设会双份读出。
			// 行内边距:横向与旧版一致,纵向 spaceSM 充当行间隙
			// (旧 Column Gap),底部 spaceLG 收尾在每行下内边距
			// 之外由末行自然带出。
			list.RowStyle(s.Padding(style.Pad(0, space3XL, spaceSM, space3XL)))
			list.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
				s.Justify(s.End))
			br.list = list
		})
	})
}

func (br *transcriptBridge) snapTitle() string {
	if v := br.Snap.Peek(); v != nil {
		return v.EmptyTitle
	}
	return ""
}

func (br *transcriptBridge) snapDesc() string {
	if v := br.Snap.Peek(); v != nil {
		return v.EmptyDesc
	}
	return ""
}

func (br *transcriptBridge) messageRowRetained(u *UI, row messageSnap) {
	if row.Mode == "user" {
		br.userMessageRetained(u, row)
		return
	}
	br.assistantMessageRetained(u, row)
}

func (br *transcriptBridge) userMessageRetained(u *UI, row messageSnap) {
	tk := br.Tk
	ui.Row().Label(row.Label).Style(s.Justify(s.End),
		s.PaddingY(space10), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.MaxWidth(s.Percent(80)), s.Gap(spaceSM),
			s.Align(s.End), s.Justify(s.Start)).Children(func() {
			u.userImagesRetained(tk, row.Images)
			if strings.TrimSpace(row.Text) != "" {
				ui.Box().Style(
					s.Padding(style.Pad(space10, 14)), s.Radius(12, 12, 4, 12),
					s.Dynamic(func() s.Attr {
						bg, _ := design.UserBubbleSurface(tk.Get())
						return s.Background(bg)
					})).Children(func() {
					ui.Text(row.Text).Style(s.FontSize(14),
						s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
				})
			}
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				ui.Text(row.TimeLabel+" · "+row.UserName).Style(
					s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				// 发送记录投影行去向标记:插话/steer/续聊/
				// 排队气泡在时间行旁明示去向,不与真消息混淆。
				if row.RouteNote != "" {
					ui.Text("· "+row.RouteNote).Style(
						s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				}
				if strings.TrimSpace(row.Text) != "" {
					rkit.IconButton(tk, lucide.Copy(), "复制消息", false, func() {
						if br.hostCtx != nil {
							br.hostCtx.WriteClipboard(row.Text)
							hostui.ShowToast(br.hostCtx, hostui.ToastProps{
								Title: "已复制到剪贴板",
								Type:  hostui.ToastSuccess,
							})
						}
						br.inv()
					})
				}
			})
		})
	})
}

// botBubbleRetained 是机器人回复气泡:左侧灰底无边框(比用户
// 气泡浅一档),圆角与用户气泡同体系、靠外侧一角收小;宽度
// 内容自适应,上限宽窗 78%/窄窗(≤760)94%,随窗口宽度信号
// 动态切换不重建行。
func (br *transcriptBridge) botBubbleRetained(u *UI, content func()) {
	tk := br.Tk
	ui.Box().Style(
		s.AlignSelf(s.Start),
		s.Padding(style.Pad(space10, 14)), s.Radius(4, 12, 12, 12),
		s.Dynamic(func() s.Attr {
			maxPct := float32(78)
			if w := u.winWidthSig().Get(); w > 0 && w <= 760 {
				maxPct = 94
			}
			return s.Of(s.MaxWidth(s.Percent(maxPct)),
				s.Background(design.BotBubbleSurface(tk.Get())))
		})).Children(func() {
		ui.Column().Style(s.Gap(spaceMD), s.Justify(s.Start),
			s.MinWidth(0)).Children(content)
	})
}

func (br *transcriptBridge) assistantMessageRetained(u *UI, row messageSnap) {
	tk := br.Tk
	ui.Row().Label(row.Label).Style(s.Gap(spaceXL), s.Align(s.Start),
		s.PaddingY(space10), s.Width(s.Fill)).Children(func() {
		ui.Box().Style(s.PaddingY(spaceSM), s.NoShrink(true)).Children(func() {
			if row.HasBot {
				botAvatarRetained(tk, row.BotIcon, row.BotColor, 30)
			} else {
				tonedIconRetained(tk, lucide.Bot(), 30)
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceMD),
			s.Justify(s.Start)).Children(func() {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Text(row.AssistantName).Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text(row.TimeLabel).Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				if row.Streaming {
					ui.Text(row.StreamingLabel).Style(
						s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				}
			})
			if row.Mode == "compact" {
				br.compactCardRetained(u, row)
			} else {
				// 机器人/AGENT 回复与用户消息同为气泡:左侧灰底
				// 无边框,名字时间在气泡上方,结论/展开/待办在
				// 气泡内,操作行在气泡下方。
				br.botBubbleRetained(u, func() {
					switch row.Mode {
					case "robot":
						br.robotAssistantRetained(u, row)
					case "collapsed":
						br.processSummaryRetained(u, row)
						if row.ProcessOpen {
							br.processBodyRetained(u, row)
						}
						br.finalTextRetained(row)
					default:
						br.messageBodyRetained(u, row)
					}
				})
			}
			// A2UI 直接在主对话该轮气泡下方内联渲染(不弹窗):
			// DynamicOn 订阅 br.Snap 并按本轮最新 A2UISig 重建,入队/提交/取消/超时自动增删;
			// 每个 surface 独立 ViewFuncProps 实例,机器人模式/AGENT 模式均可见。
			if u.Plugins != nil {
				// key 用本行签名(批2:旧口径每行扫全表找自己
				// O(n²));签名变化经行缓存覆写换指针触发本行
				// 重建,新签名随行进来。
				ui.DynamicOn(func() string { return row.A2UISig },
					func(string) {
						if u.Plugins == nil {
							return
						}
						sess, _ := u.messageByID(row.ID)
						if sess == nil {
							return
						}
						u.Plugins.DrawA2UIInlineRetained(sess.BotID, row.ID)
					})
			}
			if row.AgentCheck != nil {
				br.reportFoldRetained(u, row.ID, row.AgentCheck)
			}
			if row.Continue != nil {
				br.continueBannerRetained(u, row)
			}
			if row.RetryLabel != "" {
				br.retryStatusRetained(row.RetryLabel)
			}
			if row.FooterSlot != "" {
				ui.DynamicOn(func() string { return row.FooterSlot },
					func(string) {
						if u.Plugins == nil {
							return
						}
						_, m := u.messageByID(row.ID)
						if m == nil {
							return
						}
						u.Plugins.DrawMessageRetained(
							plugin.SlotMessageRenderer,
							strconv.Itoa(m.ID),
							u.messageRendererProps(m))
					})
			}
			if row.ShowActions {
				br.messageActionsRetained(u, row)
			}
		})
	})
}

func (br *transcriptBridge) finalTextRetained(row messageSnap) {
	if row.HasFinal {
		markdownRetained(br.Tk, row.FinalText,
			markdownProps{Variant: markdownChat})
	}
}

// messageBodyRetained 按真实顺序画一轮全部内容。
func (br *transcriptBridge) messageBodyRetained(u *UI, row messageSnap) {
	tk := br.Tk
	if len(row.Parts) > 0 {
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			for _, part := range row.Parts {
				br.partRetained(u, row, part, false)
			}
			if row.TailLoading {
				ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
					ui.Spinner().Style(s.Width(12), s.Height(12),
						s.NoShrink(true))
					ui.Text("生成中").Style(s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				})
			}
		})
		return
	}
	if len(row.Tools) > 0 {
		ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			for _, tool := range row.Tools {
				br.toolCardRetained(u, row.ID, tool)
			}
		})
	}
	switch {
	case row.SpinOnly:
		ui.Spinner().Style(s.Width(16), s.Height(16), s.NoShrink(true))
	case row.StreamTail:
		markdownStreamRetained(tk, br.streamSrc, br.streamDone,
			markdownProps{Variant: markdownChat})
	case row.Text != "":
		markdownRetained(tk, row.Text,
			markdownProps{Variant: markdownChat})
	}
}

// processBodyRetained 展开一轮过程:工具/思考/中间文字;
// 最终汇报由 finalTextRetained 单独画。
func (br *transcriptBridge) processBodyRetained(u *UI, row messageSnap) {
	if len(row.Parts) == 0 {
		ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			for _, tool := range row.Tools {
				br.toolCardRetained(u, row.ID, tool)
			}
		})
		return
	}
	final := -1
	for i := len(row.Parts) - 1; i >= 0; i-- {
		if row.Parts[i].Kind == int(app.PartText) &&
			strings.TrimSpace(row.Parts[i].Text) != "" {
			final = i
			break
		}
	}
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		for i, part := range row.Parts {
			if i == final {
				continue
			}
			br.partRetained(u, row, part, true)
		}
	})
}

func (br *transcriptBridge) partRetained(u *UI, row messageSnap,
	part partSnap, inProcess bool) {
	tk := br.Tk
	switch app.PartKind(part.Kind) {
	case app.PartTool:
		for _, tool := range row.Tools {
			if tool.ID == part.ToolID {
				br.toolCardRetained(u, row.ID, tool)
				return
			}
		}
	case app.PartContext:
		br.contextInjectionRetained(u, row, part)
	case app.PartText:
		if part.StreamTail {
			markdownStreamRetained(tk, br.streamSrc, br.streamDone,
				markdownProps{Variant: markdownChat})
			return
		}
		if strings.TrimSpace(part.Text) == "" {
			return
		}
		if inProcess {
			ui.Box().Style(s.Padding(style.Pad(0, 0, 0, processIndent)),
				s.Width(s.Fill)).Children(func() {
				markdownRetained(tk, part.Text,
					markdownProps{Variant: markdownChat})
			})
			return
		}
		markdownRetained(tk, part.Text,
			markdownProps{Variant: markdownChat})
	case app.PartReasoning:
		if !part.StreamTail && strings.TrimSpace(part.Text) == "" {
			return
		}
		br.reasoningCardRetained(u, row, part)
	}
}

// reasoningCardRetained 是思考过程行:低对比标题+展开卡片,
// 流式时带 spinner,正文走流式信号。
func (br *transcriptBridge) reasoningCardRetained(u *UI, row messageSnap, part partSnap) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		processRowRetained(tk, "思考过程", lucide.Brain(),
			func(t *theme.Tokens) s.Color { return t.TextTertiary },
			part.Open, func() {
				u.togglePartOpen(row.ID, part.Index)
				br.inv()
			}, func() {
				ui.Text("思考过程").Style(s.FontSize(fontCaption),
					s.FontWeight(s.Weight(500)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				if part.StreamTail {
					ui.Spinner().Style(s.Width(10), s.Height(10),
						s.NoShrink(true))
				}
				ui.Box().Style(s.Grow(1))
			})
		if part.Open {
			ui.Column().Style(s.Width(s.Fill),
				s.Padding(style.Pad(spaceLG, space10, space10, space10)),
				s.Opacity(0.85), s.Radius(6),
				s.Dynamic(func() s.Attr {
					return s.Background(tk.Get().FillTertiary)
				}),
				s.Justify(s.Start)).Children(func() {
				if part.StreamTail {
					markdownStreamRetained(tk, br.streamSrc, br.streamDone,
						markdownProps{
							Variant: markdownChat, FontSize: 12,
						})
				} else {
					markdownRetained(tk, part.Text, markdownProps{
						Variant: markdownChat, FontSize: 12,
					})
				}
			})
		}
	})
}

// contextInjectionRetained 是「上下文注入 · 来源」过程行。
func (br *transcriptBridge) contextInjectionRetained(u *UI, row messageSnap, part partSnap) {
	tk := br.Tk
	label := strings.TrimSpace(part.Text)
	if label == "" {
		label = "用户上下文"
	}
	body := strings.TrimSpace(part.Detail)
	if body == "" {
		body = label
	}
	ui.Column().Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		processRowRetained(tk, "上下文注入 · "+label, lucide.MessageSquare(),
			func(t *theme.Tokens) s.Color { return t.TextTertiary },
			part.Open, func() {
				u.togglePartOpen(row.ID, part.Index)
				br.inv()
			}, func() {
				ui.Text("上下文注入").Style(s.FontSize(fontCaption),
					s.FontWeight(s.Weight(500)), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				ui.Text("· "+label).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		if part.Open {
			ui.Column().Style(s.Width(s.Fill), s.Radius(6),
				s.Dynamic(func() s.Attr {
					return s.Background(tk.Get().FillTertiary)
				}),
				s.Justify(s.Start)).Children(func() {
				ui.ScrollView().Style(s.MaxHeight(320), s.Width(s.Fill),
					s.MinHeight(0)).Children(func() {
					ui.Column().Style(
						s.Padding(style.Pad(spaceLG, space10, space10, space10)),
						s.Gap(spaceMD), s.Width(s.Fill),
						s.Justify(s.Start)).Children(func() {
						ui.Text("插入内容").Style(s.FontSize(fontCaption),
							s.FontWeight(s.Weight(600)),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextTertiary
							}))
						markdownRetained(tk, body, markdownProps{
							Variant: markdownChat, FontSize: 12,
						})
					})
				})
			})
		}
	})
}

// processSummaryRetained 是折起过程后的那一行:结果/耗时/工具数。
func (br *transcriptBridge) processSummaryRetained(u *UI, row messageSnap) {
	tk := br.Tk
	icon := lucide.CheckCircle2()
	switch row.ProcessIcon {
	case "alert":
		icon = lucide.CircleAlert()
	case "circle-x":
		icon = lucide.CircleX()
	}
	tone := func(t *theme.Tokens) s.Color {
		switch row.ProcessTone {
		case 1:
			return t.Warning
		case 2:
			return t.Error
		}
		return t.TextSecondary
	}
	processRowRetained(tk, row.ProcessLabel, icon, tone, row.ProcessOpen,
		func() {
			u.toggleProcessOpen(row.ID)
			br.inv()
		}, func() {
			ui.Text(row.ProcessLabel).Style(s.FontSize(fontCaption),
				s.FontWeight(s.Weight(500)), rkit.Fg(tk, tone))
			ui.Box().Style(s.Grow(1))
		})
}

func (br *transcriptBridge) retryStatusRetained(label string) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
		ui.Spinner().Style(s.Width(12), s.Height(12), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(fontCaption), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
	})
}

// compactCardRetained 是摘要卡:单行 muted 条+摘要正文+
// 查看原文/撤销/重试,单层内联展开不弹窗。
func (br *transcriptBridge) compactCardRetained(u *UI, row messageSnap) {
	tk := br.Tk
	snap := row.Compact
	if snap == nil {
		return
	}
	ui.Column().Style(s.Gap(spaceMD),
		s.Padding(style.Pad(space10, 14)), s.Radius(6), s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainerSecondary),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Icon(lucide.ScrollText()).Style(s.Width(14), s.Height(14),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
			ui.Text(snap.Title).Style(s.FontSize(12), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			if snap.State == app.CompactDone && snap.CanOriginal {
				label := fmt.Sprintf("查看原文（%d 条）", snap.OriginalCount)
				if snap.Open {
					// 原文条数在折叠时未折算,展开态文案不带条数。
					label = "收起原文"
				}
				plainTextButtonRetained(tk, label, func() {
					if u.compactOpen == nil {
						u.compactOpen = map[int]bool{}
					}
					u.compactOpen[row.ID] = !u.compactOpen[row.ID]
					// 摘要卡在列表顶部:展开原文会把卡头顶出视口
					// (FollowEnd 锚着末尾),滚回顶部让卡头与
					// 「撤销压缩」留在眼前。
					if br.list != nil {
						br.list.ScrollTo(0, s.Start)
					}
					br.inv()
				})
				plainTextButtonRetained(tk, "撤销压缩", func() {
					sess, _ := u.messageByID(row.ID)
					if sess == nil || br.hostCtx == nil {
						return
					}
					if err := u.App.UndoCompact(sess.ID, row.ID); err != nil {
						hostui.ShowToast(br.hostCtx, hostui.ToastProps{
							Title: "无法撤销压缩", Description: err.Error(),
							Type: hostui.ToastError,
						})
						return
					}
					hostui.ShowToast(br.hostCtx, hostui.ToastProps{
						Title:       "已撤销压缩",
						Description: "原文已恢复，下一轮按恢复后的记录续接。",
						Type:        hostui.ToastSuccess,
					})
					br.inv()
				})
			}
		})
		if strings.TrimSpace(snap.Text) != "" {
			markdownRetained(tk, snap.Text,
				markdownProps{Variant: markdownChat})
		}
		switch snap.State {
		case app.CompactDone:
			if snap.Open {
				ui.Column().Style(s.Gap(spaceMD),
					s.Padding(style.Pad(spaceMD, spaceLG)), s.Radius(6),
					s.Width(s.Fill),
					s.Dynamic(func() s.Attr {
						return s.Background(design.SelectedSurface(tk.Get()))
					}),
					s.Justify(s.Start)).Children(func() {
					for _, line := range snap.Original {
						ui.Text(line).Style(s.FontSize(12),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextTertiary
							}))
					}
				})
			}
		case app.CompactFailed:
			ui.Row().Children(func() {
				plainTextButtonRetained(tk, "重新压缩", func() {
					sess, _ := u.messageByID(row.ID)
					if sess == nil || br.hostCtx == nil {
						return
					}
					if _, err := u.App.RunCompactCommand(sess.ID); err != nil {
						hostui.ShowToast(br.hostCtx, hostui.ToastProps{
							Title: "无法压缩", Description: err.Error(),
							Type: hostui.ToastError,
						})
					}
					br.inv()
				})
			})
		}
	})
}

// continueBannerRetained 是统一继续行:副文案+一个主按钮+
// 关闭提示;忙碌时只留副文案与关闭。
func (br *transcriptBridge) continueBannerRetained(u *UI, row messageSnap) {
	tk := br.Tk
	plan := row.Continue
	ui.Column().Style(s.Gap(spaceSM), s.PaddingY(spaceSM),
		s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		rkit.Divider(tk)
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
			s.Width(s.Fill)).Children(func() {
			ui.Box().Style(s.PaddingY(5), s.NoShrink(true)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						dot := t.TextTertiary
						switch {
						case app.ContinueKind(plan.Kind) == app.ContinueBlocked:
							dot = t.Error
						case plan.Degraded ||
							app.ContinueKind(plan.Kind) == app.ContinueRecover:
							dot = t.Warning
						}
						return s.Background(dot)
					}))
			})
			ui.Text(plan.Detail).Style(s.FontSize(fontCaption),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			if plan.Label != "" && !plan.Busy {
				rkit.Button(tk, plan.Label, rkit.BtnPrimary, func() {
					sess, _ := u.messageByID(row.ID)
					if sess == nil || br.hostCtx == nil {
						return
					}
					if err := u.App.ExecuteContinue(sess.ID, row.ID); err != nil {
						hostui.ShowToast(br.hostCtx, hostui.ToastProps{
							Title: "无法继续", Description: err.Error(),
							Type: hostui.ToastInfo,
						})
					}
					br.inv()
				})
			}
			if plan.DismissLabel != "" {
				rkit.Button(tk, plan.DismissLabel, rkit.BtnOutline, func() {
					sess, _ := u.messageByID(row.ID)
					if sess == nil {
						return
					}
					u.App.DismissContinue(sess.ID, row.ID)
					br.inv()
				})
			}
		})
	})
}

// messageActionsRetained 是助手消息动作行:复制/重新生成/更多。
// 重新生成与删除消息是不可逆动作:第一次点击只武装内联
// 确认(原地变确认行),点「确认…」才执行,不叠弹窗。
func (br *transcriptBridge) messageActionsRetained(u *UI, row messageSnap) {
	tk := br.Tk
	if row.Confirm != "" {
		text, confirmLabel := "重新生成会丢弃当前回答及后续全部轮次，无法恢复。", "确认重新生成"
		if row.Confirm == "delete" {
			text, confirmLabel = "删除这条消息？无法恢复。", "确认删除消息"
		}
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Text(text).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
			rkit.Button(tk, confirmLabel, rkit.BtnDanger, func() {
				sess, _ := u.messageByID(row.ID)
				u.clearInlineConfirm()
				if sess != nil {
					if row.Confirm == "delete" {
						u.App.DeleteMessage(sess, row.ID)
						if br.hostCtx != nil {
							hostui.ShowToast(br.hostCtx, hostui.ToastProps{
								Title: "消息已删除", Type: hostui.ToastInfo,
							})
						}
					} else {
						u.App.Regenerate(sess)
					}
				}
				br.inv()
			})
			rkit.Button(tk, "取消", rkit.BtnGhost, func() {
				u.clearInlineConfirm()
				br.inv()
			})
		})
		return
	}
	ui.Row().Style(s.Gap(design.SpaceXS), s.Align(s.Center)).Children(func() {
		rkit.IconButton(tk, lucide.Copy(), "复制回复", false, func() {
			if br.hostCtx != nil {
				// 复制正文不进快照(批2),按行 ID 回查原文。
				text := ""
				if _, m := u.messageByID(row.ID); m != nil {
					text = m.Text
				}
				br.hostCtx.WriteClipboard(text)
				hostui.ShowToast(br.hostCtx, hostui.ToastProps{
					Title: "已复制到剪贴板", Type: hostui.ToastSuccess,
				})
			}
			br.inv()
		})
		rkit.IconButton(tk, lucide.RefreshCw(), "重新生成（丢弃当前回答，需确认）", false, func() {
			if sess, _ := u.messageByID(row.ID); sess != nil {
				u.armInlineConfirm(regenConfirmKey(sess.ID, row.ID))
			}
			br.inv()
		})
		menuButtonRetained(u, tk, "更多操作", lucide.Ellipsis(),
			func() []menuItemSnap {
				return []menuItemSnap{{Key: "delete", Label: "删除消息", Danger: true}}
			}, func(key string) {
				if key != "delete" {
					return
				}
				if sess, _ := u.messageByID(row.ID); sess != nil {
					u.armInlineConfirm(deleteMsgConfirmKey(sess.ID, row.ID))
				}
				br.inv()
			})
	})
}
