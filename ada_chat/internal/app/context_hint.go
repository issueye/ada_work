package app

// context_hint.go 是批 S 的上下文行内提示判定与思考占比口径。
//
// 背景:思考 max + 上下文开局 193K 的一轮烧了 48 分钟——上下文大
// 本身不报错(自动压缩要到窗口 80% 才触发),但每步都带着近 20 万
// token 思考,慢且贵。新任务继续在旧会话里发,等于默认接受这个
// 成本;提示的职责是把选择摆到发送前:新开会话(旧会话保留)或
// 继续。提示不阻断发送、不弹窗,由界面行内展示。

// DefaultContextHintTokens 是上下文提示的默认阈值(token)。取绝对值
// 而不是窗口占比:1M 窗口下 193K 只占 19%,占比阈值永远不触发,
// 但成本与延迟已经实打实;小窗口模型 150K 本来就接近压缩线。
const DefaultContextHintTokens = 150000

// ContextHint 是一次「上下文已很大」的提示数据;界面据此画行内条。
type ContextHint struct {
	// Used 是最近一次请求的上下文占用(prompt+completion)。
	Used int
	// Window 是模型上下文上限(优先供应商设置);0 表示未知。
	Window int
	// Percent 是 Used/Window 的百分比;Window 未知时为 0。
	Percent int
	// Threshold 是本次判定用的阈值,文案里明示可配。
	Threshold int
}

// ContextHintThreshold 返回生效的提示阈值:Prefs.ContextHintTokens
// 为 0 用默认,负数表示关闭提示(返回负数)。
func (a *App) ContextHintThreshold() int {
	if a.Prefs.ContextHintTokens != 0 {
		return a.Prefs.ContextHintTokens
	}
	return DefaultContextHintTokens
}

// ContextHintFor 判定会话是否该提示新开会话;不该提示返回 nil。
// 只看最近一轮用量快照:没有用量(新会话/供应商不报)不提示,
// 不拿消息条数之类代理指标猜上下文大小。
func (a *App) ContextHintFor(s *Session) *ContextHint {
	threshold := a.ContextHintThreshold()
	if s == nil || s.Usage == nil || threshold < 0 {
		return nil
	}
	used := s.Usage.ContextUsed
	if used < threshold {
		return nil
	}
	window := s.Usage.ContextWindow
	if w := a.ContextWindowFor(s.Usage.Model); w > 0 {
		window = w
	}
	hint := &ContextHint{Used: used, Window: window, Threshold: threshold}
	if window > 0 {
		hint.Percent = used * 100 / window
	}
	return hint
}

// ReasoningShare 返回本轮思考 token 占输出的百分比。供应商没单独
// 报 reasoning_tokens(0)或没报输出时 ok=false:界面不显示占比,
// 不能把「没报」显示成「思考占 0%」。
func ReasoningShare(u *Usage) (pct int, ok bool) {
	if u == nil || u.ReasoningTokens <= 0 || u.OutputTokens <= 0 {
		return 0, false
	}
	pct = u.ReasoningTokens * 100 / u.OutputTokens
	if pct > 100 {
		pct = 100
	}
	return pct, true
}
