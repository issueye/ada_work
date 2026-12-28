package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	// 工具图片可能是 BMP/WebP（保存扩展名表里有这两类）：注册解码器
	// 让 image.Decode 真解码，而不是解不出就静默丢图。mygo 1.0 的
	// DecodeBitmap 同理只认 PNG/JPEG/GIF，靠应用导入解码器扩展。
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"

	"ada_mobile/internal/ada"
)

// 富消息解析的内容上限：手机端只展示关键部分，避免长工具输出撑大内存。
const (
	maxToolImages      = 2
	maxToolImageBytes  = 1500 << 10
	maxToolResultRunes = 1200
	maxToolArgsRunes   = 600
)

// toolCallView 是一次工具调用在界面上的状态；字段用信号，结果到达时原地刷新。
type toolCallView struct {
	id   string
	name string
	args string

	status  *ui.Signal[string] // running / ok / error
	summary *ui.Signal[string]
	result  *ui.Signal[string]
	images  *ui.Signal[[]*toolImage]
}

func newToolCallView(ev toolEvent) *toolCallView {
	return &toolCallView{
		id:      ev.ID,
		name:    ev.Name,
		args:    ev.Args,
		status:  ui.NewSignal(ev.Status),
		summary: ui.NewSignal(ev.Summary),
		result:  ui.NewSignal(ev.Result),
		images:  ui.NewSignalFunc[[]*toolImage](ev.Images, nil),
	}
}

// planStep 是计划里的一步；status 是信号，计划刷新时整组替换。
type planStep struct {
	key     string
	content string
	status  *ui.Signal[string]
}

// usageView 是一轮或进行中的用量快照。
type usageView struct {
	Model  string
	Input  int
	Output int
	// Reasoning 是输出里思考占的 token(批 S);0 表示供应商没单独报。
	Reasoning     int
	CacheRead     int
	ContextUsed   int
	ContextWindow int
}

func (u *usageView) percent() int {
	if u == nil || u.ContextWindow <= 0 {
		return 0
	}
	p := u.ContextUsed * 100 / u.ContextWindow
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	return p
}

func (u *usageView) line() string {
	if u == nil {
		return ""
	}
	parts := make([]string, 0, 6)
	if u.Model != "" {
		parts = append(parts, u.Model)
	}
	parts = append(parts, "输入 "+formatTokens(u.Input), "输出 "+formatTokens(u.Output))
	if u.CacheRead > 0 {
		parts = append(parts, "缓存 "+formatTokens(u.CacheRead))
	}
	// 思考占比(批 S):没报不显示,不把「没报」显示成 0%。
	if u.Reasoning > 0 && u.Output > 0 {
		pct := u.Reasoning * 100 / u.Output
		if pct > 100 {
			pct = 100
		}
		parts = append(parts, fmt.Sprintf("思考占输出 %d%%", pct))
	}
	return strings.Join(parts, " · ")
}

// contextLine 是上下文占用文案，与进度条一起显示在第二行。
func (u *usageView) contextLine() string {
	if u == nil || u.ContextWindow <= 0 {
		return ""
	}
	return fmt.Sprintf("上下文 %d%%", u.percent())
}

func formatTokens(n int) string {
	switch {
	case n >= 1000000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	default:
		return strconv.Itoa(n)
	}
}

// noteView 是助手消息上方的一条过程注记（上下文注入 / 回顾结果）。
type noteView struct {
	key    string
	text   string
	source string // context/injected 的来源标签；同一助手消息内按它去重
}

// chatMessage 是界面里的一条消息；各类内容各自是信号，流式增量只更新对应部分。
type chatMessage struct {
	id     int
	mine   bool
	text   *ui.Signal[string]
	done   *ui.Signal[bool]
	failed *ui.Signal[bool]
	copied *ui.Signal[bool]
	// queued 表示离线待发送的用户气泡；queuedID 对应 outbox 条目，可撤销。
	queued   *ui.Signal[bool]
	queuedID string

	reasoning *ui.Signal[string]
	// interrupted 表示断线/断开时这一轮还没结束，被收尾成已中断（区别于发送失败）。
	interrupted *ui.Signal[bool]

	// blocks 保留真实的事件顺序：一个步骤的思考结束后跟工具，下一步又可能
	// 再思考；只把思考聚成一条字符串会让所有思考跑到工具前面并合成一块。
	blocks   *ui.Signal[[]*chatBlock]
	blockSeq int

	tools     *ui.Signal[[]*toolCallView]
	toolsOpen *ui.Signal[string]

	planShown *ui.Signal[bool]
	planTitle *ui.Signal[string]
	planSteps *ui.Signal[[]*planStep]
	planOpen  *ui.Signal[bool]
	// planAutoCollapsed 记录计划全部完成时已自动收起过一次；
	// 用户手动展开后不被后续同状态更新反复收起，计划重新打开时重置。
	planAutoCollapsed bool

	// processOpen 是一轮结束后的「展开执行过程」开关；默认收起，只显示最终报告。
	processOpen *ui.Signal[bool]

	usage *ui.Signal[*usageView]
	notes *ui.Signal[[]*noteView]
	// report 是网关下发的汇报投影（批 F，只读渲染）：定性/待办/
	// 核对与验证折叠行/用量；reportOpen 记录各折叠行展开态。
	report     *ui.Signal[*control.ReportProjection]
	reportOpen *ui.Signal[map[string]bool]
}

type chatBlock struct {
	key  string
	kind string // "reasoning" | "text" | "tool"
	text *ui.Signal[string]
	done *ui.Signal[bool] // 思考块在该步骤结束时置 true
	open *ui.Signal[bool]
	tool *toolCallView
}

func newChatMessage(id int, mine bool, text string, done bool) *chatMessage {
	return &chatMessage{
		id:          id,
		mine:        mine,
		text:        ui.NewSignal(text),
		done:        ui.NewSignal(done),
		failed:      ui.NewSignal(false),
		copied:      ui.NewSignal(false),
		queued:      ui.NewSignal(false),
		reasoning:   ui.NewSignal(""),
		interrupted: ui.NewSignal(false),
		blocks:      ui.NewSignalFunc[[]*chatBlock](nil, nil),
		tools:       ui.NewSignalFunc[[]*toolCallView](nil, nil),
		toolsOpen:   ui.NewSignal(""),
		planShown:   ui.NewSignal(false),
		planTitle:   ui.NewSignal(""),
		planSteps:   ui.NewSignalFunc[[]*planStep](nil, nil),
		planOpen:    ui.NewSignal(true),
		processOpen: ui.NewSignal(false),
		usage:       ui.NewSignal[*usageView](nil),
		notes:       ui.NewSignalFunc[[]*noteView](nil, nil),
		report:      ui.NewSignal[*control.ReportProjection](nil),
		reportOpen:  ui.NewSignalFunc(map[string]bool{}, nil),
	}
}

// chatState 是一个会话的界面状态。按 sessionID 缓存，后台会话也能继续收增量。
type chatState struct {
	sessionID string
	title     *ui.Signal[string]
	// botName 是该会话所属机器人的展示名；多机器人客户端里在聊天页头标出。
	botName   *ui.Signal[string]
	messages  *ui.Signal[[]*chatMessage]
	streaming *ui.Signal[bool]
	draft     *ui.Signal[string]
	loading   *ui.Signal[bool]
	err       *ui.Signal[string]
	// stopping 是「停止」请求进行中态，防重复点击。
	stopping *ui.Signal[bool]
	// scroll 跟踪消息列表位置，驱动「回到底部」按钮显隐与滚动。
	scroll *ui.ScrollState
	// msgLimit 是分页渲染上限：只渲染最近 msgLimit 条消息。
	msgLimit *ui.Signal[int]
	// usageOpen 控制悬浮用量卡展开/收起为一行；metaExpanded 是横屏
	// 摘要条手动展开为完整计划/用量卡的开关。
	usageOpen    *ui.Signal[bool]
	metaExpanded *ui.Signal[bool]
	// notices 是会话级注记（如审批/提问超时取消），在聊天页顶部内联展示、
	// 可手动关闭，不随过程折叠隐藏。
	notices *ui.Signal[[]string]

	nextID        int
	lastAssistant *chatMessage
	lastUserText  string
	noteSeq       int
	// loadGen 用于作废已被更新加载取代的历史回包；pendingLive 暂存历史加载期间到达的实时事件。
	loadGen     int
	pendingLive []control.Update

	// promptInFlight 表示手机自己发起的 Prompt 尚未返回；实时 turn/end 到达时
	// 由 Prompt 返回值统一提示，避免两条完成路径重复通知。
	// promptGen 每次发起/断线收尾/重放历史递增，让断线前迟到的 Prompt 回包不再覆盖新状态。
	promptInFlight   bool
	promptGen        int
	lastNotifiedTurn string
}

func newChatState(id, title string) *chatState {
	return &chatState{
		sessionID:    id,
		title:        ui.NewSignal(title),
		botName:      ui.NewSignal(""),
		messages:     ui.NewSignalFunc[[]*chatMessage](nil, nil),
		streaming:    ui.NewSignal(false),
		draft:        ui.NewSignal(""),
		loading:      ui.NewSignal(false),
		err:          ui.NewSignal(""),
		stopping:     ui.NewSignal(false),
		scroll:       ui.NewScrollState(),
		msgLimit:     ui.NewSignal(messagePageSize),
		usageOpen:    ui.NewSignal(true),
		metaExpanded: ui.NewSignal(false),
		notices:      ui.NewSignalFunc[[]string](nil, nil),
	}
}

// addNotice 追加一条会话注记；相同文案不重复堆叠。
func (st *chatState) addNotice(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	for _, n := range st.notices.Peek() {
		if n == text {
			return
		}
	}
	st.notices.Set(append(append([]string(nil), st.notices.Peek()...), text))
}

func (st *chatState) dismissNotice(text string) {
	kept := make([]string, 0, len(st.notices.Peek()))
	for _, n := range st.notices.Peek() {
		if n != text {
			kept = append(kept, n)
		}
	}
	st.notices.Set(kept)
}

func (st *chatState) appendMessage(m *chatMessage) {
	prev := st.messages.Peek()
	next := make([]*chatMessage, len(prev)+1)
	copy(next, prev)
	next[len(prev)] = m
	st.messages.Set(next)
}

func (st *chatState) addUser(text string) *chatMessage {
	st.nextID++
	st.lastUserText = text
	// 新一轮必须有自己的助手消息；否则历史回放/桌面实时推送会把后续回答
	// 追加到上一轮的 assistant 消息上，既看不出轮次分隔，也清不掉旧 loading。
	st.lastAssistant = nil
	m := newChatMessage(st.nextID, true, text, true)
	st.appendMessage(m)
	return m
}

func (st *chatState) addAssistant(seed string) *chatMessage {
	st.nextID++
	m := newChatMessage(st.nextID, false, seed, seed != "")
	st.appendMessage(m)
	st.lastAssistant = m
	return m
}

// assistant 取当前轮的助手消息；没有就新建一条。
func (st *chatState) assistant() *chatMessage {
	if st.lastAssistant != nil {
		return st.lastAssistant
	}
	return st.addAssistant("")
}

func (m *chatMessage) newBlock(kind string) *chatBlock {
	m.blockSeq++
	return &chatBlock{
		key: fmt.Sprintf("%s-%d", kind, m.blockSeq), kind: kind,
		text: ui.NewSignal(""), done: ui.NewSignal(false), open: ui.NewSignal(false),
	}
}

func (m *chatMessage) appendBlock(b *chatBlock) {
	prev := m.blocks.Peek()
	next := make([]*chatBlock, len(prev)+1)
	copy(next, prev)
	next[len(prev)] = b
	m.blocks.Set(next)
}

// finishReasoning 把已结束步骤的思考块标为完成；新的思考块会在下一段
// reasoning delta 出现时再创建，不会把全轮的思考混成一条。
func (m *chatMessage) finishReasoning() {
	for _, b := range m.blocks.Peek() {
		if b.kind == "reasoning" && !b.done.Peek() {
			b.done.Set(true)
		}
	}
}

// appendReasoningDelta 只续写当前末尾的思考块；被工具/正文/新步骤隔开后
// 另起一块，界面便能看到多个按顺序排列的「思考过程」。
func (m *chatMessage) appendReasoningDelta(text string) {
	m.reasoning.Set(m.reasoning.Peek() + text)
	blocks := m.blocks.Peek()
	if n := len(blocks); n > 0 && blocks[n-1].kind == "reasoning" {
		b := blocks[n-1]
		b.text.Set(b.text.Peek() + text)
		return
	}
	m.finishReasoning()
	b := m.newBlock("reasoning")
	b.text.Set(text)
	m.appendBlock(b)
}

// appendTextDelta 续写当前末尾的正文块；工具/思考隔开的文本另起一块。
// m.text 仍是整轮正文聚合，复制与旧测试继续可用。
func (m *chatMessage) appendTextDelta(text string) {
	m.text.Set(m.text.Peek() + text)
	blocks := m.blocks.Peek()
	if n := len(blocks); n > 0 && blocks[n-1].kind == "text" {
		b := blocks[n-1]
		b.text.Set(b.text.Peek() + text)
		return
	}
	m.finishReasoning()
	b := m.newBlock("text")
	b.text.Set(text)
	m.appendBlock(b)
}

// noteTarget 找过程注记挂载的助手消息：优先当前轮，其次最后一条助手消息。
func (st *chatState) noteTarget() *chatMessage {
	if st.lastAssistant != nil {
		return st.lastAssistant
	}
	msgs := st.messages.Peek()
	for i := len(msgs) - 1; i >= 0; i-- {
		if !msgs[i].mine {
			return msgs[i]
		}
	}
	return st.addAssistant("")
}

func (st *chatState) addNote(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	m := st.noteTarget()
	st.pushNote(m, text, "")
}

// addContextNote 把 agent 每次 llm/request 的上下文注入上报折成一条过程注记。
// 一次用户回合里每走一步工具循环就会再请求一次模型，工具索引因此会重复上报
// 多次；正文本来就在当次请求里，界面只需保留同一来源的一行（与桌面
// App.NoteAgentContext 的同一策略一致）。
func (st *chatState) addContextNote(source string) {
	source = strings.TrimSpace(source)
	if source == "" {
		return
	}
	m := st.noteTarget()
	for _, n := range m.notes.Peek() {
		if n.source == source {
			return
		}
	}
	st.pushNote(m, "已注入上下文 · "+source, source)
}

func (st *chatState) pushNote(m *chatMessage, text, source string) {
	st.noteSeq++
	prev := m.notes.Peek()
	next := make([]*noteView, len(prev)+1)
	copy(next, prev)
	next[len(prev)] = &noteView{key: fmt.Sprintf("n%d", st.noteSeq), text: text, source: source}
	m.notes.Set(next)
}

// applyHistory 把 session.load 的历史事件回放成富消息；复用实时解析器。
// 若历史末尾是尚未 turn/end 的轮次（例如断线重连后服务端仍在跑），保留最后一条
// 助手消息与运行中的工具为进行中状态，让后续实时增量直接续写到同一条消息上。
func (st *chatState) applyHistory(updates []control.Update, reports ...[]control.ReportProjection) {
	st.promptGen++
	st.promptInFlight = false
	st.messages.Set(nil)
	st.nextID = 0
	st.lastAssistant = nil
	st.noteSeq = 0
	turnOpen := false
	for _, u := range updates {
		switch u.Kind {
		case session.TypeUserMessage:
			if text := strings.TrimSpace(client.MessageText(u.Data)); text != "" {
				st.addUser(text)
				st.assistant() // 给接下来这一步的思考/工具/正文落点，也为上下文注记挂载
			}
			continue
		case session.TypeTurnStart:
			turnOpen = true
		case session.TypeTurnEnd:
			turnOpen = false
		}
		st.applyUpdate(u)
	}
	active := st.lastAssistant
	for _, m := range st.messages.Peek() {
		if turnOpen && m == active && !m.mine {
			// 当前仍在跑的轮次：不标完成/中断，也不把运行中的工具改成「未完成」。
			m.done.Set(false)
			m.interrupted.Set(false)
			continue
		}
		m.done.Set(true)
		m.finishReasoning()
		for _, t := range m.tools.Peek() {
			if t.status.Peek() == "running" {
				t.status.Set("error")
				if strings.TrimSpace(t.summary.Peek()) == "" {
					t.summary.Set("未完成")
				}
			}
		}
	}
	// 历史汇报投影先挂再处理进行中末轮(评审低 13):末轮
	// 进行中时整批汇报不能丢,已完成轮次的汇报照常挂回;
	// 进行中轮次本身没有汇报投影,不会被误挂(attachReports
	// 兜底不挂进行中的末条)。
	var exclude *chatMessage
	if turnOpen {
		exclude = active
	}
	for _, list := range reports {
		st.attachReportsExcluding(list, exclude)
	}
	if turnOpen {
		if active == nil {
			st.assistant()
		}
		st.streaming.Set(true)
		return
	}
	st.lastAssistant = nil
	st.streaming.Set(false)
}

// attachReports 把网关下发的汇报投影按轮次序号挂回助手消息
// （批 F）：序号只数轮次助手消息，与桌面 turnOrdinal 同口径；
// 序号对不上（历史形状漂移）时挂到最近一条尚无投影的助手
// 消息，不丢汇报行。重复下发同序号直接覆盖（重拉历史幂等）。
func (st *chatState) attachReports(reports []control.ReportProjection) {
	st.attachReportsExcluding(reports, nil)
}

// attachReportsExcluding 同 attachReports,但兜底挂载不挂
// exclude(历史末轮进行中的助手消息):它的汇报还没生成,
// 序号漂移的旧汇报不能误挂到进行中轮次。
func (st *chatState) attachReportsExcluding(reports []control.ReportProjection, exclude *chatMessage) {
	if len(reports) == 0 {
		return
	}
	var assistants []*chatMessage
	for _, m := range st.messages.Peek() {
		if !m.mine {
			assistants = append(assistants, m)
		}
	}
	for i := range reports {
		p := reports[i]
		var target *chatMessage
		if p.Turn >= 0 && p.Turn < len(assistants) &&
			assistants[p.Turn] != exclude {
			target = assistants[p.Turn]
		} else {
			// 序号直挂也要避开进行中轮(批5):序号漂移时直挂
			// 落点恰是进行中末轮,旧汇报会冒充本轮汇报;落到
			// 兜底挂最近一条尚无投影且非进行中的助手消息。
			for j := len(assistants) - 1; j >= 0; j-- {
				if assistants[j].report.Peek() == nil && assistants[j] != exclude {
					target = assistants[j]
					break
				}
			}
		}
		if target != nil {
			cp := p
			target.report.Set(&cp)
		}
	}
}

// hasInterrupted 报告会话里是否还有被标为「已中断」的助手消息。
func (st *chatState) hasInterrupted() bool {
	for _, m := range st.messages.Peek() {
		if !m.mine && m.interrupted.Peek() {
			return true
		}
	}
	return false
}

// interruptIncomplete 把断线/手动断开时仍处在进行中的轮次收尾：助手消息
// 标为中断（过程摘要显示「已中断」），进行中的工具标成未完成。否则这些消息
// 会一直停在「思考中…」并阻止输入区回到发送态。
func (st *chatState) interruptIncomplete() {
	if st == nil {
		return
	}
	// 作废断线前仍在等待的 Prompt 回调：它随后返回的连接错误不应再覆盖状态。
	st.promptGen++
	if st.streaming.Peek() {
		st.streaming.Set(false)
	}
	if st.promptInFlight {
		st.promptInFlight = false
	}
	for _, m := range st.messages.Peek() {
		if m.mine || m.done.Peek() {
			continue
		}
		// 还没有任何内容的占位消息也会收尾：done 置 true 后由视图显示
		// 「本轮已中断」，不再停在「A哒 正在思考…」。
		m.interrupted.Set(true)
		m.done.Set(true)
		m.finishReasoning()
		for _, t := range m.tools.Peek() {
			if t.status.Peek() == "running" {
				t.status.Set("error")
				if strings.TrimSpace(t.summary.Peek()) == "" {
					t.summary.Set("未完成")
				}
			}
		}
	}
	st.lastAssistant = nil
}

// upsertTool 把一次工具调用/进度/结果合并进当前助手消息。
func (st *chatState) upsertTool(ev toolEvent) {
	m := st.assistant()
	list := m.tools.Peek()
	idx := -1
	for i, t := range list {
		if t.id == ev.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		if ev.ID == "" {
			ev.ID = fmt.Sprintf("tool-%d", len(list)+1)
		}
		if ev.Summary == "" {
			if ev.Status == "running" {
				ev.Summary = "运行中…"
			} else if ev.Status == "ok" {
				ev.Summary = "完成"
			} else {
				ev.Summary = "失败"
			}
		}
		t := newToolCallView(ev)
		next := make([]*toolCallView, len(list)+1)
		copy(next, list)
		next[len(list)] = t
		m.tools.Set(next)
		m.finishReasoning()
		b := m.newBlock("tool")
		b.tool = t
		m.appendBlock(b)
		return
	}
	t := list[idx]
	if ev.Name != "" {
		t.name = ev.Name
	}
	if ev.Args != "" && t.args == "" {
		t.args = ev.Args
	}
	if ev.Status != "" {
		t.status.Set(ev.Status)
	}
	if ev.Summary != "" {
		t.summary.Set(ev.Summary)
	}
	if ev.Result != "" {
		t.result.Set(ev.Result)
	}
	if ev.Images != nil {
		t.images.Set(ev.Images)
	}
}

// applyUpdate 把一条 control.Update 落到会话消息上。
func (st *chatState) applyUpdate(u control.Update) {
	switch u.Kind {
	case session.TypeUserMessage:
		// 桌面端自己发起的消息经聚合网关实时推来；手机自己发的那条已在输入
		// 时加到本地消息里，网关的 forwardChildUpdate 已过滤它的回显。
		if text := strings.TrimSpace(client.MessageText(u.Data)); text != "" {
			st.addUser(text)
			st.assistant()
			// 桌面端发起/继续的轮次同样进入生成态：页头显示「正在回复…」、
			// 输入区换成「停止」，首页该会话显示「生成中」。
			if !st.streaming.Peek() {
				st.streaming.Set(true)
			}
		}
	case session.TypeTurnStart:
		// 桌面端发起一轮：即使还没收到 user/message，也先标出正在生成。
		if !st.streaming.Peek() {
			st.streaming.Set(true)
		}
	case session.TypeTurnEnd:
		// 桌面端实时推来的轮次结束也是完成态：清掉「思考中…」/loading 状态。
		if m := st.lastAssistant; m != nil {
			m.done.Set(true)
			m.finishReasoning()
		}
		st.streaming.Set(false)
		st.stopping.Set(false)
	case control.UpdateAssistantDelta:
		text := client.DeltaText(u.Data)
		if text == "" {
			return
		}
		m := st.assistant()
		m.appendTextDelta(text)
	case control.UpdateAssistantReasoning:
		text := client.DeltaText(u.Data)
		if text == "" {
			return
		}
		m := st.assistant()
		m.appendReasoningDelta(text)
	case session.TypeAssistantMessage:
		m := st.assistant()
		// JSONL 的完整 assistant/message 带 reasoning 内容而不会带 reasoning
		// 增量；历史回放靠它还原思考块。实时若已收到同段 reasoning delta，
		// m.reasoning 已包含该段，这里不能重复追加。
		if reasoning := strings.TrimSpace(client.MessageReasoning(u.Data)); reasoning != "" {
			duplicate := false
			for _, b := range m.blocks.Peek() {
				if b.kind == "reasoning" && strings.TrimSpace(b.text.Peek()) == reasoning {
					duplicate = true
					break
				}
			}
			if !duplicate {
				m.appendReasoningDelta(reasoning)
			}
		}
		text := client.MessageText(u.Data)
		if strings.TrimSpace(text) == "" {
			return
		}
		cur := m.text.Peek()
		switch {
		case strings.TrimSpace(cur) == "":
			m.appendTextDelta(text)
		case cur == text || strings.Contains(cur, text):
			// 已由流式增量覆盖或重复事件，不重复追加。
		default:
			m.appendTextDelta(text)
		}
	case session.TypeToolCall:
		if ev, ok := parseToolCall(u.Data); ok {
			st.upsertTool(ev)
		}
	case session.TypeToolResult:
		if ev, ok := parseToolResult(u.Data, false); ok {
			st.upsertTool(ev)
		}
	case control.UpdateToolProgress:
		if ev, ok := parseToolResult(u.Data, true); ok {
			st.upsertTool(ev)
		}
	case control.UpdateUsage:
		if uv := parseUsage(u.Data); uv != nil {
			st.assistant().usage.Set(uv)
		}
	case control.UpdateContext:
		var in control.ContextInjected
		if json.Unmarshal(u.Data, &in) == nil {
			st.addContextNote(in.Source)
		}
	case control.UpdateReview:
		var rv struct {
			Action  string `json:"action"`
			Written int    `json:"written"`
			Reason  string `json:"reason"`
		}
		if json.Unmarshal(u.Data, &rv) == nil && strings.TrimSpace(rv.Action) != "" {
			if rv.Action == "remember" {
				st.addNote(fmt.Sprintf("回顾：记住 %d 条", rv.Written))
			} else {
				note := "回顾：跳过"
				if r := strings.TrimSpace(rv.Reason); r != "" {
					note += "（" + clipRunes(r, 24) + "）"
				}
				st.addNote(note)
			}
		}
	case control.UpdateReportProjection:
		// 移动端自己发起的轮次收尾后网关实时补的汇报投影（批 F）：
		// 挂到本轮助手消息；历史重拉时 Reports 会再覆盖同一份。
		var p control.ReportProjection
		if json.Unmarshal(u.Data, &p) == nil {
			// 下一轮已在流式时,迟到的上一轮汇报不直挂/兜底
			// 到进行中轮(批5)。
			var exclude *chatMessage
			if st.streaming.Peek() {
				exclude = st.lastAssistant
			}
			st.attachReportsExcluding([]control.ReportProjection{p}, exclude)
		}
	case planseam.EventUpdated:
		if p, ok := parsePlan(u.Data); ok {
			m := st.assistant()
			m.planTitle.Set(p.Title)
			steps := make([]*planStep, 0, len(p.Steps))
			for i, s := range p.Steps {
				steps = append(steps, &planStep{
					key:     fmt.Sprintf("%d-%s-%s", i, s.Status, s.Content),
					content: s.Content,
					status:  ui.NewSignal(s.Status),
				})
			}
			first := !m.planShown.Peek()
			m.planSteps.Set(steps)
			m.planShown.Set(true)
			allDone := len(steps) > 0
			for _, s := range steps {
				if s.status.Peek() != "completed" {
					allDone = false
					break
				}
			}
			switch {
			case allDone && !m.planAutoCollapsed:
				// 计划全部完成自动收起悬浮卡，只留一行标题与进度；
				// 只自动收一次，用户手动展开后不再被同状态更新收起。
				m.planAutoCollapsed = true
				m.planOpen.Set(false)
			case !allDone:
				m.planAutoCollapsed = false
				if first {
					m.planOpen.Set(true)
				}
			}
		}
	}
}

// onUpdate 是传输层回调：落到已打开的会话；桌面新建会话的目录通知直接
// 插入会话列表；未知会话的更新说明目录已过期（桌面端新建/继续了手机还没
// 见过的会话），自动刷新目录而不是丢弃——否则新会话要等手动刷新才出现。
// 历史加载期间到达的实时事件先缓存，等 applyHistory 后再按序回放，避免被快照覆盖丢失。
func (a *app) onUpdate(u control.Update) {
	if u.Kind == "" || u.SessionID == "" {
		return
	}
	if u.Kind == control.UpdateSessionCreated {
		var info control.SessionInfo
		if json.Unmarshal(u.Data, &info) == nil && info.ID != "" {
			a.upsertSessionInfo(info)
		} else {
			a.refreshSessions()
		}
		return
	}
	if st := a.chats[u.SessionID]; st != nil {
		if st.loading.Peek() {
			st.pendingLive = append(st.pendingLive, u)
			return
		}
		a.applyLiveToChat(st, u, true)
		return
	}
	// 目录里也没有这条会话：桌面端刚新建并已开始对话，自动刷新目录让它
	// 出现（refreshSessions 自带防重复合并，流式增量不会刷成请求风暴）。
	known := false
	for _, item := range a.sessions.Peek() {
		if item.ID == u.SessionID {
			known = true
			break
		}
	}
	if !known {
		a.refreshSessions()
	}
}

// applyLiveToChat 应用一条非缓存的实时更新并触发完成通知；allowResync 为 false 时
// （回放加载窗口内暂存的更新）不重复触发 turn/end 重拉，只做幂等通知与状态更新。
func (a *app) applyLiveToChat(st *chatState, u control.Update, allowResync bool) {
	st.applyUpdate(u)
	// 桌面端发起或继续的会话：实时 turn/end 就是移动端能看到的完成边界。
	// 手机自己发起的轮次等待 Prompt 返回的 TurnResult（文本/用量更完整）。
	if u.Kind == session.TypeTurnEnd && !st.promptInFlight && isSuccessfulTurnEnd(u.Data) {
		a.notifyTurnCompleted(st, u.TurnID)
		// 流式轮次里未流完的半段正文不会实时收到整条 assistant/message；结束后静默
		// 重拉一次历史，补齐进入前已流出的前半段与断线期遗漏，保证与桌面端完全一致。
		if allowResync {
			if tr := a.currentTransport(); tr != nil {
				a.loadChatHistory(tr, st)
			}
		}
	}
	if u.Kind == session.TypeTurnEnd {
		// 桌面端轮次结束可能正是离线队列在等的时机。
		a.flushOutbox()
	}
}

// ---- 解析 ----

func clipRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

// oneLine 把多行文本压成一行并裁剪，用于工具摘要。
func oneLine(s string, max int) string {
	return clipRunes(strings.Join(strings.Fields(s), " "), max)
}

type toolEvent struct {
	ID      string
	Name    string
	Args    string
	Status  string
	Summary string
	Result  string
	Images  []*toolImage
}

// parseToolCall 解析 tool/call 载荷(共享解析 + 移动端摘要/截断)。
func parseToolCall(raw json.RawMessage) (toolEvent, bool) {
	ev, ok := client.ParseToolCall(raw)
	if !ok {
		return toolEvent{}, false
	}
	args := client.RawText(ev.Args)
	summary := oneLine(args, 34)
	if summary == "" {
		summary = "运行中…"
	}
	return toolEvent{ID: ev.ID, Name: ev.Name, Args: clipRunes(args, maxToolArgsRunes), Status: "running", Summary: summary}, true
}

// parseToolResult 解析 tool/result 与 tool/progress;inProgress 为真时只取进度摘要。
func parseToolResult(raw json.RawMessage, inProgress bool) (toolEvent, bool) {
	ev, ok := client.ParseToolResult(raw, inProgress)
	if !ok {
		return toolEvent{}, false
	}
	args := clipRunes(client.RawText(ev.Args), maxToolArgsRunes)
	if inProgress {
		summary := oneLine(ev.Text, 40)
		if summary == "" {
			summary = "运行中…"
		}
		return toolEvent{ID: ev.ID, Name: ev.Name, Args: args, Status: "running", Summary: summary}, true
	}
	var images []*toolImage
	for _, block := range ev.Images {
		if len(images) >= maxToolImages {
			break
		}
		if img := decodeImageResource(block.Resource, block.MimeType); img != nil {
			images = append(images, img)
		}
	}
	result := strings.TrimSpace(ev.Text)
	summary := oneLine(result, 38)
	if summary == "" {
		if ev.Status == "ok" {
			summary = "完成"
		} else {
			summary = "失败"
		}
	}
	return toolEvent{
		ID: ev.ID, Name: ev.Name, Args: args, Status: ev.Status,
		Summary: summary, Result: clipRunes(result, maxToolResultRunes), Images: images,
	}, true
}

// decodeImageResource 把图片块的 resource（裸 base64 或 data URL）解码成
// 可展示的位图，并保留原始字节与 mime 供预览保存（不转码）。
func decodeImageResource(resource, mime string) *toolImage {
	resource = strings.TrimSpace(resource)
	if resource == "" {
		return nil
	}
	if strings.HasPrefix(resource, "data:") {
		i := strings.Index(resource, ",")
		if i < 0 {
			return nil
		}
		if mime == "" {
			// data:image/png;base64,.... 取分号前的媒体类型。
			mime = strings.TrimSuffix(strings.TrimPrefix(resource[:i], "data:"), ";base64")
		}
		resource = resource[i+1:]
	}
	data, err := base64.StdEncoding.DecodeString(resource)
	if err != nil || len(data) == 0 || len(data) > maxToolImageBytes {
		return nil
	}
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	if mime == "" && format != "" {
		mime = "image/" + format
	}
	return &toolImage{bmp: ui.NewBitmap(img), data: data, mime: mime}
}

// statusText 是聊天页头的连接状态文案：知道机器人名时带上「机器人名 · 在线/离线」。
func (st *chatState) statusText(state string) string {
	if name := strings.TrimSpace(st.botName.Get()); name != "" {
		return name + " · " + state
	}
	return state
}

// finalTextBlock 返回最后一段非空正文块：过程折叠后只展示它作为最终报告。
func finalTextBlock(m *chatMessage) *chatBlock {
	blocks := m.blocks.Get()
	for i := len(blocks) - 1; i >= 0; i-- {
		b := blocks[i]
		if b.kind == "text" && strings.TrimSpace(b.text.Get()) != "" {
			return b
		}
	}
	return nil
}

// reasoningCount 是这一轮产生过的思考段数（非空思考块）。
func reasoningCount(m *chatMessage) int {
	n := 0
	for _, b := range m.blocks.Get() {
		if b.kind == "reasoning" && strings.TrimSpace(b.text.Get()) != "" {
			n++
		}
	}
	return n
}

// hasCollapsibleProcess 判断这一轮是否有可折起的过程：注记、思考、工具或最终报告之前的
// 中间正文。任务计划已独立悬浮在输入框上方，不单独触发「展开过程」（避免展开后为空）。
func hasCollapsibleProcess(m *chatMessage) bool {
	if len(m.notes.Get()) > 0 || len(m.tools.Get()) > 0 {
		return true
	}
	texts := 0
	for _, b := range m.blocks.Get() {
		switch b.kind {
		case "reasoning":
			if strings.TrimSpace(b.text.Get()) != "" {
				return true
			}
		case "text":
			if strings.TrimSpace(b.text.Get()) != "" {
				texts++
			}
		}
	}
	return texts > 1
}

// processSummaryText 是过程折叠后的一行摘要：状态 + 思考段数 + 工具次数 + 计划进度。
func processSummaryText(m *chatMessage) string {
	label := "已完成"
	if m.failed.Get() || m.interrupted.Get() {
		label = "已中断"
	}
	parts := []string{label}
	if n := reasoningCount(m); n > 0 {
		parts = append(parts, fmt.Sprintf("%d 段思考", n))
	}
	if n := len(m.tools.Get()); n > 0 {
		parts = append(parts, fmt.Sprintf("%d 个工具", n))
	}
	if m.planShown.Get() {
		steps := m.planSteps.Get()
		done := 0
		for _, st := range steps {
			if st.status.Get() == "completed" {
				done++
			}
		}
		parts = append(parts, fmt.Sprintf("计划 %d/%d", done, len(steps)))
	}
	if len(parts) == 1 {
		parts = append(parts, "执行过程")
	}
	return strings.Join(parts, " · ")
}

type planSnapshot struct {
	Title string
	Steps []planStepSnapshot
}

type planStepSnapshot struct {
	Content string
	Status  string
}

func parsePlan(raw json.RawMessage) (planSnapshot, bool) {
	p, err := planseam.Decode(raw)
	if err != nil || len(p.Steps) == 0 {
		return planSnapshot{}, false
	}
	out := planSnapshot{Title: strings.TrimSpace(p.Title), Steps: make([]planStepSnapshot, 0, len(p.Steps))}
	for _, s := range p.Steps {
		status := string(s.Status)
		if status == "" {
			status = "pending"
		}
		out.Steps = append(out.Steps, planStepSnapshot{Content: s.Content, Status: status})
	}
	return out, true
}

func parseUsage(raw json.RawMessage) *usageView {
	var tu control.TurnUsage
	if json.Unmarshal(raw, &tu) != nil {
		return nil
	}
	if tu.InputTokens == 0 && tu.OutputTokens == 0 && tu.CacheRead == 0 && tu.ContextWindow == 0 && tu.Model == "" {
		return nil
	}
	return usageFromTurn(&tu)
}

func usageFromTurn(tu *control.TurnUsage) *usageView {
	if tu == nil {
		return nil
	}
	return &usageView{
		Model:         tu.Model,
		Input:         tu.InputTokens,
		Output:        tu.OutputTokens,
		Reasoning:     tu.ReasoningTokens,
		CacheRead:     tu.CacheRead,
		ContextUsed:   tu.ContextUsed,
		ContextWindow: tu.ContextWindow,
	}
}

// ---- 发送 / 重试 / 取消 / 复制 ----

// draftForSend 返回准备发送的草稿：统一 CRLF、去掉末尾空行，但保留代码块的前导缩进；
// 纯空白草稿返回 ok=false。连接状态与流式互斥由 send 在清空草稿前检查。
func draftForSend(raw string) (string, bool) {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.TrimRight(s, " \t\n")
	if strings.TrimSpace(s) == "" {
		return "", false
	}
	return s, true
}

func (a *app) send() {
	st := a.currentChat.Peek()
	// 生成中不能通过快捷键把草稿发出去；未连接/重连中则进离线队列，
	// 连上后自动按序发送（发送前可撤销）。
	if st == nil || st.streaming.Peek() {
		return
	}
	// 发送前先停听写：已识别的 partial 随草稿一起发，迟到 final 作废，
	// 不在发送后把草稿复活。
	a.stopDictation()
	text, ok := draftForSend(st.draft.Peek())
	if !ok {
		return
	}
	// 新一轮开始自动停止朗读，不与新回复的生成/通知抢声音。
	a.stopSpeech()
	st.draft.Set("")
	a.persistDraft(st) // 已发送/已入队的草稿从落盘表删除，重启后不复活
	tr := a.currentTransport()
	if a.status.Peek() != statusConnected || tr == nil {
		a.enqueueOffline(st, text)
		return
	}
	st.addUser(text)
	a.runPrompt(st, tr, text)
}

// retry 重新发送上一条用户消息；若最后一条助手消息已标失败，先移除它。
func (a *app) retry(st *chatState) {
	if st == nil || st.streaming.Peek() {
		return
	}
	text := st.lastUserText
	if strings.TrimSpace(text) == "" {
		return
	}
	tr := a.currentTransport()
	if a.status.Peek() != statusConnected || tr == nil {
		// 离线重试同样进队列，连上自动发。
		a.enqueueOffline(st, text)
		return
	}
	msgs := st.messages.Peek()
	if n := len(msgs); n > 0 && !msgs[n-1].mine && msgs[n-1].failed.Peek() {
		st.messages.Set(msgs[:n-1])
	}
	a.runPrompt(st, tr, text)
}

func (a *app) runPrompt(st *chatState, tr transport, text string) {
	st.err.Set("")
	st.stopping.Set(false)
	st.streaming.Set(true)
	st.lastAssistant = nil
	st.promptInFlight = true
	st.promptGen++
	gen := st.promptGen
	st.lastNotifiedTurn = ""
	reply := st.addAssistant("")
	go func() {
		res, err := tr.Prompt(context.Background(), st.sessionID, text)
		a.postRun(func() {
			if st.promptGen != gen {
				// 断线收尾、重连回放历史或新一轮已经接管了会话状态；迟到的旧回包直接忽略。
				return
			}
			st.promptInFlight = false
			st.stopping.Set(false)
			if err != nil {
				if isConnDropError(err) || a.currentTransport() != tr {
					// 手机到中继/电脑的 TCP 断了，但电脑端 agent 仍在正常执行这一轮。
					// 这里不显示「发送失败」，也不把消息标红；连接断开流程会自动重连，
					// 重连成功后通过 resyncChats 拉取最新历史恢复正在进行的轮次。
					st.streaming.Set(false)
					reply.done.Set(true)
					reply.finishReasoning()
					st.err.Set("")
					st.lastAssistant = nil
					if a.currentTransport() == tr {
						a.interruptChats()
						// 触发自动重连；若读循环已先触发，定时器里的去重检查会跳过重复拨号。
						if !a.manualClosedLocked() {
							a.scheduleReconnect(1)
						}
					}
					// 连接已断，队列等重连成功后再发，不能往死连接上送。
					a.outboxSending = false
					return
				}
				st.streaming.Set(false)
				reply.done.Set(true)
				reply.finishReasoning()
				msg := ada.ErrorText(err)
				if strings.TrimSpace(reply.text.Peek()) == "" && len(reply.reasoning.Peek()) == 0 && len(reply.tools.Peek()) == 0 {
					reply.appendTextDelta("（发送失败：" + msg + "）")
					reply.failed.Set(true)
				}
				st.err.Set("发送失败: " + msg)
				st.lastAssistant = nil
				a.refreshSessions()
				a.outboxPromptDone()
				return
			}
			st.streaming.Set(false)
			reply.done.Set(true)
			reply.finishReasoning()
			if strings.TrimSpace(reply.text.Peek()) == "" {
				switch {
				case strings.TrimSpace(res.Text) != "":
					reply.appendTextDelta(res.Text)
				case len(reply.tools.Peek()) == 0 && strings.TrimSpace(reply.reasoning.Peek()) == "":
					reply.appendTextDelta("（没有回复内容）")
				}
			}
			if uv := usageFromTurn(res.Usage); uv != nil {
				reply.usage.Set(uv)
			}
			// 成功完成才提示；主动停止或发送失败不当作“已完成”。服务端取消返回
			// StopReason "cancelled"（agent-control），旧版本/其它来源可能是
			// "canceled" 或 "aborted"，三种都按用户中止处理。
			if !turnStoppedByUser(res.StopReason) {
				a.notifyTurnCompleted(st, res.ID)
			}
			st.lastAssistant = nil
			a.refreshSessions()
			a.outboxPromptDone()
		})
	}()
}

// isConnDropError 判断错误是否来自底层连接断开（TCP 被重置/中止/EOF/连接已关闭），
// 而不是 agent 返回的业务失败（参数错误、会话忙、模型报错等）。
func isConnDropError(err error) bool {
	if err == nil {
		return false
	}
	var se *seamerr.Error
	if errors.As(err, &se) {
		if se.Code == seamerr.ErrCanceled && strings.Contains(se.Message, "连接已关闭") {
			return true
		}
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, pat := range []string{
		"read tcp", "write tcp", "software caused connection abort",
		"connection reset by peer", "connection aborted", "broken pipe",
		"use of closed network connection", "连接已关闭",
	} {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}

// cancelTurn 请求停止当前轮次；进行中防重复点击，按钮显示「停止中」。
func (a *app) cancelTurn(st *chatState) {
	if st == nil || !st.streaming.Peek() || st.stopping.Peek() {
		return
	}
	tr := a.currentTransport()
	if tr == nil {
		return
	}
	st.stopping.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := tr.Cancel(ctx, st.sessionID)
		a.postRun(func() {
			st.stopping.Set(false)
			if err != nil {
				st.err.Set("停止失败: " + ada.ErrorText(err))
				return
			}
			a.toast("已请求停止")
		})
	}()
}

// copyMessage 复制助手正文；1.5 秒内按钮文案显示「已复制」。
func (a *app) copyMessage(m *chatMessage) {
	text := strings.TrimSpace(m.text.Peek())
	if text == "" {
		return
	}
	if c := ui.Current(); c != nil {
		c.WriteClipboard(text)
	}
	m.copied.Set(true)
	time.AfterFunc(1500*time.Millisecond, func() {
		a.postRun(func() { m.copied.Set(false) })
	})
}

// copyStartCommand 复制当前连接模式对应的电脑端连接指引。
func (a *app) copyStartCommand() {
	if c := ui.Current(); c != nil {
		c.WriteClipboard(a.startupCommands())
	}
	a.copiedCmd.Set(true)
	time.AfterFunc(1500*time.Millisecond, func() {
		a.postRun(func() { a.copiedCmd.Set(false) })
	})
}

// runeLen 供界面/测试统计思考字数。
func runeLen(s string) int { return utf8.RuneCountInString(s) }
