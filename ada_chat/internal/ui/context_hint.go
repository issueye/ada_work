package ui

// context_hint.go 是批 S 上下文行内提示:最近一轮上下文占用达到
// 阈值(默认 150K token)时,在输入框上方摆一行建议——新任务新开
// 会话(旧会话保留,一键直达)、摘要压缩当前会话(记忆批 D 直达,
// 与指令面板同一条 RunCompactCommand)、或继续在本会话发。
// 只提示不阻断、不弹窗(弹窗深度 ≤1 且这里根本不需要弹窗);
// 生成中不显示,免得运行中途诱导切会话。自动压缩仍按模型阈值
// 在 agent 侧触发,这里的手动摘要是用户主动选择,不是自动动作。

import (
	"fmt"

	"ada_chat/internal/app"
)

// contextHintDismissStep 是「忽略」后再次提示所需的上下文增量:
// 忽略不是永久关闭,上下文再涨这么多说明成本又上了一个台阶。
const contextHintDismissStep = 50000

// contextHintSnapOf 折算上下文行内提示:不该提示时 ok=false。
// 生成中不显示,免得运行中途诱导切会话;忽略后上下文再涨
// contextHintDismissStep 才重新提示。
func (u *UI) contextHintSnapOf() (label string, used int, hasBot, ok bool) {
	s := u.App.Current()
	if s == nil || s.TaskID != 0 || s.Running() {
		return "", 0, false, false
	}
	hint := u.App.ContextHintFor(s)
	if hint == nil {
		return "", 0, false, false
	}
	if dismissed := u.contextHintDismissed[s.ID]; dismissed > 0 && hint.Used < dismissed+contextHintDismissStep {
		return "", 0, false, false
	}
	return contextHintLabel(hint), hint.Used, u.botForSession(s) != nil, true
}

// contextHintLabel 是提示行文案:占用量 + 占比(已知窗口时)+ 建议。
// 明说旧会话保留与可继续发送,避免用户以为点错会丢上下文。
func contextHintLabel(hint *app.ContextHint) string {
	label := fmt.Sprintf("上下文已用 %s", shortTokens(hint.Used))
	if hint.Window > 0 {
		label += fmt.Sprintf(" / %s(%d%%)", shortTokens(hint.Window), hint.Percent)
	}
	return label + ",新任务建议新开会话(旧会话保留),或摘要压缩当前会话继续;继续发送也可以,自动压缩按模型阈值触发。"
}

// shortTokens 把 token 数缩成 193K / 1.2M 形态,与用量行插件同口径。
func shortTokens(n int) string {
	switch {
	case n >= 1000000:
		return trimZeroDecimal(fmt.Sprintf("%.1fM", float64(n)/1000000))
	case n >= 10000:
		return fmt.Sprintf("%dK", (n+500)/1000)
	case n >= 1000:
		return trimZeroDecimal(fmt.Sprintf("%.1fK", float64(n)/1000))
	default:
		return fmt.Sprintf("%d", n)
	}
}

func trimZeroDecimal(s string) string {
	if len(s) >= 3 && s[len(s)-3:] == ".0"+s[len(s)-1:] {
		return s[:len(s)-3] + s[len(s)-1:]
	}
	return s
}
