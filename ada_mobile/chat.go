package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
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
	images  *ui.Signal[[]*ui.Bitmap]
}

func newToolCallView(ev toolEvent) *toolCallView {
	return &toolCallView{
		id:      ev.ID,
		name:    ev.Name,
		args:    ev.Args,
		status:  ui.NewSignal(ev.Status),
		summary: ui.NewSignal(ev.Summary),
		result:  ui.NewSignal(ev.Result),
		images:  ui.NewSignalFunc[[]*ui.Bitmap](ev.Images, nil),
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
	Model         string
	Input         int
	Output        int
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

	reasoning *ui.Signal[string]
	thinkOpen *ui.Signal[bool]

	tools     *ui.Signal[[]*toolCallView]
	toolsOpen *ui.Signal[string]

	planShown *ui.Signal[bool]
	planTitle *ui.Signal[string]
	planSteps *ui.Signal[[]*planStep]
	planOpen  *ui.Signal[bool]

	usage *ui.Signal[*usageView]
	notes *ui.Signal[[]*noteView]
}

func newChatMessage(id int, mine bool, text string, done bool) *chatMessage {
	return &chatMessage{
		id:        id,
		mine:      mine,
		text:      ui.NewSignal(text),
		done:      ui.NewSignal(done),
		failed:    ui.NewSignal(false),
		copied:    ui.NewSignal(false),
		reasoning: ui.NewSignal(""),
		thinkOpen: ui.NewSignal(false),
		tools:     ui.NewSignalFunc[[]*toolCallView](nil, nil),
		toolsOpen: ui.NewSignal(""),
		planShown: ui.NewSignal(false),
		planTitle: ui.NewSignal(""),
		planSteps: ui.NewSignalFunc[[]*planStep](nil, nil),
		planOpen:  ui.NewSignal(true),
		usage:     ui.NewSignal[*usageView](nil),
		notes:     ui.NewSignalFunc[[]*noteView](nil, nil),
	}
}

// chatState 是一个会话的界面状态。按 sessionID 缓存，后台会话也能继续收增量。
type chatState struct {
	sessionID string
	title     *ui.Signal[string]
	messages  *ui.Signal[[]*chatMessage]
	streaming *ui.Signal[bool]
	draft     *ui.Signal[string]
	loading   *ui.Signal[bool]
	err       *ui.Signal[string]

	nextID        int
	lastAssistant *chatMessage
	lastUserText  string
	noteSeq       int
}

func newChatState(id, title string) *chatState {
	return &chatState{
		sessionID: id,
		title:     ui.NewSignal(title),
		messages:  ui.NewSignalFunc[[]*chatMessage](nil, nil),
		streaming: ui.NewSignal(false),
		draft:     ui.NewSignal(""),
		loading:   ui.NewSignal(false),
		err:       ui.NewSignal(""),
	}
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
func (st *chatState) applyHistory(updates []control.Update) {
	st.messages.Set(nil)
	st.nextID = 0
	st.lastAssistant = nil
	st.noteSeq = 0
	for _, u := range updates {
		if u.Kind == session.TypeUserMessage {
			if text := strings.TrimSpace(contentText(u.Data)); text != "" {
				st.addUser(text)
				st.assistant() // 给接下来这一步的思考/工具/正文落点，也为上下文注记挂载
			}
			continue
		}
		st.applyUpdate(u)
	}
	for _, m := range st.messages.Peek() {
		m.done.Set(true)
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
	st.streaming.Set(false)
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
		if text := strings.TrimSpace(contentText(u.Data)); text != "" {
			st.addUser(text)
			st.assistant()
		}
	case session.TypeTurnEnd:
		// 桌面端实时推来的轮次结束也是完成态：清掉「思考中…」/loading 状态。
		if m := st.lastAssistant; m != nil {
			m.done.Set(true)
		}
		st.streaming.Set(false)
	case control.UpdateAssistantDelta:
		text := deltaText(u.Data)
		if text == "" {
			return
		}
		m := st.assistant()
		m.text.Set(m.text.Peek() + text)
	case control.UpdateAssistantReasoning:
		text := deltaText(u.Data)
		if text == "" {
			return
		}
		m := st.assistant()
		m.reasoning.Set(m.reasoning.Peek() + text)
	case session.TypeAssistantMessage:
		text := contentText(u.Data)
		if strings.TrimSpace(text) == "" {
			return
		}
		m := st.assistant()
		cur := m.text.Peek()
		switch {
		case strings.TrimSpace(cur) == "":
			m.text.Set(text)
		case cur == text || strings.Contains(cur, text):
			// 已由流式增量覆盖或重复事件，不重复追加。
		default:
			m.text.Set(cur + text)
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
			if first {
				m.planOpen.Set(true)
			}
		}
	}
}

// onUpdate 是传输层回调：只落到已打开的会话；未知会话忽略。
func (a *app) onUpdate(u control.Update) {
	if u.Kind == "" || u.SessionID == "" {
		return
	}
	if st := a.chats[u.SessionID]; st != nil {
		st.applyUpdate(u)
	}
}

// ---- 解析 ----

func deltaText(raw json.RawMessage) string {
	var p struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &p)
	return p.Text
}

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

type textBlock struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// contentText 从 assistant/user 事件里取文本，兼容 message.content 与 content 两种形状。
func contentText(raw json.RawMessage) string {
	var env struct {
		Message struct {
			Content []textBlock `json:"content"`
		} `json:"message"`
		Content []textBlock `json:"content"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return ""
	}
	blocks := env.Content
	if len(env.Message.Content) > 0 {
		blocks = env.Message.Content
	}
	var b strings.Builder
	for _, blk := range blocks {
		if blk.Kind == "" || blk.Kind == "text" {
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}

// rawText 把任意 JSON 载荷转成显示字符串：字符串原样，对象用 JSON 原文。
func rawText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

type toolEvent struct {
	ID      string
	Name    string
	Args    string
	Status  string
	Summary string
	Result  string
	Images  []*ui.Bitmap
}

// parseToolCall 解析 tool/call 载荷。
func parseToolCall(raw json.RawMessage) (toolEvent, bool) {
	var info struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	}
	if json.Unmarshal(raw, &info) != nil || info.ID == "" {
		return toolEvent{}, false
	}
	name := info.Name
	if name == "" {
		name = info.ID
	}
	args := clipRunes(rawText(info.Args), maxToolArgsRunes)
	summary := oneLine(rawText(info.Args), 34)
	if summary == "" {
		summary = "运行中…"
	}
	return toolEvent{ID: info.ID, Name: name, Args: args, Status: "running", Summary: summary}, true
}

// parseToolResult 解析 tool/result 与 tool/progress；inProgress 为真时只取进度摘要。
func parseToolResult(raw json.RawMessage, inProgress bool) (toolEvent, bool) {
	var p struct {
		Call struct {
			ID   string          `json:"id"`
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"call"`
		Text    string          `json:"text"`
		Details json.RawMessage `json:"details"`
		Result  struct {
			Content []struct {
				Kind     string `json:"kind"`
				Text     string `json:"text"`
				Resource string `json:"resource"`
				MimeType string `json:"mimeType"`
			} `json:"content"`
			Status  string          `json:"status"`
			Details json.RawMessage `json:"details"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Call.ID == "" {
		return toolEvent{}, false
	}
	name := p.Call.Name
	if name == "" {
		name = p.Call.ID
	}
	args := clipRunes(rawText(p.Call.Args), maxToolArgsRunes)
	if inProgress {
		summary := oneLine(p.Text, 40)
		if summary == "" {
			summary = "运行中…"
		}
		return toolEvent{ID: p.Call.ID, Name: name, Args: args, Status: "running", Summary: summary}, true
	}
	var b strings.Builder
	var images []*ui.Bitmap
	for _, block := range p.Result.Content {
		switch block.Kind {
		case "", "text":
			b.WriteString(block.Text)
		case "image":
			if len(images) >= maxToolImages {
				continue
			}
			if bmp := decodeImageResource(block.Resource); bmp != nil {
				images = append(images, bmp)
			}
		}
	}
	status := "ok"
	if p.Result.Status != "" && p.Result.Status != "ok" {
		status = "error"
	}
	result := strings.TrimSpace(b.String())
	summary := oneLine(result, 38)
	if summary == "" {
		if status == "ok" {
			summary = "完成"
		} else {
			summary = "失败"
		}
	}
	return toolEvent{
		ID: p.Call.ID, Name: name, Args: args, Status: status,
		Summary: summary, Result: clipRunes(result, maxToolResultRunes), Images: images,
	}, true
}

// decodeImageResource 把图片块的 resource（裸 base64 或 data URL）解码成位图。
func decodeImageResource(resource string) *ui.Bitmap {
	resource = strings.TrimSpace(resource)
	if resource == "" {
		return nil
	}
	if strings.HasPrefix(resource, "data:") {
		i := strings.Index(resource, ",")
		if i < 0 {
			return nil
		}
		resource = resource[i+1:]
	}
	data, err := base64.StdEncoding.DecodeString(resource)
	if err != nil || len(data) == 0 || len(data) > maxToolImageBytes {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return ui.NewBitmap(img)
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
		CacheRead:     tu.CacheRead,
		ContextUsed:   tu.ContextUsed,
		ContextWindow: tu.ContextWindow,
	}
}

// ---- 发送 / 重试 / 取消 / 复制 ----

func (a *app) send() {
	st := a.currentChat.Peek()
	if st == nil || st.streaming.Peek() {
		return
	}
	text := strings.TrimSpace(st.draft.Peek())
	if text == "" {
		return
	}
	tr := a.currentTransport()
	if tr == nil {
		st.err.Set("尚未连接 ada，请先连接")
		return
	}
	st.draft.Set("")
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
	if tr == nil {
		st.err.Set("尚未连接 ada，请先连接")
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
	st.streaming.Set(true)
	st.lastAssistant = nil
	reply := st.addAssistant("")
	go func() {
		res, err := tr.Prompt(context.Background(), st.sessionID, text)
		a.postRun(func() {
			st.streaming.Set(false)
			reply.done.Set(true)
			if err != nil {
				msg := ada.ErrorText(err)
				if strings.TrimSpace(reply.text.Peek()) == "" && len(reply.reasoning.Peek()) == 0 && len(reply.tools.Peek()) == 0 {
					reply.text.Set("（发送失败：" + msg + "）")
					reply.failed.Set(true)
				}
				st.err.Set("发送失败: " + msg)
				st.lastAssistant = nil
				a.refreshSessions()
				return
			}
			if strings.TrimSpace(reply.text.Peek()) == "" {
				switch {
				case strings.TrimSpace(res.Text) != "":
					reply.text.Set(res.Text)
				case len(reply.tools.Peek()) == 0 && strings.TrimSpace(reply.reasoning.Peek()) == "":
					reply.text.Set("（没有回复内容）")
				}
			}
			if uv := usageFromTurn(res.Usage); uv != nil {
				reply.usage.Set(uv)
			}
			st.lastAssistant = nil
			a.refreshSessions()
		})
	}()
}

func (a *app) cancelTurn(st *chatState) {
	if st == nil || !st.streaming.Peek() {
		return
	}
	tr := a.currentTransport()
	if tr == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := tr.Cancel(ctx, st.sessionID); err != nil {
			a.postRun(func() { st.err.Set("停止失败: " + ada.ErrorText(err)) })
		}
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
