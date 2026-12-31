package ui

// SubagentView 是子代理的统一展示投影(批2):状态行/工具卡/
// 详情弹窗子任务段/收件箱/子代理面板/抽屉共用同一结构
// 与构造器,不再各拼一套、各自丢字段。数据来源只有父消息的
// subagent 工具卡:参数(派发身份,排队中也有)、details
// (运行期快照与最终结果,见 subagent-helper/hostmod 口径)、
// 卡片状态与父轮次是否还在跑。构造是纯函数,now 由调用方给,
// 便于单测与快照等值判定。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"

	"ada_chat/internal/app"
	"ada_chat/internal/theme"
)

// subagentDotColor 是状态点颜色(全消费方同口径):运行主色、
// 失败红、排队/超时/中断琥珀、完成灰。
func subagentDotColor(t *theme.Tokens, v SubagentView) style.Color {
	switch v.Tone() {
	case 1:
		return t.Primary
	case 2:
		return t.Error
	case 3:
		return t.Warning
	}
	return t.TextTertiary
}

// SubagentStatus 是子代理展示状态口径:queued 已派发未启动
// (工具卡已建、details 还没有子会话/记录,含并行排队),
// running 运行中,done 已完成,failed 失败(含被拒绝),
// timeout 已超时,stopped 已中断(父轮停止/重启残留)。
type SubagentStatus string

const (
	SubagentQueued  SubagentStatus = "queued"
	SubagentRunning SubagentStatus = "running"
	SubagentDone    SubagentStatus = "done"
	SubagentFailed  SubagentStatus = "failed"
	SubagentTimeout SubagentStatus = "timeout"
	SubagentStopped SubagentStatus = "stopped"
)

// SubagentUsage 是子代理用量(details.usage,llm.Usage 口径)。
type SubagentUsage struct {
	InputTokens  int
	OutputTokens int
	CacheRead    int
}

// Line 是用量一行;无数据返回空,不编造 0。
func (u SubagentUsage) Line() string {
	if u.InputTokens == 0 && u.OutputTokens == 0 {
		return ""
	}
	line := fmt.Sprintf("输入 %d · 输出 %d token", u.InputTokens, u.OutputTokens)
	if u.CacheRead > 0 {
		line += fmt.Sprintf(" · 缓存读 %d", u.CacheRead)
	}
	return line
}

// commaInt 是千分位整数。
func commaInt(n int) string {
	s := fmt.Sprintf("%d", n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// SubagentPlanStep 是子代理计划一步:宿主从
// 子会话 plan 事件投影进 details.planSteps;旧卡片无此字段
// 时从 transcript 的 plan_set/plan_update 参数回放折算,
// 两者都是真实数据,都没有则明示无计划。Status:
// pending/in_progress/completed/blocked。
type SubagentPlanStep struct {
	ID      string `json:"id,omitempty"`
	Content string `json:"content"`
	Status  string `json:"status,omitempty"`
}

// SubagentView 是一次子代理派发的展示投影。坐标字段
// (SessionID/TurnID/CallID)供动作回调回查卡片,不持指针。
type SubagentView struct {
	// Key 是列表身份:有子会话 id 用它(续派同一子会话跨轮
	// 合并),否则用轮次/卡片坐标(排队中也有身份)。
	Key            string
	SessionID      int
	TurnID         int
	CallID         string
	ChildSessionID string
	Agent          string
	Description    string
	TaskID         string
	BriefRefs      []string
	Model          string
	Status         SubagentStatus
	// Activity 是当前活动一行(运行中:正在调用什么/最新进展;
	// 排队:排队等待执行)。已结束为空,看 Conclusion。
	Activity string
	// Conclusion 是结论全文(阶段结论优先,其次最后发言,
	// 再其次工具结果摘要);ConclusionFirst 是其首句。
	Conclusion      string
	ConclusionFirst string
	Steps           int
	ToolCalls       int
	Usage           SubagentUsage
	// PlanSteps 是子代理计划步骤(可空=没建计划);Error
	// 是失败原因原文(已结束失败行红字明示)。
	PlanSteps []SubagentPlanStep
	Error     string
	// RightLabel 是行首右侧时间:运行
	// 中用时 mm:ss、排队「排队 mm:ss」、已结束相对时间,
	// 无数据为「—」。
	RightLabel string
	StartedAt  time.Time
	EndedAt    time.Time
	Elapsed    time.Duration
	// CanView 表示 details 有可回放内容(子会话/记录),抽屉
	// 能打开看过程;排队中为 false 但抽屉仍可开(只看状态)。
	CanView bool
	// CanSend 表示已结束且有子会话 id,可走续聊通道发消息。
	CanSend bool
	// CanSteer 表示运行中/排队可 steer 发消息(批3),且可
	// 单独停止;Async 表示异步派发后台运行(父轮已释放)。
	CanSteer bool
	Async    bool
	// SteerNote 是最近一次 steer/stop 送达状态明示(批3)。
	SteerNote string
	// ParentRunning 是父会话当前是否在跑一轮:续聊与主轮
	// 续派互斥,发消息入口据此明示等待,不假装能发。
	ParentRunning bool
}

// Active 报告是否还在排队/运行(头部计数与状态行口径)。
func (v SubagentView) Active() bool {
	return v.Status == SubagentQueued || v.Status == SubagentRunning
}

// StatusLabel 是状态人话标签(全消费方同口径)。
func (v SubagentView) StatusLabel() string {
	switch v.Status {
	case SubagentQueued:
		return "排队中"
	case SubagentRunning:
		return "运行中"
	case SubagentDone:
		return "已完成"
	case SubagentFailed:
		return "失败"
	case SubagentTimeout:
		return "已超时"
	case SubagentStopped:
		return "已中断"
	}
	return string(v.Status)
}

// Tone 是状态点色调:0 灰/1 主色(运行)/2 红/3 琥珀(排队/超时/中断)。
func (v SubagentView) Tone() int {
	switch v.Status {
	case SubagentRunning:
		return 1
	case SubagentFailed:
		return 2
	case SubagentQueued, SubagentTimeout, SubagentStopped:
		return 3
	}
	return 0
}

// Title 是行标题:描述优先,其次档案名,兜底「子任务」。
func (v SubagentView) Title() string {
	if d := strings.TrimSpace(v.Description); d != "" {
		return d
	}
	if a := strings.TrimSpace(v.Agent); a != "" {
		return a + " 子任务"
	}
	return "子任务"
}

// ElapsedLabel 是用时人话(无开始时间为空)。
func (v SubagentView) ElapsedLabel() string {
	if v.Elapsed <= 0 {
		return ""
	}
	return formatElapsed(v.Elapsed)
}

// MetricsLine 是步数/工具/用时一行,只拼有数据的项。
func (v SubagentView) MetricsLine() string {
	var parts []string
	if v.Steps > 0 {
		parts = append(parts, fmt.Sprintf("%d 步", v.Steps))
	}
	if v.ToolCalls > 0 {
		parts = append(parts, fmt.Sprintf("%d 工具", v.ToolCalls))
	}
	if el := v.ElapsedLabel(); el != "" {
		parts = append(parts, "用时 "+el)
	}
	return strings.Join(parts, " · ")
}

// MetricsShort 是步数/工具/用时裸拼一行(设计稿紧凑行:
// 「43 步 · 130 工具 · 8分48秒」,用时不带「用时」前缀)。
func (v SubagentView) MetricsShort() string {
	var parts []string
	if v.Steps > 0 {
		parts = append(parts, fmt.Sprintf("%d 步", v.Steps))
	}
	if v.ToolCalls > 0 {
		parts = append(parts, fmt.Sprintf("%d 工具", v.ToolCalls))
	}
	if el := v.ElapsedLabel(); el != "" {
		parts = append(parts, el)
	}
	return strings.Join(parts, " · ")
}

// StatusLine 是状态+指标一行(面板/弹窗行第二行口径)。
func (v SubagentView) StatusLine() string {
	if m := v.MetricsLine(); m != "" {
		return v.StatusLabel() + " · " + m
	}
	return v.StatusLabel()
}

// DetailLine 是活动/结论首句一行:运行中看活动,已结束看
// 结论首句;都没有为空。
func (v SubagentView) DetailLine() string {
	if v.Active() {
		return v.Activity
	}
	return v.ConclusionFirst
}

// Coarse 返回去掉秒级用时的副本:整页快照用,避免
// 运行中每帧因用时变化整页重建;已结束用时是定值保留。
func (v SubagentView) Coarse() SubagentView {
	if v.Active() {
		v.Elapsed = 0
	}
	return v
}

// subagentArgs 是 subagent 工具参数里展示要用的身份字段:
// details 还没回来(排队中)时靠它认人。
type subagentArgs struct {
	Agent          string   `json:"agent"`
	Description    string   `json:"description"`
	ChildSessionID string   `json:"childSessionId"`
	TaskID         string   `json:"taskId"`
	BriefRefs      []string `json:"briefRefs"`
}

// decodeSubagentArgs 解析派发参数身份字段;失败返回零值。
func decodeSubagentArgs(raw string) subagentArgs {
	var args subagentArgs
	_ = json.Unmarshal([]byte(raw), &args)
	return args
}

// subagentKeyOf 折算合并身份:有子会话 id 用它(续派同一
// 子会话跨轮合并),否则用轮次/卡片坐标。投影与徽标计数
// 共用,不各写一份漂移。
func subagentKeyOf(dec *subagentCardDecode, turnID int, callID string) string {
	if dec.childKey != "" {
		return dec.childKey
	}
	return fmt.Sprintf("call:%d/%s", turnID, callID)
}

// subagentViewOf 从一张 subagent 工具卡折算投影。msg 是父
// 轮次(判中断残留与父轮运行),now 折算运行中用时。解码
// 走按卡缓存(批1),本函数只做字段拼装与时变折算。
func subagentViewOf(sessionID int, msg *app.Message, call *app.ToolCall, now time.Time) SubagentView {
	v := SubagentView{SessionID: sessionID}
	if msg != nil {
		v.TurnID = msg.ID
		v.ParentRunning = msg.Streaming
	}
	if call == nil {
		v.Status = SubagentStopped
		return v
	}
	v.CallID = call.ID
	dec := decodeSubagentCard(call)
	args, d, hasDetails := dec.args, dec.details, dec.hasDetails
	sub := d.Subagent
	v.Agent = firstNonEmpty(sub.Agent, args.Agent)
	v.Description = firstNonEmpty(sub.Description, args.Description)
	v.ChildSessionID = firstNonEmpty(sub.ChildSessionID, args.ChildSessionID)
	v.TaskID = firstNonEmpty(sub.TaskID, args.TaskID)
	// 小切片拷贝:缓存条目只读,投影消费方 append 不得
	// 写进缓存底层数组。
	refs := sub.BriefRefs
	if len(refs) == 0 {
		refs = args.BriefRefs
	}
	v.BriefRefs = append([]string(nil), refs...)
	v.Model = sub.Model
	v.Steps = sub.Steps
	v.ToolCalls = sub.ToolCalls
	v.Usage = SubagentUsage{
		InputTokens:  sub.Usage.InputTokens,
		OutputTokens: sub.Usage.OutputTokens,
		CacheRead:    sub.Usage.CacheRead,
	}
	v.StartedAt = sub.StartedAt
	v.EndedAt = sub.EndedAt
	v.Error = strings.TrimSpace(sub.Error)
	plan := sub.PlanSteps
	if len(plan) == 0 {
		plan = dec.planFallback
	}
	v.PlanSteps = append([]SubagentPlanStep(nil), plan...)
	v.CanView = hasDetails && (sub.ChildSessionID != "" || len(sub.Transcript) > 0)
	v.Key = subagentKeyOf(dec, v.TurnID, v.CallID)
	v.Status = subagentStatusOfDec(msg, call, dec)
	v.Async = d.Subagent.Async
	v.CanSteer = v.Active()
	if v.Active() {
		if v.Status == SubagentQueued {
			v.Activity = "排队等待执行"
		} else {
			v.Activity = dec.activity
		}
	} else {
		v.Conclusion = dec.conclusion
		v.ConclusionFirst = dec.conclusionFirst
		v.CanSend = v.ChildSessionID != ""
	}
	if !v.StartedAt.IsZero() {
		end := v.EndedAt
		if v.Active() || end.IsZero() || end.Before(v.StartedAt) {
			end = now
		}
		if end.After(v.StartedAt) {
			// 量化到秒:快照等值判定不因纳秒级用时每帧失效
			// (否则工具卡按钮每帧重建、点击丢失)。
			v.Elapsed = end.Sub(v.StartedAt).Truncate(time.Second)
		}
	}
	v.RightLabel = subagentRightLabel(v, msg, now)
	return v
}

// subagentRightLabel 折算行首右侧时间:
// 运行中报用时时钟、排队报已排队时长(派发轮时刻起)、
// 已结束报相对结束时间;无数据明示「—」不编造。
func subagentRightLabel(v SubagentView, msg *app.Message, now time.Time) string {
	switch v.Status {
	case SubagentRunning:
		if v.Elapsed > 0 {
			return clockLabel(v.Elapsed)
		}
	case SubagentQueued:
		if msg != nil && !msg.At.IsZero() && now.After(msg.At) {
			return "排队 " + clockLabel(now.Sub(msg.At).Truncate(time.Second))
		}
	default:
		if !v.EndedAt.IsZero() && now.After(v.EndedAt) {
			age := now.Sub(v.EndedAt)
			switch {
			case age < time.Minute:
				return "刚刚"
			case age < time.Hour:
				return fmt.Sprintf("%d 分钟前", int(age/time.Minute))
			case age < 24*time.Hour:
				return fmt.Sprintf("%d 小时前", int(age/time.Hour))
			default:
				return fmt.Sprintf("%d 天前", int(age/(24*time.Hour)))
			}
		}
	}
	return "—"
}

// clockLabel 是 mm:ss(超 1 小时 h:mm:ss)时钟式时长。
func clockLabel(d time.Duration) string {
	secs := int(d / time.Second)
	if secs >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", secs/3600, secs%3600/60, secs%60)
	}
	return fmt.Sprintf("%02d:%02d", secs/60, secs%60)
}

// planStepsFromTranscript 从旧卡片 transcript 的
// plan_set/plan_update 工具参数回放折算计划(新卡片走
// details.planSteps 宿主投影,不走这里):plan_set 全量
// 替换,plan_update 按 id/序号改状态。参数被截断或解析
// 失败的条目跳过,不猜步骤。
func planStepsFromTranscript(transcript []subagentTranscript) []SubagentPlanStep {
	var steps []SubagentPlanStep
	for _, e := range transcript {
		if e.Kind != "tool" {
			continue
		}
		switch e.Name {
		case "plan_set":
			var raw struct {
				Steps []struct {
					ID      string `json:"id"`
					Content string `json:"content"`
					Title   string `json:"title"`
					Text    string `json:"text"`
					Status  string `json:"status"`
				} `json:"steps"`
			}
			if json.Unmarshal([]byte(e.Args), &raw) != nil ||
				len(raw.Steps) == 0 {
				continue
			}
			next := make([]SubagentPlanStep, 0, len(raw.Steps))
			for _, st := range raw.Steps {
				content := firstNonEmpty(st.Content, st.Title, st.Text)
				if content == "" {
					continue
				}
				status := st.Status
				if status == "" {
					status = "pending"
				}
				next = append(next, SubagentPlanStep{
					ID: st.ID, Content: content, Status: status,
				})
			}
			if len(next) > 0 {
				steps = next
			}
		case "plan_update":
			var raw struct {
				ID     string `json:"id"`
				Index  int    `json:"index"`
				Status string `json:"status"`
			}
			if json.Unmarshal([]byte(e.Args), &raw) != nil ||
				raw.Status == "" || len(steps) == 0 {
				continue
			}
			for i := range steps {
				if (raw.ID != "" && steps[i].ID == raw.ID) ||
					(raw.ID == "" && raw.Index == i+1) {
					steps[i].Status = raw.Status
					break
				}
			}
		}
	}
	return steps
}

// subagentStatusOf 判定展示状态:details.status 是后端口径
// 优先;卡片状态兜底。运行卡但 details 还没有任何子会话/
// 记录=排队中(已派发未启动);父轮已结束而卡片仍 running
// 且非弹窗续聊真运行=中断残留,不冒充运行中。
func subagentStatusOfDec(msg *app.Message, call *app.ToolCall,
	dec *subagentCardDecode) SubagentStatus {
	d, hasDetails := dec.details, dec.hasDetails
	raw := dec.statusRaw
	switch raw {
	case "queued", "pending":
		return SubagentQueued
	case "timeout":
		return SubagentTimeout
	case "denied", "error", "failed":
		return SubagentFailed
	case "stopped", "cancelled", "canceled", "interrupted", "aborted":
		return SubagentStopped
	case "ok", "done", "completed":
		return SubagentDone
	}
	if call.State == app.ToolFailed {
		return SubagentFailed
	}
	if call.State == app.ToolDone {
		return SubagentDone
	}
	// 卡片 running:分排队/运行/中断残留。
	if msg != nil && !msg.Streaming && !call.LiveSubagent {
		return SubagentStopped
	}
	if !hasDetails || (d.Subagent.ChildSessionID == "" &&
		len(d.Subagent.Transcript) == 0 && d.Subagent.StartedAt.IsZero()) {
		return SubagentQueued
	}
	return SubagentRunning
}

// subagentActivity 折算运行中当前活动:最后一个工具记录在跑
// 就报它,其次最新发言/提示首句,兜底状态本身。
func subagentActivity(status SubagentStatus, transcript []subagentTranscript) string {
	if status == SubagentQueued {
		return "排队等待执行"
	}
	for i := len(transcript) - 1; i >= 0; i-- {
		e := transcript[i]
		if e.Kind == "tool" && strings.EqualFold(e.Status, "running") {
			return "正在调用 " + e.Name
		}
		break
	}
	for i := len(transcript) - 1; i >= 0; i-- {
		e := transcript[i]
		switch e.Kind {
		case "assistant", "info":
			if t := strings.TrimSpace(e.Text); t != "" {
				return app.Clip(firstSentence(t), 80)
			}
		case "tool":
			if e.Name != "" {
				return "刚完成 " + e.Name
			}
		}
	}
	return "运行中"
}

// subagentConclusion 取结论全文:结构化阶段结论优先,其次
// transcript 最后一段发言,再其次工具结果摘要(剥掉
// helper 的 [status] 前缀行)。
func subagentConclusion(call *app.ToolCall, d subagentDetails) string {
	if stage := strings.TrimSpace(d.Subagent.StageConclusion); stage != "" {
		return stage
	}
	for i := len(d.Subagent.Transcript) - 1; i >= 0; i-- {
		e := d.Subagent.Transcript[i]
		if e.Kind == "assistant" && strings.TrimSpace(e.Text) != "" {
			return strings.TrimSpace(e.Text)
		}
	}
	text := strings.TrimSpace(call.Result)
	if strings.HasPrefix(text, "[") {
		if idx := strings.Index(text, "\n"); idx >= 0 {
			text = strings.TrimSpace(text[idx+1:])
		}
	}
	return text
}

// firstSentence 取首句:第一行里第一个句末标点为止,过长截断。
func firstSentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if idx := strings.Index(text, "\n"); idx >= 0 {
		text = strings.TrimSpace(text[:idx])
	}
	for _, sep := range []string{"。", "！", "？", ". ", "! ", "? "} {
		if idx := strings.Index(text, sep); idx > 0 {
			text = text[:idx+len(sep)]
			break
		}
	}
	return app.Clip(strings.TrimSpace(text), 120)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// subagentViewsOfMessage 折算一轮里全部子代理(派发序)。
func subagentViewsOfMessage(sessionID int, msg *app.Message, now time.Time) []SubagentView {
	if msg == nil {
		return nil
	}
	var out []SubagentView
	for _, call := range msg.Tools {
		if call == nil || !strings.EqualFold(call.Name, "subagent") {
			continue
		}
		out = append(out, subagentViewOf(sessionID, msg, call, now))
	}
	return out
}

// subagentViewsOf 折算一个会话全部子代理:同一子会话跨轮
// 续派合并为一条(以最新卡片为准,坐标随最新),排队/运行
// 在前(派发序),已结束在后(最近结束在前)。
func subagentViewsOf(sess *app.Session, now time.Time) []SubagentView {
	if sess == nil {
		return nil
	}
	var order []string
	byKey := map[string]SubagentView{}
	for _, msg := range sess.Messages {
		for _, v := range subagentViewsOfMessage(sess.ID, msg, now) {
			if _, seen := byKey[v.Key]; !seen {
				order = append(order, v.Key)
			}
			byKey[v.Key] = v
		}
	}
	var active, done []SubagentView
	for _, key := range order {
		v := byKey[key]
		// 续聊互斥认父会话当前轮次,不是卡片所在旧轮次。
		v.ParentRunning = sess.Running()
		if v.Active() {
			active = append(active, v)
		} else {
			done = append(done, v)
		}
	}
	// 已结束最近的在前:派发序逆序即可(结束时刻与派发序
	// 大体一致,不为排序再引入不稳定比较)。
	for i, j := 0, len(done)-1; i < j; i, j = i+1, j-1 {
		done[i], done[j] = done[j], done[i]
	}
	return append(active, done...)
}

// subagentLight 是当前会话子代理的轻量汇总(批2):头部/
// 浮卡/会话面板每帧只要活跃计数与首项身份,旧口径为此
// 全量投影全部历史卡(字段拼装+切片拷贝)是帧成本大头。
// 合并口径与 subagentViewsOf 一致(同 Key 最新卡定状态、
// 坐标随最新;首项=活跃中派发序最先,无活跃取已结束中
// 派发序最后,即旧 views[0])。守卫测试与全量投影对拍。
type subagentLight struct {
	Active    int
	HasFirst  bool
	SessionID int
	TurnID    int
	CallID    string
}

type subLightEntry struct {
	active bool
	turnID int
	callID string
	first  int
}

// sessionSubagentLight 轻量扫当前会话子代理卡:只读解码
// 缓存的状态与身份,不拼投影。帧内去重(批1 窗口):同一帧
// 头部/浮卡/面板共用一份;帧外现算不拿旧值冒充。
func (u *UI) sessionSubagentLight(sess *app.Session) subagentLight {
	if sess == nil {
		return subagentLight{}
	}
	if u.frameFoldActive && u.frameLightSet && u.frameLightSess == sess {
		return u.frameLight
	}
	if u.subLightScratch == nil {
		u.subLightScratch = map[string]subLightEntry{}
	}
	latest := u.subLightScratch
	clear(latest)
	order := 0
	for _, msg := range sess.Messages {
		if msg == nil {
			continue
		}
		for _, call := range msg.Tools {
			if call == nil || !strings.EqualFold(call.Name, "subagent") {
				continue
			}
			dec := decodeSubagentCard(call)
			key := subagentKeyOf(dec, msg.ID, call.ID)
			status := subagentStatusOfDec(msg, call, dec)
			entry, seen := latest[key]
			if !seen {
				entry.first = order
				order++
			}
			entry.active = status == SubagentQueued ||
				status == SubagentRunning
			entry.turnID, entry.callID = msg.ID, call.ID
			latest[key] = entry
		}
	}
	light := subagentLight{SessionID: sess.ID}
	var firstActive, lastDone *subLightEntry
	for _, entry := range latest {
		e := entry
		if e.active {
			light.Active++
			if firstActive == nil || e.first < firstActive.first {
				firstActive = &e
			}
		} else if lastDone == nil || e.first > lastDone.first {
			lastDone = &e
		}
	}
	first := firstActive
	if first == nil {
		first = lastDone
	}
	if first != nil {
		light.HasFirst = true
		light.TurnID, light.CallID = first.turnID, first.callID
	}
	if u.frameFoldActive {
		u.frameLightSess, u.frameLight, u.frameLightSet = sess, light, true
	}
	return light
}

// subagentCounts 是头部/面板计数口径:active=排队+运行,
// total=会话内子代理总数(续派合并后)。
func subagentCounts(views []SubagentView) (active, queued, total int) {
	total = len(views)
	for _, v := range views {
		if v.Active() {
			active++
		}
		if v.Status == SubagentQueued {
			queued++
		}
	}
	return active, queued, total
}
